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

// dummyHash is a fixed bcrypt hash of a throwaway password. Unknown emails
// are compared against it so an unknown-email login costs the same bcrypt
// work as a known-email one — response timing cannot reveal which emails are
// registered (security flaw #18). Generated once at init.
var dummyHash = func() string {
        hash, err := bcrypt.GenerateFromPassword([]byte("entityflow-timing-parity-dummy"), 10)
        if err != nil {
                panic(err) // bcrypt init failure is unrecoverable for timing parity
        }

        return string(hash)
}()

// handleLogin issues a short-lived HS256 JWT on valid credentials. Wrong
// password and unknown email produce the exact same 401 body — no user
// enumeration — and spend the same bcrypt work — no timing side-channel.
func (h *authHandler) handleLogin(w http.ResponseWriter, r *http.Request) {
        creds, err := decodeCredentials(w, r)
        if err != nil {
                httputil.WriteJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": "invalid_request"})
                return
        }

        user, found := h.store.UserByEmail(creds.Email)
        if !found {
                // Unknown email: burn the same bcrypt compare a real lookup would do,
                // then fail with the identical 401 body (#18).
                _ = passwordMatches(dummyHash, creds.Password)
                httputil.WriteJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid_credentials"})
                return
        }
        if !passwordMatches(user.PasswordHash, creds.Password) {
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
