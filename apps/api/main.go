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
	"github.com/webdevshayan/entityflow/apps/api/aimodels"
	"github.com/webdevshayan/entityflow/apps/api/audit"
	"github.com/webdevshayan/entityflow/apps/api/auth"
	"github.com/webdevshayan/entityflow/apps/api/chat"
	"github.com/webdevshayan/entityflow/apps/api/companies"
	"github.com/webdevshayan/entityflow/apps/api/contacts"
	"github.com/webdevshayan/entityflow/apps/api/deals"
	"github.com/webdevshayan/entityflow/apps/api/internal/db"
	"github.com/webdevshayan/entityflow/apps/api/internal/httputil"
	"github.com/webdevshayan/entityflow/apps/api/internal/limiter"
	"github.com/webdevshayan/entityflow/apps/api/internal/llm"
	"github.com/webdevshayan/entityflow/apps/api/leads"
	"github.com/webdevshayan/entityflow/apps/api/leads/upload"
	"github.com/webdevshayan/entityflow/apps/api/resolve"
	"github.com/webdevshayan/entityflow/apps/api/search"
	"github.com/webdevshayan/entityflow/apps/api/tasks"
	"github.com/webdevshayan/entityflow/apps/api/teams"
)

// NewMux wires every API route in one place so routing stays flat and easy
// to audit. Public: /api/health and /api/auth/{register,login}; every other
// /api route is wrapped in auth.RequireAuth — new protected routes must
// follow the pattern. RequireAuth re-loads the verified identity from the
// user store per request (fresh role, deleted users lose access at once),
// so the user store rides with every guarded route.
func NewMux(
	store auth.UserStore,
	leadsStore leads.Store,
	companiesStore *companies.InMemoryStore,
	contactsStore *contacts.InMemoryStore,
	dealsStore *deals.InMemoryStore,
	tasksStore *tasks.InMemoryStore,
	teamsStore teams.Store,
	auditStore audit.Store,
	chatProvider llm.Client,
	secret string,
) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/health", HealthHandler)
	mux.Handle("/api/auth/", auth.NewAuthHandler(store, secret))

	// GET /api/auth/me: the session's own identity. The exact-pattern route
	// outranks the /api/auth/ subtree and carries its own RequireAuth.
	mux.Handle("GET /api/auth/me", auth.RequireAuth(store, secret)(auth.MeHandler()))

	// One recorder serves every guarded mutation surface (CRM, teams, leads,
	// upload, resolve, agents): the ledger is advisory and the recorder is
	// stateless apart from the append-failure counter (issue #64 remainder).
	auditor := audit.NewRecorder(auditStore)

	// Teams: workspaces with member roles (owner > admin > member > viewer).
	// The handler enforces the permission walls; RequireAuth supplies the
	// verified identity it authorizes against.
	teamsAPI := auth.RequireAuth(store, secret)(teams.NewHandler(teamsStore, store, auditor))
	mux.Handle("/api/teams", teamsAPI)
	mux.Handle("/api/teams/", teamsAPI)

	// Audit ledger (issue #64): read-only listing of the CRM/agents
	// mutation rows; the ledger itself is append-only through the stores.
	mux.Handle("GET /api/audit", auth.RequireAuth(store, secret)(auditListHandler(auditStore)))

	// Issue #11: BYOK chat — the user's key rides the X-LLM-API-Key header
	// and reaches the shared llm client in memory only. Chat is an LLM
	// proxy route, so it is per-tenant rate limited (issue #64).
	mux.Handle("/api/chat", auth.RequireAuth(store, secret)(
		tenantLimited(chatLimiterFromEnv(), chat.NewHandler(chatProvider))))

	// Issue #70: free-model catalog behind GET /api/ai/models — the BYOK
	// surfaces fetch it to populate their model selector. Not an LLM spend
	// route (the listing is public gateway data, cached in-process), so it
	// sits outside the per-tenant budgets like every other read.
	mux.Handle("GET /api/ai/models", auth.RequireAuth(store, secret)(aimodels.NewHandler()))

	// One composed handler for both the exact path (create/list) and the
	// {id} subtree (get/patch/delete); the leads mux routes by method.
	leadsAPI := auth.RequireAuth(store, secret)(leads.NewLeadsHandler(leadsStore, auditor))
	mux.Handle("/api/leads", leadsAPI)
	mux.Handle("/api/leads/", leadsAPI)

	// CSV bulk import; the exact-with-method pattern outranks the
	// /api/leads/ subtree above. Not an LLM route — the per-client IP
	// budget stays (large bodies re-parse per request).
	mux.Handle("/api/leads/upload", auth.RequireAuth(store, secret)(rateLimited(uploadLimiterFromEnv(), upload.NewHandler(leadsStore, auditor))))

	// LLM entity resolution: the provider client talks to any
	// OpenAI-compatible backend (LLM_BASE_URL / LLM_MODEL) with the user's
	// own BYOK key forwarded per request on X-LLM-API-Key. One shared
	// resolve handler serves both the exact path (POST /api/resolve) and
	// the suggestions review subtree, so the outcomes the pipeline
	// persists are exactly the ones the review surface lists — two
	// instances would silently split that state. The per-tenant LLM
	// budget covers the exact route plus the merge/dismiss transitions
	// (review round 2, minor #1: they persist review outcomes, so they
	// share the same budget — one limiter instance keeps it a single
	// fixed window); list is a cheap tenant-scoped read and stays
	// outside it, and every subtree request still passes
	// auth.RequireAuth (issue #47 contract).
	provider := resolve.NewHTTPProvider(
		envOrDefault("LLM_BASE_URL", "https://openrouter.ai/api/v1"),
		envOrDefault("LLM_MODEL", llm.DefaultFreeModel),
		15*time.Second,
	)
	resolveAPI := resolve.NewHandler(leadsStore, provider, log.Default(), auditor)
	resolveBudget := resolveLimiterFromEnv()
	resolveBudgetsFromEnv()
	mux.Handle("/api/resolve", auth.RequireAuth(store, secret)(tenantLimited(resolveBudget, resolveAPI)))
	mux.Handle("POST /api/resolve/suggestions/{id}/merge", auth.RequireAuth(store, secret)(tenantLimited(resolveBudget, resolveAPI)))
	mux.Handle("POST /api/resolve/suggestions/{id}/dismiss", auth.RequireAuth(store, secret)(tenantLimited(resolveBudget, resolveAPI)))
	mux.Handle("/api/resolve/", auth.RequireAuth(store, secret)(resolveAPI))

	// CRM core: companies, contacts, deals (with the stage-move API) and
	// tasks/activities (with the per-entity activity feed) — one per-tenant
	// in-memory store per entity family behind its own Store interface, split
	// out of the former shared crm package (issue #71). The auditor wires
	// issue #64's mutation ledger into every CRM mutation handler.
	companiesAPI := auth.RequireAuth(store, secret)(companies.NewCompaniesHandler(companiesStore, auditor))
	mux.Handle("/api/companies", companiesAPI)
	mux.Handle("/api/companies/", companiesAPI)
	contactsAPI := auth.RequireAuth(store, secret)(contacts.NewContactsHandler(contactsStore, auditor))
	mux.Handle("/api/contacts", contactsAPI)
	mux.Handle("/api/contacts/", contactsAPI)
	dealsAPI := auth.RequireAuth(store, secret)(deals.NewDealsHandler(dealsStore, auditor))
	mux.Handle("/api/deals", dealsAPI)
	mux.Handle("/api/deals/", dealsAPI)
	tasksAPI := auth.RequireAuth(store, secret)(tasks.NewTasksHandler(tasksStore, auditor))
	mux.Handle("/api/tasks", tasksAPI)
	mux.Handle("/api/tasks/", tasksAPI)
	mux.Handle("/api/search", auth.RequireAuth(store, secret)(search.NewSearchHandler(search.Deps{
		Leads:     leadsStore,
		Companies: companiesStore,
		Contacts:  contactsStore,
		Deals:     dealsStore,
		Tasks:     tasksStore,
	})))

	// Deterministic server-side agents (no external AI calls, no keys):
	// the dispatcher shares the CRM and leads stores and keeps the run log
	// plus the mutation ledger for every run (and every task it creates).
	// Every run mutates stores and appends ledger rows, so POST
	// /api/agent/run sits behind a per-tenant fixed-window budget like the
	// other expensive routes (issue #66 follow-up of the #64 remainder);
	// the reads (GET /api/agent/runs, GET /api/agent/runs/{id}) stay
	// outside it. The exact-method pattern wins over the subtree, so only
	// the run endpoint spends budget.
	dispatcher := agents.NewDispatcher(companiesStore, contactsStore, dealsStore, tasksStore, leadsStore).WithAudit(auditStore)
	agentsAPI := agents.NewHandler(dispatcher)
	mux.Handle("POST /api/agent/run", auth.RequireAuth(store, secret)(tenantLimited(agentRunLimiterFromEnv(), agentsAPI)))
	mux.Handle("/api/agent/", auth.RequireAuth(store, secret)(agentsAPI))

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
//
// The CRM entity stores keep their documented in-memory stores for now
// (see docs/turso-migration-dry-run.md): users, leads, teams, suggestions,
// and the audit ledger are Turso-backed; CRM/agents durability is the
// flagged follow-up.
func storesFromEnv(logger *log.Logger) (auth.UserStore, leads.Store, *companies.InMemoryStore, *contacts.InMemoryStore, *deals.InMemoryStore, *tasks.InMemoryStore, teams.Store, audit.Store, io.Closer, error) {
	cfg := db.ConfigFromEnv()
	if cfg.URL == "" {
		logger.Println("DATABASE_URL not set — using in-memory stores; data is lost on restart")

		return auth.NewInMemoryUserStore(), leads.NewInMemoryStore(),
			companies.NewInMemoryStore(), contacts.NewInMemoryStore(), deals.NewInMemoryStore(), tasks.NewInMemoryStore(),
			teams.NewInMemoryStore(), audit.NewInMemoryStore(), nopCloser{}, nil
	}

	database, err := db.Open(cfg)
	if err != nil {
		return nil, nil, nil, nil, nil, nil, nil, nil, nil, err
	}

	ctx, cancel := context.WithTimeout(context.Background(), migrateTimeout)
	defer cancel()
	if err := db.Migrate(ctx, database); err != nil {
		_ = database.Close()

		return nil, nil, nil, nil, nil, nil, nil, nil, nil, err
	}

	logger.Println("libSQL stores active: migrations applied, data persists across restarts")

	return auth.NewSQLUserStore(database, logger), leads.NewSQLStore(database, logger),
		companies.NewInMemoryStore(), contacts.NewInMemoryStore(), deals.NewInMemoryStore(), tasks.NewInMemoryStore(),
		teams.NewSQLStore(database, logger), audit.NewSQLStore(database, logger),
		database, nil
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
// same semantics as the login limiter, applied to expensive non-LLM
// routes: CSV upload re-parses large bodies. Auth wraps outside the
// limiter, so unauthorized requests never burn budget; over-budget
// clients get 429 + Retry-After.
func rateLimited(budget *limiter.Limiter, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		allowed, retryAfter := budget.Allow(auth.ClientKey(r))
		if !allowed {
			writeLimited(w, retryAfter)

			return
		}

		next.ServeHTTP(w, r)
	})
}

