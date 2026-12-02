package auth

import (
	"net/http"
	"strings"

	"github.com/golang-jwt/jwt/v5"
	"github.com/webdevshayan/entityflow/apps/api/internal/httputil"
)

// RequireAuth wraps a handler so it only serves requests carrying a valid,
// unexpired Bearer JWT signed with secret (HS256).
func RequireAuth(secret string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			token, ok := bearerToken(r)
			if !ok {
				unauthorized(w)
				return
			}
			if !validToken(token, secret) {
				unauthorized(w)
				return
			}

			next.ServeHTTP(w, r)
		})
	}
}

// bearerToken extracts "<token>" from an "Authorization: Bearer <token>" header.
func bearerToken(r *http.Request) (string, bool) {
	const prefix = "Bearer "

	header := r.Header.Get("Authorization")
	if !strings.HasPrefix(header, prefix) {
		return "", false
	}

	token := strings.TrimPrefix(header, prefix)

	return token, token != ""
}

// validToken parses and verifies an HS256 token against the secret.
func validToken(token, secret string) bool {
	parsed, err := jwt.Parse(token, func(*jwt.Token) (any, error) { return []byte(secret), nil },
		jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}))

	return err == nil && parsed.Valid
}

func unauthorized(w http.ResponseWriter) {
	httputil.WriteJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid_token"})
}
