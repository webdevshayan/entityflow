// Command api is the EntityFlow backend. Locally it runs as a standard
// net/http server (`go run .`); in production Vercel routes /api/* to it
// (see vercel.json rewrites).
package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"io"
	"log"
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/webdevshayan/entityflow/apps/api/agents"
	"github.com/webdevshayan/entityflow/apps/api/auth"
	"github.com/webdevshayan/entityflow/apps/api/chat"
	"github.com/webdevshayan/entityflow/apps/api/crm"
	"github.com/webdevshayan/entityflow/apps/api/internal/db"
	"github.com/webdevshayan/entityflow/apps/api/internal/httputil"
	"github.com/webdevshayan/entityflow/apps/api/internal/limiter"
	"github.com/webdevshayan/entityflow/apps/api/internal/llm"
	"github.com/webdevshayan/entityflow/apps/api/leads"
	"github.com/webdevshayan/entityflow/apps/api/leads/upload"
	"github.com/webdevshayan/entityflow/apps/api/resolve"
)

// NewMux wires every API route in one place so routing stays flat and easy
// to audit. Public: /api/health and /api/auth/*; every other /api route is
// wrapped in auth.RequireAuth — new protected routes must follow the pattern.
func NewMux(store auth.UserStore, leadsStore leads.Store, crmStore *crm.InMemoryStore, chatProvider llm.Client, secret string) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/health", HealthHandler)
	mux.Handle("/api/auth/", auth.NewAuthHandler(store, secret))

	// Issue #11: BYOK chat — the user's key rides the X-LLM-API-Key header
	// and reaches the shared llm client in memory only.
	mux.Handle("/api/chat", auth.RequireAuth(secret)(chat.NewHandler(chatProvider)))

	// One composed handler for both the exact path (create/list) and the
	// {id} subtree (get/patch/delete); the leads mux routes by method.
	leadsAPI := auth.RequireAuth(secret)(leads.NewLeadsHandler(leadsStore))
	mux.Handle("/api/leads", leadsAPI)
	mux.Handle("/api/leads/", leadsAPI)

	// CSV bulk import; the exact-with-method pattern outranks the
	// /api/leads/ subtree above.
	mux.Handle("/api/leads/upload", auth.RequireAuth(secret)(rateLimited(uploadLimiterFromEnv(), upload.NewHandler(leadsStore))))

	// LLM entity resolution: the provider client talks to any
	// OpenAI-compatible backend (LLM_BASE_URL / LLM_MODEL) with the user's
	// own BYOK key forwarded per request on X-LLM-API-Key. One shared
	// resolve handler serves both the exact path (POST /api/resolve) and
	// the suggestions review subtree, so the outcomes the pipeline
	// persists are exactly the ones the review surface lists — two
	// instances would silently split that state. The per-client LLM
	// budget stays on the exact route: list/merge/dismiss are cheap
	// tenant-scoped store transitions, not provider calls, and every
	// subtree request still passes auth.RequireAuth (issue #47 contract).
	provider := resolve.NewHTTPProvider(
		envOrDefault("LLM_BASE_URL", "https://api.openai.com/v1"),
		envOrDefault("LLM_MODEL", "gpt-4o-mini"),
		15*time.Second,
	)
	resolveAPI := resolve.NewHandler(leadsStore, provider, log.Default())
	mux.Handle("/api/resolve", auth.RequireAuth(secret)(rateLimited(resolveLimiterFromEnv(), resolveAPI)))
	mux.Handle("/api/resolve/", auth.RequireAuth(secret)(resolveAPI))

	// CRM core: companies, contacts, deals (with the stage-move API) and
	// tasks/activities (with the per-entity activity feed), all sharing
	// one tenant-scoped store over the leads data model.
	companiesAPI := auth.RequireAuth(secret)(crm.NewCompaniesHandler(crmStore))
	mux.Handle("/api/companies", companiesAPI)
	mux.Handle("/api/companies/", companiesAPI)
	contactsAPI := auth.RequireAuth(secret)(crm.NewContactsHandler(crmStore))
	mux.Handle("/api/contacts", contactsAPI)
	mux.Handle("/api/contacts/", contactsAPI)
	dealsAPI := auth.RequireAuth(secret)(crm.NewDealsHandler(crmStore))
	mux.Handle("/api/deals", dealsAPI)
	mux.Handle("/api/deals/", dealsAPI)
	tasksAPI := auth.RequireAuth(secret)(crm.NewTasksHandler(crmStore))
	mux.Handle("/api/tasks", tasksAPI)
	mux.Handle("/api/tasks/", tasksAPI)
	mux.Handle("/api/search", auth.RequireAuth(secret)(crm.NewSearchHandler(crmStore, leadsStore)))

	// Deterministic server-side agents (no external AI calls, no keys):
	// the dispatcher shares the CRM and leads stores and keeps the run log.
	dispatcher := agents.NewDispatcher(crmStore, leadsStore)
	mux.Handle("/api/agent/", auth.RequireAuth(secret)(agents.NewHandler(dispatcher)))

	// Security headers ride on every response (issue #13).
	return securityHeaders(mux)
}

