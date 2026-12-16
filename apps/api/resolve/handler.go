package resolve

// handler.go is the transport layer for POST /api/resolve (issue #8): BYOK
// guard, request validation, tenant scoping and provider-error mapping. The
// clustering pipeline lives in pipeline.go, the key redaction in redact.go.

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"strings"

	"github.com/webdevshayan/entityflow/apps/api/audit"
	"github.com/webdevshayan/entityflow/apps/api/auth"
	"github.com/webdevshayan/entityflow/apps/api/internal/httputil"
	"github.com/webdevshayan/entityflow/apps/api/internal/llm"
	"github.com/webdevshayan/entityflow/apps/api/leads"
)

// maxBodyBytes caps the request body read.
const maxBodyBytes = 1 << 20

// resolveHandler carries the dependencies shared by the resolve endpoints.
type resolveHandler struct {
	store         leads.Store
	provider      Provider
	logger        *log.Logger
	suggestions   SuggestionsStore
	validateModel func(context.Context, string) error
	auditor       audit.Sink
}

// WithModelValidator pins the free-model gate — the hermetic seam tests drive
// so the suite never touches the network. Production keeps llm.ValidateFreeModel.
// Exported like chat.Handler.WithModelValidator so the unused linter can see
// the seam is a deliberate extension point.
func (h *resolveHandler) WithModelValidator(fn func(context.Context, string) error) *resolveHandler {
	h.validateModel = fn

	return h
}

