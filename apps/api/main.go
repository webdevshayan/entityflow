// Command api is the EntityFlow backend. Locally it runs as a standard
// net/http server (`go run .`); in production Vercel routes /api/* to it
// (see vercel.json rewrites).
package main

import (
	"crypto/rand"
	"encoding/hex"
	"log"
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/webdevshayan/entityflow/apps/api/auth"
	"github.com/webdevshayan/entityflow/apps/api/chat"
	"github.com/webdevshayan/entityflow/apps/api/internal/llm"
	"github.com/webdevshayan/entityflow/apps/api/leads"
)

// NewMux wires every API route in one place so routing stays flat and easy
// to audit. Public: /api/health and /api/auth/*; every other /api route is
// wrapped in auth.RequireAuth — new protected routes must follow the pattern.
func NewMux(store auth.UserStore, leadsStore leads.Store, chatProvider llm.Client, secret string) http.Handler {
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

	// Security headers ride on every response (issue #13).
	return securityHeaders(mux)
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

func main() {
	port := portFromEnv(os.Getenv("PORT"))

	srv := &http.Server{
		Addr:              ":" + strconv.Itoa(port),
		Handler:           NewMux(auth.NewInMemoryUserStore(), leads.NewInMemoryStore(), llm.NewHTTPClient(chatEndpoint(), llm.DefaultTimeout), serverSecret()),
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