// envOrDefault reads an env var, falling back when unset or blank.
func envOrDefault(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}

	return fallback
}

// migrateTimeout bounds the startup migration so a hung database fails the
// boot fast instead of hanging the request handler forever.
const migrateTimeout = 30 * time.Second

// nopCloser adapts the in-memory path (nothing to close) to the *sql.DB
// shape so callers treat both persistence modes identically.
type nopCloser struct{}

func (nopCloser) Close() error { return nil }

// storesFromEnv builds the persistence layer from the environment:
//
//   - DATABASE_URL set → libSQL (Turso in production): open the database,
//     apply the embedded migrations idempotently, and return the SQL
//     stores. Errors are credential-safe by the internal/db contract and
//     fail the boot — a serverless function without its database must not
//     pretend to be healthy.
//   - DATABASE_URL unset → in-memory stores with the historical
//     restart-loses-data behavior, so local `go run .` and token-less
//     previews keep working unchanged.
func storesFromEnv(logger *log.Logger) (auth.UserStore, leads.Store, io.Closer, error) {
	cfg := db.ConfigFromEnv()
	if cfg.URL == "" {
		logger.Println("DATABASE_URL not set — using in-memory stores; data is lost on restart")
		return auth.NewInMemoryUserStore(), leads.NewInMemoryStore(), nopCloser{}, nil
	}

	database, err := db.Open(cfg)
	if err != nil {
		return nil, nil, nil, err
	}

	ctx, cancel := context.WithTimeout(context.Background(), migrateTimeout)
	defer cancel()
	if err := db.Migrate(ctx, database); err != nil {
		_ = database.Close()
		return nil, nil, nil, err
	}

	logger.Println("libSQL stores active: migrations applied, data persists across restarts")

	return auth.NewSQLUserStore(database, logger), leads.NewSQLStore(database, logger), database, nil
}

// Server timeout budget — all of the server's deadlines in one place.
// Chat requests legitimately spend up to readTimeout streaming a request
// body plus llm.DefaultTimeout waiting on the provider before the first
// response byte is written, and http.Server measures WriteTimeout from
// the end of the header read. A write deadline below that worst case
// kills perfectly valid chat replies mid-response, turning a
// slow-but-successful provider call into a dropped connection.
// WriteTimeout therefore sums the worst case plus slack; IdleTimeout
// still reaps idle keep-alives and ReadHeaderTimeout still bounds
// slowloris header dribble.
const (
	readHeaderTimeout = 5 * time.Second
	readTimeout       = 10 * time.Second
	writeTimeout      = readTimeout + llm.DefaultTimeout + 5*time.Second
	idleTimeout       = 60 * time.Second
)

