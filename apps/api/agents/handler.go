// handler.go is the transport layer for the agents surface: POST
// /api/agent/run dispatches one agent and GET /api/agent/runs (+/{id})
// serves the persisted run log. Everything sits behind auth.RequireAuth —
// the handlers read the verified JWT sub as the tenant. These endpoints are
// deterministic rule engines over stored data: they never call an external
// AI provider and never touch the BYOK header.

package agents

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"github.com/webdevshayan/entityflow/apps/api/auth"
	"github.com/webdevshayan/entityflow/apps/api/internal/httputil"
)

// maxBodyBytes caps the run request body read.
const maxBodyBytes = 1 << 20

// agentsHandler carries the endpoints' shared dependency.
type agentsHandler struct {
	dispatcher *Dispatcher
}

// NewHandler mounts the agents routes.
func NewHandler(dispatcher *Dispatcher) http.Handler {
	h := &agentsHandler{dispatcher: dispatcher}

	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/agent/run", h.handleRun)
	mux.HandleFunc("GET /api/agent/runs", h.handleListRuns)
	mux.HandleFunc("GET /api/agent/runs/{id}", h.handleGetRun)

	return mux
}

// runBody is the dispatcher payload. entity_type/entity_id are required by
// the per-entity agents and ignored by the tenant-scan agents.
type runBody struct {
	Agent      string `json:"agent"`
	EntityType string `json:"entity_type"`
	EntityID   string `json:"entity_id"`
}

// handleRun dispatches one agent run and returns the persisted log entry.
//
// Response shapes:
//
//	200 {id, agent, input_summary, output, confidence, created_at}
//	404 {"error":"not_found"}          — entity_id resolves to nothing
//	422 {"error":"validation_failed"}  — blank agent or malformed body
//	422 {"error":"unsupported_agent"}  — unknown agent name
//	422 {"error":"entity_required"}    — per-entity agent without an entity
func (h *agentsHandler) handleRun(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)

	var body runBody
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Agent == "" {
		httputil.WriteJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": "validation_failed"})

		return
	}

	run, err := h.dispatcher.Run(auth.Subject(r.Context()), body.Agent, body.EntityType, body.EntityID)
	if err != nil {
		writeDispatcherError(w, err)

		return
	}

	httputil.WriteJSON(w, http.StatusOK, run)
}

// handleListRuns serves one page of the tenant's run log, newest first.
func (h *agentsHandler) handleListRuns(w http.ResponseWriter, r *http.Request) {
	page, limit := pageParams(r)

	items, total, err := h.dispatcher.runs.List(auth.Subject(r.Context()), page, limit)
	if err != nil {
		httputil.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "store_error"})

		return
	}

	httputil.WriteJSON(w, http.StatusOK, map[string]any{
		"data": items,
		"meta": map[string]int{"page": page, "limit": limit, "total": total},
	})
}

// handleGetRun serves one run from the log; unknown and foreign ids 404.
func (h *agentsHandler) handleGetRun(w http.ResponseWriter, r *http.Request) {
	run, err := h.dispatcher.runs.Get(auth.Subject(r.Context()), r.PathValue("id"))
	if err != nil {
		if !errors.Is(err, ErrRunNotFound) {
			httputil.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "store_error"})

			return
		}
		httputil.WriteJSON(w, http.StatusNotFound, map[string]string{"error": "not_found"})

		return
	}

	httputil.WriteJSON(w, http.StatusOK, run)
}

// writeDispatcherError maps the dispatcher's error taxonomy onto statuses.
func writeDispatcherError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrUnknownAgent):
		httputil.WriteJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": "unsupported_agent"})
	case errors.Is(err, ErrEntityRequired):
		httputil.WriteJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": "entity_required"})
	case errors.Is(err, ErrEntityNotFound):
		httputil.WriteJSON(w, http.StatusNotFound, map[string]string{"error": "not_found"})
	default:
		httputil.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "agent_failed"})
	}
}

// pageParams reads ?page=&limit= with the shared contract defaults.
func pageParams(r *http.Request) (int, int) {
	const (
		defaultPage  = 1
		defaultLimit = 25
		maxPage      = 1_000_000
	)

	page := intParam(r, "page", defaultPage)
	limit := intParam(r, "limit", defaultLimit)
	if page < 1 {
		page = 1
	}
	if page > maxPage {
		page = maxPage
	}
	if limit < 1 {
		limit = defaultLimit
	}
	if limit > 100 {
		limit = 100
	}

	return page, limit
}

// intParam reads one integer query parameter, falling back on absence or junk.
func intParam(r *http.Request, name string, fallback int) int {
	raw := r.URL.Query().Get(name)
	if raw == "" {
		return fallback
	}

	n, err := strconv.Atoi(raw)
	if err != nil {
		return fallback
	}

	return n
}
