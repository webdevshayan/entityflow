// Package auth implements registration, login, and the JWT middleware that
// guards every non-public /api route.
package auth

import (
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/webdevshayan/entityflow/apps/api/internal/httputil"
	"github.com/webdevshayan/entityflow/apps/api/internal/limiter"
)

// authHandler carries the dependencies shared by the auth endpoints.
type authHandler struct {
	store  UserStore
	secret string
}

// NewAuthHandler mounts the public auth routes: POST /api/auth/register and
// POST /api/auth/login. Login is rate limited per client (issue #13):
// AUTH_RATE_LIMIT attempts per AUTH_RATE_LIMIT_WINDOW, so brute-force runs
// answer 429 before they reach the credential check.
func NewAuthHandler(store UserStore, secret string) http.Handler {
	return NewAuthHandlerWithLimiter(store, secret, loginLimiterFromEnv())
}

// NewAuthHandlerWithLimiter mounts the auth routes behind an explicitly
// supplied login budget — the dependency-injection seam that lets tests
// drive window resets with a fake clock instead of wall-clock sleeps.
func NewAuthHandlerWithLimiter(store UserStore, secret string, budget *limiter.Limiter) http.Handler {
	h := &authHandler{store: store, secret: secret}

	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/auth/register", h.handleRegister)
	mux.Handle("POST /api/auth/login", rateLimitedLogin(h, budget))

	return mux
}

// loginLimiterFromEnv reads the threshold and window from the environment,
// falling back to 5 attempts per minute.
func loginLimiterFromEnv() *limiter.Limiter {
	limit := 5
	if v := os.Getenv("AUTH_RATE_LIMIT"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			limit = n
		}
	}

	window := time.Minute
	if v := os.Getenv("AUTH_RATE_LIMIT_WINDOW"); v != "" {
		if d, err := time.ParseDuration(v); err == nil && d > 0 {
			window = d
		}
	}

	return limiter.New(limit, window)
}

// rateLimitedLogin gates the login endpoint on the per-client fixed-window
// budget; over-budget clients get 429 with a Retry-After hint.
func rateLimitedLogin(h *authHandler, budget *limiter.Limiter) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		allowed, retryAfter := budget.Allow(r.RemoteAddr)
		if !allowed {
			w.Header().Set("Retry-After", strconv.Itoa(retryAfter))
			httputil.WriteJSON(w, http.StatusTooManyRequests, map[string]string{"error": "rate_limited"})
			return
		}

		h.handleLogin(w, r)
	})
}