// rateLimited gates a handler on a per-client fixed-window budget — the
// same semantics as the login limiter, applied to the expensive routes:
// CSV upload re-parses large bodies and resolve spends the caller's paid
// LLM quota per request. Auth wraps outside the limiter, so unauthorized
// requests never burn budget; over-budget clients get 429 + Retry-After.
func rateLimited(budget *limiter.Limiter, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		allowed, retryAfter := budget.Allow(auth.ClientKey(r))
		if !allowed {
			w.Header().Set("Retry-After", strconv.Itoa(retryAfter))
			httputil.WriteJSON(w, http.StatusTooManyRequests, map[string]string{"error": "rate_limited"})
			return
		}

		next.ServeHTTP(w, r)
	})
}

// uploadLimiterFromEnv reads the upload budget from the environment,
// falling back to 30 imports per minute per client.
func uploadLimiterFromEnv() *limiter.Limiter {
	return limiterFromEnv("UPLOAD_RATE_LIMIT", "UPLOAD_RATE_LIMIT_WINDOW", 30)
}

// resolveLimiterFromEnv reads the resolve budget from the environment,
// falling back to 10 resolutions per minute per client — each one fans out
// to paid LLM calls.
func resolveLimiterFromEnv() *limiter.Limiter {
	return limiterFromEnv("RESOLVE_RATE_LIMIT", "RESOLVE_RATE_LIMIT_WINDOW", 10)
}

// limiterFromEnv builds a fixed-window limiter from threshold/window env
// vars with a fallback default, mirroring the auth limiter's config style.
func limiterFromEnv(limitEnv, windowEnv string, fallback int) *limiter.Limiter {
	limit := fallback
	if v := os.Getenv(limitEnv); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			limit = n
		}
	}

	window := time.Minute
	if v := os.Getenv(windowEnv); v != "" {
		if d, err := time.ParseDuration(v); err == nil && d > 0 {
			window = d
		}
	}

	return limiter.New(limit, window)
}

// portFromEnv returns the listen port from PORT, falling back to 8080 for
// unset or invalid values so junk never reaches the address or the logs.
func portFromEnv(raw string) int {
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 || n > 65535 {
		return 8080
	}

	return n
}

// chatEndpoint returns CHAT_LLM_URL, falling back to the shared OpenAI-
// compatible default. Only the endpoint URL is infrastructure config — the
// user's LLM key itself never comes from the environment (BYOK grep-guard).
func chatEndpoint() string {
	if endpoint := os.Getenv("CHAT_LLM_URL"); endpoint != "" {
		return endpoint
	}

	return llm.DefaultEndpoint
}

// serverSecret returns JWT_SECRET, or an ephemeral random secret so `go run .`
// still works in dev (tokens invalidate on restart). The value is never logged.
func serverSecret() string {
	if secret := os.Getenv("JWT_SECRET"); secret != "" {
		return secret
	}

	log.Println("JWT_SECRET not set — using an ephemeral secret; tokens reset on restart")

	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		log.Fatal("cannot generate an ephemeral secret")
	}

	return hex.EncodeToString(buf)
}

func main() {
	port := portFromEnv(os.Getenv("PORT"))

	userStore, leadsStore, closeStore, err := storesFromEnv(log.Default())
	if err != nil {
		// Error strings from the db package are credential-safe by
		// construction: no URL, no token, no DSN ever appears.
		log.Fatal(err)
	}
	defer func() { _ = closeStore.Close() }()

	srv := &http.Server{
		Addr:              ":" + strconv.Itoa(port),
		Handler:           NewMux(userStore, leadsStore, crm.NewInMemoryStore(), llm.NewHTTPClient(chatEndpoint(), llm.DefaultTimeout), serverSecret()),
		ReadHeaderTimeout: readHeaderTimeout,
		ReadTimeout:       readTimeout,
		WriteTimeout:      writeTimeout,
		IdleTimeout:       idleTimeout,
	}

	// No port in the log line: PORT is env-derived and gosec's log-injection
	// guard (G706) rightly distrusts it. The address still uses the value.
	log.Println("entityflow api listening")
	if err := srv.ListenAndServe(); err != nil {
		log.Fatal(err)
	}
}
