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
	"github.com/webdevshayan/entityflow/apps/api/resolve"
)

// NewMux wires every API route in one place so routing stays flat and easy
// to audit. Public: /api/health and /api/auth/*; every other /api route is
// wrapped in auth.RequireAuth — new protected routes must follow the pattern.
// A nil resolveProvider falls back to the environment-configured default so
// tests can wire the mux without a reachable LLM gateway.
func NewMux(store auth.UserStore, leadsStore leads.Store, resolveProvider resolve.Provider, secret string) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/health", HealthHandler)
	mux.Handle("/api/auth/", auth.NewAuthHandler(store, secret))

	// One composed handler for both the exact path (create/list) and the
	// {id} subtree (get/patch/delete); the leads mux routes by method.
	leadsAPI := auth.RequireAuth(secret)(leads.NewLeadsHandler(leadsStore))
	mux.Handle("/api/leads", leadsAPI)
	mux.Handle("/api/leads/", leadsAPI)

	// Entity resolution (#8): the user's LLM key rides the X-LLM-API-Key
	// header per request and is redacted from every log and error body.
	if resolveProvider == nil {
		resolveProvider = resolveProviderFromEnv()
	}
	resolveAPI := auth.RequireAuth(secret)(resolve.NewHandler(leadsStore, resolveProvider))
	mux.Handle("POST /api/resolve", resolveAPI)

	return mux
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

// resolveProviderFromEnv builds the production LLM provider for entity
// resolution. Only the endpoint URL is infrastructure configuration (see
// .env.example); the user's API key itself never comes from the environment
// — it rides the X-LLM-API-Key header per request, which is exactly what the
// BYOK grep-guard in scripts/validate-config.sh protects.
func resolveProviderFromEnv() resolve.Provider {
	endpoint := os.Getenv("RESOLVE_LLM_URL")
	if endpoint == "" {
		endpoint = resolve.DefaultLLMURL
	}

	return resolve.NewHTTPProvider(endpoint, resolve.ProviderTimeout)
}

func main() {
	port := portFromEnv(os.Getenv("PORT"))

	srv := &http.Server{
		Addr:              ":" + strconv.Itoa(port),
		Handler:           NewMux(auth.NewInMemoryUserStore(), leads.NewInMemoryStore(), resolveProviderFromEnv(), serverSecret()),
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
