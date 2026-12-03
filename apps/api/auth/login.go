package auth

import (
	"net/http"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/webdevshayan/entityflow/apps/api/internal/httputil"
	"golang.org/x/crypto/bcrypt"
)

// tokenTTL keeps sessions short-lived per the architecture's security model.
const tokenTTL = 15 * time.Minute

// handleLogin issues a short-lived HS256 JWT on valid credentials. Wrong
// password and unknown email produce the exact same 401 body — no user
// enumeration.
func (h *authHandler) handleLogin(w http.ResponseWriter, r *http.Request) {
	creds, err := decodeCredentials(w, r)
	if err != nil {
		httputil.WriteJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": "invalid_request"})
		return
	}

	user, found := h.store.UserByEmail(creds.Email)
	if !found || !passwordMatches(user.PasswordHash, creds.Password) {
		httputil.WriteJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid_credentials"})
		return
	}

	token, err := h.issueToken(user.ID)
	if err != nil {
		httputil.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal"})
		return
	}

	httputil.WriteJSON(w, http.StatusOK, map[string]string{"token": token})
}

// passwordMatches reports whether the plaintext verifies against the stored
// bcrypt hash.
func passwordMatches(hash, password string) bool {
	return bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) == nil
}

// issueToken signs an HS256 JWT whose sub is the user id and whose exp is
// now + tokenTTL.
func (h *authHandler) issueToken(userID string) (string, error) {
	now := time.Now()
	claims := jwt.RegisteredClaims{
		Subject:   userID,
		IssuedAt:  jwt.NewNumericDate(now),
		ExpiresAt: jwt.NewNumericDate(now.Add(tokenTTL)),
	}

	return jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte(h.secret))
}
