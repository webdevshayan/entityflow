package auth

import (
	"context"
	"net/http"
	"strings"

	"github.com/golang-jwt/jwt/v5"
	"github.com/webdevshayan/entityflow/apps/api/internal/httputil"
)

// ctxKey is the unexported context key holding the verified JWT subject.
type ctxKey struct{}

// Subject returns the JWT subject (the user id, used as the tenant id) that
// RequireAuth verified and stored in the request context.
func Subject(ctx context.Context) string {
	subject, _ := ctx.Value(ctxKey{}).(string)

	return subject
}

// RequireAuth wraps a handler so it only serves requests carrying a valid,
// unexpired Bearer JWT signed with secret (HS256). The verified subject is
// stored in the context for downstream handlers via auth.Subject.
func RequireAuth(secret string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			token, ok := bearerToken(r)
			if !ok {
				unauthorized(w)
				return
			}
			subject, ok := verifiedSubject(token, secret)
			if !ok {
				unauthorized(w)
				return
			}

			ctx := context.WithValue(r.Context(), ctxKey{}, subject)
			next.ServeHTTP(w, r.WithContext(ctx))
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

// verifiedSubject parses and verifies an HS256 token against the secret and
// returns its subject claim.
func verifiedSubject(token, secret string) (string, bool) {
	parsed, err := jwt.Parse(token, func(*jwt.Token) (any, error) { return []byte(secret), nil },
		jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}))
	if err != nil || !parsed.Valid {
		return "", false
	}

	claims, ok := parsed.Claims.(jwt.MapClaims)
	if !ok {
		return "", false
	}
	subject, err := claims.GetSubject()
	if err != nil || subject == "" {
		return "", false
	}

	return subject, true
}

func unauthorized(w http.ResponseWriter) {
	httputil.WriteJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid_token"})
}
