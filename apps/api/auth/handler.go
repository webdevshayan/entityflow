// Package auth implements registration, login, and the JWT middleware that
// guards every non-public /api route.
package auth

import (
	"net/http"
	"os"
	"strconv"
	"strings"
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
		allowed, retryAfter := budget.Allow(ClientKey(r))
		if !allowed {
			w.Header().Set("Retry-After", strconv.Itoa(retryAfter))
			httputil.WriteJSON(w, http.StatusTooManyRequests, map[string]string{"error": "rate_limited"})
			return
		}

		h.handleLogin(w, r)
	})
}

// ClientKey returns the identity a per-client limiter buckets on — the
// login limiter and the expensive-route limiters (upload, resolve) share
// this keying. Behind the
// Vercel platform RemoteAddr is the shared proxy address, so keying on it
// would put every client into one 429 bucket — a platform-wide login
// lockout. Vercel sets X-Forwarded-For (and the equivalent
// X-Vercel-Forwarded-For) to the client's public IP and overwrites
// client-supplied values to prevent spoofing (vercel.com/docs/headers/
// request-headers), so those headers are preferred when present; RemoteAddr
// remains the fallback for local runs and direct access.
func ClientKey(r *http.Request) string {
	for _, header := range []string{"X-Vercel-Forwarded-For", "X-Forwarded-For"} {
		if key := firstIP(r.Header.Get(header)); key != "" {
			return key
		}
	}

	return r.RemoteAddr
}

// firstIP returns the leftmost address of a comma-separated forwarded-header
// value, trimmed; an empty result means the caller should fall back.
func firstIP(v string) string {
	if i := strings.IndexByte(v, ','); i >= 0 {
		v = v[:i]
	}

	return strings.TrimSpace(v)
}