// NewHandler mounts POST /api/resolve plus the suggestions review surface
// (issue #39): GET /api/resolve/suggestions and the per-suggestion
// merge/dismiss transitions. Everything must sit behind auth.RequireAuth:
// the handlers read the verified JWT sub as the tenant. The BYOK key comes
// from X-LLM-API-Key per request and is never persisted.
//
// The audit seam (issue #64 remainder): a merge DELETES duplicate leads and
// a dismiss retires the suggestion — both persist decisions, so both append
// ledger rows. Nil skips recording, matching the CRM convention.
func NewHandler(store leads.Store, provider Provider, logger *log.Logger, auditor audit.Sink) http.Handler {
	h := &resolveHandler{
		store:         store,
		provider:      provider,
		logger:        logger,
		suggestions:   NewInMemorySuggestionsStore(),
		validateModel: llm.ValidateFreeModel,
		auditor:       auditor,
	}

	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/resolve", h.handleResolve)
	mux.HandleFunc("GET /api/resolve/suggestions", h.handleListSuggestions)
	mux.HandleFunc("POST /api/resolve/suggestions/{id}/merge", h.handleMergeSuggestion)
	mux.HandleFunc("POST /api/resolve/suggestions/{id}/dismiss", h.handleDismissSuggestion)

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
		// Model is the caller's free-model pick (issue #70); empty keeps the
		// provider's configured default (openrouter/free in production).
		Model string `json:"model"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, maxBodyBytes)).Decode(&req); err != nil || len(req.LeadIDs) == 0 {
		httputil.WriteJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": "empty_request"})
		return
	}
	if len([]rune(req.Model)) > 200 {
		httputil.WriteJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": "empty_request"})
		return
	}

	// Free-only gate (issue #70): a caller-supplied model must be in the
	// gateway's free catalog. The override is applied to a per-request copy
	// of the provider — the handler shares one provider across concurrent
	// requests, so the receiver is never mutated.
	validate := h.validateModel
	if validate == nil {
		validate = llm.ValidateFreeModel
	}
	provider := h.provider
	if req.Model != "" {
		if err := validate(r.Context(), req.Model); err != nil {
			httputil.WriteJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": "model_not_allowed"})
			return
		}
		if mo, ok := provider.(interface{ WithModel(string) Provider }); ok {
			provider = mo.WithModel(req.Model)
		}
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

	entities, err := h.cluster(r.Context(), apiKey, provider, seeded)
	if err != nil {
		h.writeProviderError(w, err, apiKey)
		return
	}

	// The pipeline's outcome survives the request as tenant-scoped
	// suggestions for the review UI (issue #39).
	h.rememberSuggestions(tenant, entities, seeded)

	httputil.WriteJSON(w, http.StatusOK, map[string]any{"entities": entities})
}

// rememberSuggestions persists the cluster output. Names come from the
// seeded leads; unknown or foreign ids were dropped before clustering, so
// every reference resolves.
func (h *resolveHandler) rememberSuggestions(tenant string, entities []entity, seeded []leads.Lead) {
	names := make(map[string]string, len(seeded))
	for _, lead := range seeded {
		names[lead.ID] = lead.Name
	}

	suggestions := make([]Suggestion, 0, len(entities))
	for _, e := range entities {
		refs := make([]SuggestionLead, 0, len(e.LeadIDs))
		for _, id := range e.LeadIDs {
			refs = append(refs, SuggestionLead{ID: id, Name: names[id]})
		}
		suggestions = append(suggestions, Suggestion{
			ID:         e.ID,
			Name:       e.Name,
			Confidence: e.Confidence,
			Leads:      refs,
		})
	}
	h.suggestions.Save(tenant, suggestions)
}

// handleListSuggestions serves the tenant's pending suggestions, in the
// shape lib/resolve.ts consumes.
func (h *resolveHandler) handleListSuggestions(w http.ResponseWriter, r *http.Request) {
	tenant := auth.Subject(r.Context())
	pending := h.suggestions.ListPending(tenant)

	payload := make([]suggestionPayload, 0, len(pending))
	for _, sug := range pending {
		payload = append(payload, sug.payload())
	}
	httputil.WriteJSON(w, http.StatusOK, map[string]any{"suggestions": payload})
}

// pendingSuggestion resolves the {id} path value against the caller's
// tenant and answers 404/409 for the failure modes, so both action
// handlers share one lookup.
func (h *resolveHandler) pendingSuggestion(w http.ResponseWriter, r *http.Request) (Suggestion, bool) {
	tenant := auth.Subject(r.Context())
	id := r.PathValue("id")

	sug, err := h.suggestions.Get(tenant, id)
	if err != nil {
		httputil.WriteJSON(w, http.StatusNotFound, map[string]string{"error": "not_found"})
		return Suggestion{}, false
	}
	if sug.Status != statusPending {
		httputil.WriteJSON(w, http.StatusConflict, map[string]string{"error": "already_reviewed"})
		return Suggestion{}, false
	}

	return sug, true
}

// handleMergeSuggestion applies the dedup: the canonical (first) lead is
// kept, the cluster's duplicates are deleted, and the suggestion retires.
// Every deleted duplicate lands in the ledger with its pre-delete snapshot
// under the resolve.merge.lead_deleted action; the retirement lands as
// resolve.suggestion.merged (issue #64 remainder).
func (h *resolveHandler) handleMergeSuggestion(w http.ResponseWriter, r *http.Request) {
	sug, ok := h.pendingSuggestion(w, r)
	if !ok {
		return
	}
	tenant := auth.Subject(r.Context())

	for _, ref := range sug.Leads[1:] {
		before, beforeErr := h.store.Get(tenant, ref.ID)
		if err := h.store.Delete(tenant, ref.ID); err == nil && beforeErr == nil {
			audit.RecordMutation(h.auditor, r, "resolve.merge.lead_deleted", "lead", ref.ID, before, nil)
		}
	}
	if err := h.suggestions.SetStatus(tenant, sug.ID, statusMerged); err != nil {
		httputil.WriteJSON(w, http.StatusConflict, map[string]string{"error": "already_reviewed"})
		return
	}

	audit.RecordMutation(h.auditor, r, "resolve.suggestion.merged", "suggestion", sug.ID, nil, sug.payload())
	httputil.WriteJSON(w, http.StatusOK, map[string]string{"status": "merged"})
}

// handleDismissSuggestion retires the suggestion without touching leads —
// a pure review decision. The retirement lands as
// resolve.suggestion.dismissed (issue #64 remainder).
func (h *resolveHandler) handleDismissSuggestion(w http.ResponseWriter, r *http.Request) {
	sug, ok := h.pendingSuggestion(w, r)
	if !ok {
		return
	}
	tenant := auth.Subject(r.Context())

	if err := h.suggestions.SetStatus(tenant, sug.ID, statusDismissed); err != nil {
		httputil.WriteJSON(w, http.StatusConflict, map[string]string{"error": "already_reviewed"})
		return
	}

	audit.RecordMutation(h.auditor, r, "resolve.suggestion.dismissed", "suggestion", sug.ID, nil, sug.payload())
	httputil.WriteJSON(w, http.StatusOK, map[string]string{"status": "dismissed"})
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
	var overBudget *OverBudgetError
	if errors.As(err, &overBudget) {
		h.logger.Printf("resolve: over budget: %d candidate pairs over the %d limit", overBudget.Candidates, overBudget.Limit)
		httputil.WriteJSON(w, http.StatusTooManyRequests, map[string]any{
			"error":      "resolve_budget_exceeded",
			"limit":      overBudget.Limit,
			"candidates": overBudget.Candidates,
		})
		return
	}
	h.logger.Printf("resolve: provider unavailable: %s", redact(err.Error(), apiKey))
	httputil.WriteJSON(w, http.StatusBadGateway, map[string]string{"error": "provider_unavailable"})
}
