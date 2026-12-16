// Package aimodels implements GET /api/ai/models (issue #70) — the free-model
// catalog the BYOK surfaces fetch to populate their model selector. It reads
// the gateway's public listing through the shared llm catalog cache and
// returns only models that cost nothing, so the selector physically cannot
// offer a paid option.
package aimodels

import (
	"context"
	"net/http"
	"sort"

	"github.com/webdevshayan/entityflow/apps/api/internal/httputil"
	"github.com/webdevshayan/entityflow/apps/api/internal/llm"
)

// fetchFunc is the injectable catalog seam; tests point it at a stub.
type fetchFunc func(ctx context.Context) ([]llm.FreeModel, error)

// Handler serves GET /api/ai/models behind auth.RequireAuth (every /api route
// outside health/auth carries the guard; the catalog is harmless data but the
// consistent wall is cheaper to audit than exceptions).
type Handler struct {
	fetch fetchFunc
}

// NewHandler returns a handler backed by the process-wide cached catalog.
func NewHandler() *Handler {
	return &Handler{fetch: llm.CachedFreeModels}
}

// NewHandlerWithFetcher pins the catalog seam — the hermetic hook tests drive
// so the suite never touches the network.
func NewHandlerWithFetcher(fetch fetchFunc) *Handler {
	return &Handler{fetch: fetch}
}

// ServeHTTP answers with {"models":[...], "default": "..."} — models sorted
// by descending context length then id, so the widest free models lead the
// selector.
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	models, err := h.fetch(r.Context())
	if err != nil {
		httputil.WriteJSON(w, http.StatusBadGateway, map[string]string{"error": "provider_unavailable"})
		return
	}

	sort.Slice(models, func(i, j int) bool {
		if models[i].ContextLength != models[j].ContextLength {
			return models[i].ContextLength > models[j].ContextLength
		}

		return models[i].ID < models[j].ID
	})

	httputil.WriteJSON(w, http.StatusOK, map[string]any{
		"models":  models,
		"default": llm.DefaultFreeModel,
	})
}