// tenantLimited gates a handler on a per-tenant fixed-window budget
// (issue #64: the BYOK LLM proxy routes — chat, resolve — spend the
// caller's paid quota, so the bucket is keyed on the verified JWT subject
// rather than the client IP; a shared office IP cannot exhaust another
// tenant's budget, and one tenant cannot fan out through many IPs). Must
// sit INSIDE auth.RequireAuth; without a verified identity every request
// lands in one fallback bucket keyed on the client address.
func tenantLimited(budget *limiter.Limiter, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := auth.Subject(r.Context())
		if key == "" {
			key = auth.ClientKey(r)
		}

		allowed, retryAfter := budget.Allow(key)
		if !allowed {
			writeLimited(w, retryAfter)

			return
		}

		next.ServeHTTP(w, r)
	})
}

// writeLimited answers 429 with the Retry-After hint and the shared body.
func writeLimited(w http.ResponseWriter, retryAfter int) {
	w.Header().Set("Retry-After", strconv.Itoa(retryAfter))
	httputil.WriteJSON(w, http.StatusTooManyRequests, map[string]string{"error": "rate_limited"})
}

// uploadLimiterFromEnv reads the upload budget from the environment,
// falling back to 30 imports per minute per client.
func uploadLimiterFromEnv() *limiter.Limiter {
	return limiterFromEnv("UPLOAD_RATE_LIMIT", "UPLOAD_RATE_LIMIT_WINDOW", 30)
}

