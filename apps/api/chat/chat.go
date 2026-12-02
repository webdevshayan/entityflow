// Package chat implements POST /api/chat — the tenant-scoped conversation
// with an LLM assistant about the user's leads (issue #11). It builds on the
// auth middleware (#2) and shares the provider client with the resolve
// pipeline (#8) via internal/llm, so BYOK key handling lives in exactly one
// place.
//
// BYOK contract: the user's key rides the X-LLM-API-Key header, is held in
// memory for the duration of the request only, and is redacted from every
// log line and error body.
//
// Rate limiting hook for #13: ServeHTTP is the single choke point every chat
// request passes through. The per-subject in-memory limiter (#13) slots in
// immediately after the auth middleware has verified the subject (a 429
// before any provider work) — no other change is needed to add it.
package chat

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"strings"

	"github.com/webdevshayan/entityflow/apps/api/internal/httputil"
	"github.com/webdevshayan/entityflow/apps/api/internal/llm"
)

const (
	// MaxMessageRunes caps one user message; a larger body is rejected with
	// 422 before it can reach the provider.
	MaxMessageRunes = 4000
	// maxBodyBytes caps the whole request payload (message + history) so a
	// hostile client cannot balloon memory before validation.
	maxBodyBytes = 1 << 20
)

// Handler serves POST /api/chat behind auth.RequireAuth.
type Handler struct {
	provider llm.Client
}

// NewHandler returns a chat handler backed by the given provider client.
func NewHandler(provider llm.Client) *Handler {
	return &Handler{provider: provider}
}

// historyTurn is one prior exchange sent for conversational context. Roles
// are passed through as given; #13's hardening pass may restrict them to
// user/assistant — pass-through keeps this handler minimal for now.
type historyTurn struct {
	Role    llm.Role `json:"role"`
	Content string   `json:"content"`
}

type chatRequest struct {
	Message string        `json:"message"`
	History []historyTurn `json:"history"`
}

// errInvalidMessage is the single envelope for every rejected payload:
// malformed JSON, an empty/blank message, or one over MaxMessageRunes.
var errInvalidMessage = errors.New("invalid_message")

// parseChatRequest decodes the chat payload (capped at maxBodyBytes) and
// validates it, returning the trimmed user message plus the conversation
// history. Anything malformed or oversized maps to 422 invalid_message.
func parseChatRequest(r *http.Request) (string, []llm.Message, error) {
	var req chatRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, maxBodyBytes)).Decode(&req); err != nil {
		return "", nil, errInvalidMessage
	}

	message := strings.TrimSpace(req.Message)
	if message == "" || len([]rune(message)) > MaxMessageRunes {
		return "", nil, errInvalidMessage
	}

	messages := make([]llm.Message, 0, len(req.History)+1)
	for _, turn := range req.History {
		messages = append(messages, llm.Message{Role: turn.Role, Content: turn.Content})
	}

	return message, messages, nil
}

// ServeHTTP validates the BYOK header and the message, forwards the full
// conversation context to the provider exactly once, and maps provider
// failures to the API-wide error envelope without ever leaking the key.
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// Rate limiting hook for #13: insert the per-subject 429 check here,
	// using auth.Subject(r.Context()) as the bucket key.
	apiKey := r.Header.Get("X-LLM-API-Key")
	if apiKey == "" {
		httputil.WriteJSON(w, http.StatusUnauthorized, map[string]string{"error": "byok_key_required"})
		return
	}

	message, messages, err := parseChatRequest(r)
	if err != nil {
		httputil.WriteJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": "invalid_message"})
		return
	}
	messages = append(messages, llm.Message{Role: llm.RoleUser, Content: message})

	reply, err := h.provider.Complete(r.Context(), messages, apiKey)
	if err != nil {
		// Log stays static by design (gosec G706): the provider's message
		// reaches the key's owner in the redacted response envelope instead,
		// and the key never reaches the logs in any form.
		log.Printf("chat: provider call failed")
		status, payload := mapProviderError(err, apiKey)
		httputil.WriteJSON(w, status, payload)
		return
	}

	httputil.WriteJSON(w, http.StatusOK, map[string]string{"reply": reply})
}

// mapProviderError translates the llm error taxonomy into the API envelope:
// key rejection → 402 with a redacted provider message, everything else →
// 502 provider_unavailable.
func mapProviderError(err error, apiKey string) (int, map[string]string) {
	var perr *llm.ProviderError
	if errors.As(err, &perr) && errors.Is(perr.Kind, llm.ErrKeyRejected) {
		return http.StatusPaymentRequired, map[string]string{
			"error":   "byok_key_rejected",
			"message": llm.Redact(perr.Message, apiKey),
		}
	}

	return http.StatusBadGateway, map[string]string{"error": "provider_unavailable"}
}
