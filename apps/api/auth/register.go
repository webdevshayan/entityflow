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
	if _, err := mail.ParseAddress(creds.Email); err != nil || len(creds.Password) < minPasswordLength {
		return creds, errInvalidRequest
	}

	return creds, nil
}

// handleRegister creates the user with a bcrypt-hashed password and returns
// only id + email — never the hash.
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

	user, err := h.store.CreateUser(creds.Email, string(hash))
	if errors.Is(err, ErrEmailTaken) {
		httputil.WriteJSON(w, http.StatusConflict, map[string]string{"error": "email_taken"})
		return
	}
	if err != nil {
		httputil.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal"})
		return
	}

	httputil.WriteJSON(w, http.StatusCreated, map[string]string{"id": user.ID, "email": user.Email})
}
