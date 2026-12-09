package auth

import (
	"context"
	"net/http"
	"strings"

	"github.com/golang-jwt/jwt/v5"
	"github.com/webdevshayan/entityflow/apps/api/internal/httputil"
)

// ctxKey is the unexported context key holding the verified identity.
type ctxKey struct{}

// Identity is the request's verified actor: the JWT subject re-loaded from
// the user store on every request. Loading per request means a deleted user
// loses access the moment the row is gone (the token alone cannot carry
// them), and role changes apply to live tokens instead of living for the
// token's remaining TTL.
type Identity struct {
	UserID string
	Email  string
	Role   string
}

// Subject returns the verified user id (the tenant id) that RequireAuth
// stored in the request context. It is the compatibility accessor every
// existing handler reads.
func Subject(ctx context.Context) string {
	if id := IdentityFrom(ctx); id != nil {
		return id.UserID
	}

	return ""
}

// IdentityFrom returns the verified identity, or nil when the request never
// passed RequireAuth.
func IdentityFrom(ctx context.Context) *Identity {
	id, _ := ctx.Value(ctxKey{}).(*Identity)

	return id
}

// mutating reports whether the method changes server state — global viewers
// are read-only (issue scope: "auth features like roles, permissions").
func mutating(method string) bool {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return false
	default:
		return true
	}
}

// RequireAuth wraps a handler so it only serves requests carrying a valid,
// unexpired Bearer JWT signed with secret (HS256) whose subject resolves to
// a live user. Global viewers may only issue read methods — every mutation
// answers 403 forbidden. The verified identity is stored in the context for
// downstream handlers via auth.IdentityFrom / auth.Subject.
func RequireAuth(store UserStore, secret string) func(http.Handler) http.Handler {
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
			user, ok := store.UserByID(subject)
			if !ok {
				// Valid signature, dead identity: deleted users (and never-
				// existed subjects) stop here — claims cannot resurrect them.
				unauthorized(w)

				return
			}
			if user.Role == RoleViewer && mutating(r.Method) {
				forbidden(w)

				return
			}

			identity := &Identity{UserID: user.ID, Email: user.Email, Role: user.Role}
			ctx := context.WithValue(r.Context(), ctxKey{}, identity)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// MeHandler answers GET /api/auth/me with the verified identity: the
// session's user id, email, and current global role.
func MeHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := IdentityFrom(r.Context())
		if id == nil {
			unauthorized(w)

			return
		}

		httputil.WriteJSON(w, http.StatusOK, map[string]string{
			"id":    id.UserID,
			"email": id.Email,
			"role":  id.Role,
		})
	})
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

func forbidden(w http.ResponseWriter) {
	httputil.WriteJSON(w, http.StatusForbidden, map[string]string{"error": "forbidden"})
}