// resolveLimiterFromEnv reads the resolve budget from the environment,
// falling back to 10 resolutions per minute per tenant — each one fans out
// to paid LLM calls.
func resolveLimiterFromEnv() *limiter.Limiter {
	return limiterFromEnv("RESOLVE_RATE_LIMIT", "RESOLVE_RATE_LIMIT_WINDOW", 10)
}

// resolveBudgetsFromEnv reads the resolve cost knobs from the environment
// (issue #39 fold-in), mirroring the limiter config style: overrides only,
// invalid or non-positive values keep the package defaults.
func resolveBudgetsFromEnv() {
	if v := os.Getenv("RESOLVE_MAX_PAIRS_PER_BLOCK"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			resolve.MaxPairsPerBlock = n
		}
	}
	if v := os.Getenv("RESOLVE_ADJUDICATION_BUDGET"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			resolve.MaxAdjudicationsPerRequest = n
		}
	}
	if v := os.Getenv("RESOLVE_ADJUDICATION_CONCURRENCY"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			resolve.MaxConcurrentAdjudications = n
		}
	}
}

// chatLimiterFromEnv reads the chat budget from the environment, falling
// back to 20 messages per minute per tenant — every chat turn is a paid
// LLM call (issue #64).
func chatLimiterFromEnv() *limiter.Limiter {
	return limiterFromEnv("CHAT_RATE_LIMIT", "CHAT_RATE_LIMIT_WINDOW", 20)
}

