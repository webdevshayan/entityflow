package resolve

// handler.go is the transport layer for POST /api/resolve (issue #8): BYOK
// guard, request validation, tenant scoping and provider-error mapping. The
// clustering pipeline lives in pipeline.go, the key redaction in redact.go.

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"strings"

	"github.com/webdevshayan/entityflow/apps/api/auth"
	"github.com/webdevshayan/entityflow/apps/api/internal/httputil"
	"github.com/webdevshayan/entityflow/apps/api/leads"
)

// maxBodyBytes caps the request body read.
const maxBodyBytes = 1 << 20

// resolveHandler carries the dependencies shared by the resolve endpoints.
type resolveHandler struct {
	store    leads.Store
	provider Provider
	logger   *log.Logger
}

// NewHandler mounts POST /api/resolve. It must sit behind auth.RequireAuth:
// the handler reads the verified JWT sub as the tenant. The BYOK key comes
// from X-LLM-API-Key per request and is never persisted.
func NewHandler(store leads.Store, provider Provider, logger *log.Logger) http.Handler {
	h := &resolveHandler{store: store, provider: provider, logger: logger}

	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/resolve", h.handleResolve)

	return mux
}

// handleResolve clusters the requested tenant leads into entities.
//
// Response shapes:
//
//	200 {"entities":[{"id":"ent_..","name":..,"lead_ids":[..],"confidence":0.93}]}
//	401 {"error":"byok_key_required"}          — no X-LLM-API-Key header
//	402 {"error":"provider_key_rejected","message":"..redacted.."}
//	422 {"error":"empty_request"}              — no lead_ids at all
//	422 {"error":"no_candidates"}              — fewer than 2 tenant leads
//	502 {"error":"provider_unavailable"}       — provider 5xx/timeout/bad verdict
func (h *resolveHandler) handleResolve(w http.ResponseWriter, r *http.Request) {
	apiKey := strings.TrimSpace(r.Header.Get("X-LLM-API-Key"))
	if apiKey == "" {
		httputil.WriteJSON(w, http.StatusUnauthorized, map[string]string{"error": "byok_key_required"})
		return
	}

	var req struct {
		LeadIDs []string `json:"lead_ids"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, maxBodyBytes)).Decode(&req); err != nil || len(req.LeadIDs) == 0 {
		httputil.WriteJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": "empty_request"})
		return
	}

	tenant := auth.Subject(r.Context())
	seeded := make([]leads.Lead, 0, len(req.LeadIDs))
	seen := map[string]bool{}
	for _, id := range req.LeadIDs {
		if seen[id] {
			continue
		}
		seen[id] = true
		lead, err := h.store.Get(tenant, id)
		if err != nil {
			continue // unknown or foreign id: dropped, never adjudicated
		}
		seeded = append(seeded, lead)
	}
	if len(seeded) < 2 {
		httputil.WriteJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": "no_candidates"})
		return
	}

	entities, err := h.cluster(r.Context(), apiKey, seeded)
	if err != nil {
		h.writeProviderError(w, err, apiKey)
		return
	}

	httputil.WriteJSON(w, http.StatusOK, map[string]any{"entities": entities})
}

// writeProviderError maps provider failures to their envelopes. Every
// message is redacted with the request's key before it reaches a response
// body or a log line.
func (h *resolveHandler) writeProviderError(w http.ResponseWriter, err error, apiKey string) {
	var rejected *KeyRejectedError
	if errors.As(err, &rejected) {
		h.logger.Printf("resolve: provider rejected the user key")
		httputil.WriteJSON(w, http.StatusPaymentRequired, map[string]string{
			"error":   "provider_key_rejected",
			"message": redact(rejected.Message, apiKey),
		})
		return
	}
	h.logger.Printf("resolve: provider unavailable: %s", redact(err.Error(), apiKey))
	httputil.WriteJSON(w, http.StatusBadGateway, map[string]string{"error": "provider_unavailable"})
}
