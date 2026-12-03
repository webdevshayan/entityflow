package auth

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/mail"

	"github.com/webdevshayan/entityflow/apps/api/internal/httputil"
	"golang.org/x/crypto/bcrypt"
)

// minPasswordLength keeps obviously weak passwords out at the edge; a stricter
// policy is issue #13's job.
const minPasswordLength = 8

// Input bounds for unauthenticated credential bodies. maxPasswordBytes
// mirrors bcrypt's 72-byte input limit: longer passwords make
// GenerateFromPassword error, which would answer register with a misleading
// 500 — reject them at the edge instead. maxEmailBytes matches the leads
// API's email cap (320) so a hostile body cannot mint oversized map keys in
// the user store.
const (
	maxPasswordBytes = 72
	maxEmailBytes    = 320
)

// credentials is the request body shared by register and login.
type credentials struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

// errInvalidRequest covers every 422 case: malformed JSON, missing fields,
// unparseable email, too-short password.
var errInvalidRequest = errors.New("invalid request")

// decodeCredentials parses and validates the request body.
func decodeCredentials(w http.ResponseWriter, r *http.Request) (credentials, error) {
	var creds credentials

	body := http.MaxBytesReader(w, r.Body, 1<<20)
	if err := json.NewDecoder(body).Decode(&creds); err != nil {
		return creds, errInvalidRequest
	}
	if len(creds.Email) > maxEmailBytes || len(creds.Password) > maxPasswordBytes {
		return creds, errInvalidRequest
	}
	if _, err := mail.ParseAddress(creds.Email); err != nil || len(creds.Password) < minPasswordLength {
		return creds, errInvalidRequest
	}

	return creds, nil
}

// handleRegister creates the user with a bcrypt-hashed password. The response
// is deliberately identical for new and already-registered emails — a 409
// "email_taken" would let an attacker enumerate which addresses have accounts
// (security flaw #19). Both paths answer 201 {"status":"created"}; duplicates
// are silently absorbed, and a real duplicate simply cannot log in with the
// attacker-supplied password. Email verification (#13) closes the UX gap.
func (h *authHandler) handleRegister(w http.ResponseWriter, r *http.Request) {
	creds, err := decodeCredentials(w, r)
	if err != nil {
		httputil.WriteJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": "invalid_request"})
		return
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(creds.Password), 10)
	if err != nil {
		httputil.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal"})
		return
	}

	_, err = h.store.CreateUser(creds.Email, string(hash))
	if err != nil && !errors.Is(err, ErrEmailTaken) {
		httputil.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal"})
		return
	}

	// Same response for created and duplicate: no status or body difference
	// an attacker could measure. The bcrypt cost above already equalizes the
	// request timing for both paths.
	httputil.WriteJSON(w, http.StatusCreated, map[string]string{"status": "created"})
}
