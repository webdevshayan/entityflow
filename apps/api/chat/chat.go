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
	"context"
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
	// MaxHistoryTurns bounds the conversation context; the documented
	// contract sends a handful of turns, not a dump. Anything larger is 422.
	MaxHistoryTurns = 50
	// maxHistoryTurnRunes caps one history turn — the same budget as a user
	// message — so a single turn cannot smuggle an oversized payload past
	// the body cap's blind spot.
	maxHistoryTurnRunes = MaxMessageRunes
)

// Handler serves POST /api/chat behind auth.RequireAuth.
type Handler struct {
	provider      llm.Client
	validateModel func(context.Context, string) error
}

// NewHandler returns a chat handler backed by the given provider client and
// the production free-model gate.
func NewHandler(provider llm.Client) *Handler {
	return &Handler{provider: provider, validateModel: llm.ValidateFreeModel}
}

// WithModelValidator pins the free-model gate — the hermetic seam tests drive
// so the suite never touches the network. Production keeps llm.ValidateFreeModel.
func (h *Handler) WithModelValidator(fn func(context.Context, string) error) *Handler {
	h.validateModel = fn

	return h
}

// historyTurn is one prior exchange sent for conversational context. Only
// the two conversational roles are accepted (the handler-level allow-list
// matches the documented contract in chat_test.go): foreign roles such as
// "system" would let a client inject provider-level instructions, and
// unknown roles just come back as provider 400s mapped to 502 noise.
type historyTurn struct {
	Role    llm.Role `json:"role"`
	Content string   `json:"content"`
}

type chatRequest struct {
	Message string        `json:"message"`
	History []historyTurn `json:"history"`
	// Model is the caller's free-model pick (issue #70). Empty means the
	// route default (llm.DefaultFreeModel); anything else is validated
	// against the free catalog before it reaches the provider.
	Model string `json:"model"`
}

// errInvalidMessage is the single envelope for every rejected payload:
// malformed JSON, an empty/blank or oversized message, or a history that is
// too long, carries a foreign role, or contains an oversized turn.
var errInvalidMessage = errors.New("invalid_message")

// parseChatRequest decodes the chat payload (capped at maxBodyBytes) and
// validates it, returning the trimmed user message, the conversation history,
// and the requested model ("" when unset). Anything malformed or oversized
// maps to 422 invalid_message — including history with foreign roles, too
// many turns, or an oversized turn. The model is length-checked here and
// validated against the free catalog by ServeHTTP (a networked check).
func parseChatRequest(r *http.Request) (string, []llm.Message, string, error) {
	var req chatRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, maxBodyBytes)).Decode(&req); err != nil {
		return "", nil, "", errInvalidMessage
	}

	message := strings.TrimSpace(req.Message)
	if message == "" || len([]rune(message)) > MaxMessageRunes {
		return "", nil, "", errInvalidMessage
	}
	if len(req.History) > MaxHistoryTurns {
		return "", nil, "", errInvalidMessage
	}
	if len([]rune(req.Model)) > 200 {
		return "", nil, "", errInvalidMessage
	}

	messages := make([]llm.Message, 0, len(req.History)+1)
	for _, turn := range req.History {
		if turn.Role != llm.RoleUser && turn.Role != llm.RoleAssistant {
			return "", nil, "", errInvalidMessage
		}
		if len([]rune(turn.Content)) > maxHistoryTurnRunes {
			return "", nil, "", errInvalidMessage
		}

		messages = append(messages, llm.Message{Role: turn.Role, Content: turn.Content})
	}

	return message, messages, req.Model, nil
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

	message, messages, model, err := parseChatRequest(r)
	if err != nil {
		httputil.WriteJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": "invalid_message"})
		return
	}

	// Free-only gate (issue #70): a caller-supplied model must be in the
	// gateway's free catalog before it can reach the provider. The default
	// (empty pick) is OpenRouter's free auto-router, so the zero-cost stance
	// holds for callers that never send a model at all.
	if model == "" {
		model = llm.DefaultFreeModel
	}
	validate := h.validateModel
	if validate == nil {
		validate = llm.ValidateFreeModel
	}
	if err := validate(r.Context(), model); err != nil {
		httputil.WriteJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": "model_not_allowed"})
		return
	}

	messages = append(messages, llm.Message{Role: llm.RoleUser, Content: message})

	var reply string
	if mc, ok := h.provider.(llm.ModelClient); ok {
		reply, err = mc.CompleteModel(r.Context(), messages, apiKey, model)
	} else {
		reply, err = h.provider.Complete(r.Context(), messages, apiKey)
	}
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