// agentRunLimiterFromEnv reads the agent-run budget from the environment,
// falling back to 30 runs per minute per tenant — each run mutates stores
// and appends ledger rows (issue #66 follow-up of the #64 remainder).
func agentRunLimiterFromEnv() *limiter.Limiter {
	return limiterFromEnv("AGENT_RUN_RATE_LIMIT", "AGENT_RUN_RATE_LIMIT_WINDOW", 30)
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

// auditListHandler serves GET /api/audit: the tenant's newest-first ledger
// page. limit is clamped server-side; viewers may read (read-only role),
// and the ledger is append-only through the stores — this handler never
// writes.
func auditListHandler(store audit.Store) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		limit := 50
		if v := r.URL.Query().Get("limit"); v != "" {
			if n, err := strconv.Atoi(v); err == nil && n > 0 {
				limit = n
			}
		}
		if limit > 100 {
			limit = 100
		}

		items, total, err := store.List(auth.Subject(r.Context()), limit)
		if err != nil {
			httputil.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "store_error"})

			return
		}

		httputil.WriteJSON(w, http.StatusOK, map[string]any{
			"data": items,
			"meta": map[string]any{"limit": limit, "total": total},
		})
	})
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

// chatEndpoint returns CHAT_LLM_URL, falling back to the OpenRouter gateway —
// the default upstream since the free-only stance (issue #70), because its
// free tier serves every AI feature without a paid plan. Only the endpoint
// URL is infrastructure config — the user's LLM key itself never comes from
// the environment (BYOK grep-guard).
func chatEndpoint() string {
	if endpoint := os.Getenv("CHAT_LLM_URL"); endpoint != "" {
		return endpoint
	}

	return llm.OpenRouterEndpoint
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

	userStore, leadsStore, companiesStore, contactsStore, dealsStore, tasksStore, teamsStore, auditStore, closeStore, err := storesFromEnv(log.Default())
	if err != nil {
		// Error strings from the db package are credential-safe by
		// construction: no URL, no token, no DSN ever appears.
		log.Fatal(err)
	}
	defer func() { _ = closeStore.Close() }()

	srv := &http.Server{
		Addr:              ":" + strconv.Itoa(port),
		Handler:           NewMux(userStore, leadsStore, companiesStore, contactsStore, dealsStore, tasksStore, teamsStore, auditStore, llm.NewHTTPClient(chatEndpoint(), llm.DefaultTimeout), serverSecret()),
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
