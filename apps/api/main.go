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
	"github.com/webdevshayan/entityflow/apps/api/leads"
	"github.com/webdevshayan/entityflow/apps/api/leads/upload"
	"github.com/webdevshayan/entityflow/apps/api/resolve"
)

// NewMux wires every API route in one place so routing stays flat and easy
// to audit. Public: /api/health and /api/auth/*; every other /api route is
// wrapped in auth.RequireAuth — new protected routes must follow the pattern.
func NewMux(store auth.UserStore, leadsStore leads.Store, secret string) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/health", HealthHandler)
	mux.Handle("/api/auth/", auth.NewAuthHandler(store, secret))

	// One composed handler for both the exact path (create/list) and the
	// {id} subtree (get/patch/delete); the leads mux routes by method.
	leadsAPI := auth.RequireAuth(secret)(leads.NewLeadsHandler(leadsStore))
	mux.Handle("/api/leads", leadsAPI)
	mux.Handle("/api/leads/", leadsAPI)

	// CSV bulk import; the exact-with-method pattern outranks the
	// /api/leads/ subtree above.
	mux.Handle("/api/leads/upload", auth.RequireAuth(secret)(upload.NewHandler(leadsStore)))

	// LLM entity resolution: the provider client talks to any
	// OpenAI-compatible backend (LLM_BASE_URL / LLM_MODEL) with the user's
	// own BYOK key forwarded per request on X-LLM-API-Key.
	provider := resolve.NewHTTPProvider(
		envOrDefault("LLM_BASE_URL", "https://api.openai.com/v1"),
		envOrDefault("LLM_MODEL", "gpt-4o-mini"),
		15*time.Second,
	)
	mux.Handle("/api/resolve", auth.RequireAuth(secret)(resolve.NewHandler(leadsStore, provider, log.Default())))

	return mux
}

// envOrDefault reads an env var, falling back when unset or blank.
func envOrDefault(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}

	return fallback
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

	srv := &http.Server{
		Addr:              ":" + strconv.Itoa(port),
		Handler:           NewMux(auth.NewInMemoryUserStore(), leads.NewInMemoryStore(), serverSecret()),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	// No port in the log line: PORT is env-derived and gosec's log-injection
	// guard (G706) rightly distrusts it. The address still uses the value.
	log.Println("entityflow api listening")
	if err := srv.ListenAndServe(); err != nil {
		log.Fatal(err)
	}
}
