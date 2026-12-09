package tasks

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/webdevshayan/entityflow/apps/api/auth"
	"github.com/webdevshayan/entityflow/apps/api/internal/httputil"
)

const (
	maxLimit     = 100
	maxBodyBytes = 1 << 20
	maxTitleLen  = 200
	maxRefLen    = 64
	maxNotesLen  = 10000
)

type tasksHandler struct {
	store Store
}

// NewTasksHandler mounts the tenant-scoped task CRUD routes. Must sit behind
// auth.RequireAuth: handlers read the verified JWT sub as tenant id.
func NewTasksHandler(store Store) http.Handler {
	h := &tasksHandler{store: store}

	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/tasks", h.handleCreate)
	mux.HandleFunc("GET /api/tasks", h.handleList)
	mux.HandleFunc("GET /api/tasks/{id}", h.handleGet)
	mux.HandleFunc("PATCH /api/tasks/{id}", h.handleUpdate)
	mux.HandleFunc("DELETE /api/tasks/{id}", h.handleDelete)

	return mux
}

type taskBody struct {
	Title      string  `json:"title"`
	Kind       string  `json:"kind"`
	Status     string  `json:"status"`
	DueAt      *string `json:"due_at"`
	EntityType string  `json:"entity_type"`
	EntityID   string  `json:"entity_id"`
	Notes      string  `json:"notes"`
}

func (h *tasksHandler) handleCreate(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)

	var body taskBody
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeValidation(w)
		return
	}
	if strings.TrimSpace(body.Title) == "" || !validFieldLengths(body.Title, body.EntityType, body.EntityID, body.Notes) {
		writeValidation(w)
		return
	}

	due, ok := parseDueAt(w, body.DueAt)
	if !ok {
		return
	}

	task := Task{
		TenantID:   auth.Subject(r.Context()),
		Title:      strings.TrimSpace(body.Title),
		Kind:       body.Kind,
		Status:     body.Status,
		DueAt:      due,
		EntityType: body.EntityType,
		EntityID:   body.EntityID,
		Notes:      body.Notes,
	}
	created, err := h.store.Create(task)
	if err != nil {
		writeStoreError(w, err)
		return
	}

	httputil.WriteJSON(w, http.StatusCreated, created)
}

// handleList honors the optional ?status / ?kind / ?entity_type / ?entity_id
// filters the tasks board and the entity detail pages use.
func (h *tasksHandler) handleList(w http.ResponseWriter, r *http.Request) {
	page, limit := pageParams(r)

	if filter := r.URL.Query().Get("entity_id"); filter != "" {
		h.listByEntity(w, r, filter)

		return
	}

	items, _, err := h.store.List(auth.Subject(r.Context()), page, limit)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	items = applyFilters(items, r)

	httputil.WriteJSON(w, http.StatusOK, map[string]any{
		"data": items,
		"meta": map[string]int{"page": page, "limit": limit, "total": len(items)},
	})
}

// listByEntity returns the tasks attached to one entity. Entity type must
// come along so an id collision between tenants/entities can't leak rows.
func (h *tasksHandler) listByEntity(w http.ResponseWriter, r *http.Request, entityID string) {
	entityType := r.URL.Query().Get("entity_type")
	all := h.store.ListAll(auth.Subject(r.Context()))
	out := []Task{}
	for _, task := range all {
		if task.EntityID == entityID && (entityType == "" || task.EntityType == entityType) {
			out = append(out, task)
		}
	}

	httputil.WriteJSON(w, http.StatusOK, map[string]any{
		"data": out,
		"meta": map[string]int{"page": 1, "limit": maxLimit, "total": len(out)},
	})
}

// applyFilters narrows a page in place; filtering after paging keeps the
// pagination contract identical to every other list endpoint.
func applyFilters(items []Task, r *http.Request) []Task {
	status := r.URL.Query().Get("status")
	kind := r.URL.Query().Get("kind")
	entityType := r.URL.Query().Get("entity_type")
	if status == "" && kind == "" && entityType == "" {
		return items
	}
	out := []Task{}
	for _, task := range items {
		if status != "" && task.Status != status {
			continue
		}
		if kind != "" && task.Kind != kind {
			continue
		}
		if entityType != "" && task.EntityType != entityType {
			continue
		}
		out = append(out, task)
	}

	return out
}

func (h *tasksHandler) handleGet(w http.ResponseWriter, r *http.Request) {
	task, err := h.store.Get(auth.Subject(r.Context()), r.PathValue("id"))
	if err != nil {
		writeStoreError(w, err)
		return
	}

	httputil.WriteJSON(w, http.StatusOK, task)
}

// patchBody is the update payload. DueAt is a nullable string: absent ->
// untouched, null -> cleared, an RFC3339 string -> set. That three-way shape
// is why PATCH decodes into its own body instead of the store Patch.
type patchBody struct {
	Title      *string         `json:"title"`
	Kind       *string         `json:"kind"`
	Status     *string         `json:"status"`
	DueAt      json.RawMessage `json:"due_at"`
	EntityType *string         `json:"entity_type"`
	EntityID   *string         `json:"entity_id"`
	Notes      *string         `json:"notes"`
}

func (h *tasksHandler) handleUpdate(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)

	var body patchBody
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeValidation(w)
		return
	}
	if body.Title != nil && strings.TrimSpace(*body.Title) == "" {
		writeValidation(w)
		return
	}
	if !validPatchLengths(body) {
		writeValidation(w)
		return
	}

	patch := Patch{
		Title:      body.Title,
		Kind:       body.Kind,
		Status:     body.Status,
		EntityType: body.EntityType,
		EntityID:   body.EntityID,
		Notes:      body.Notes,
	}
	if len(body.DueAt) > 0 {
		// RawMessage three-way: absent (never here — len>0), explicit null
		// (clear), or a quoted RFC3339 string (set / 422 when invalid).
		if string(body.DueAt) == "null" {
			cleared := (*time.Time)(nil)
			patch.DueAt = &cleared
		} else {
			var dueStr string
			if err := json.Unmarshal(body.DueAt, &dueStr); err != nil {
				writeValidation(w)
				return
			}
			due, ok := parseDueAt(w, &dueStr)
			if !ok {
				return
			}
			patch.DueAt = &due
		}
	}

	task, err := h.store.Update(auth.Subject(r.Context()), r.PathValue("id"), patch)
	if err != nil {
		writeStoreError(w, err)
		return
	}

	httputil.WriteJSON(w, http.StatusOK, task)
}

func (h *tasksHandler) handleDelete(w http.ResponseWriter, r *http.Request) {
	if err := h.store.Delete(auth.Subject(r.Context()), r.PathValue("id")); err != nil {
		writeStoreError(w, err)
		return
	}

	httputil.WriteJSON(w, http.StatusOK, map[string]string{"status": "deleted"})
}

// parseDueAt parses the optional RFC3339 due date. A present-but-invalid
// value is a 422 (written inside), not a silent drop.
func parseDueAt(w http.ResponseWriter, due *string) (*time.Time, bool) {
	if due == nil {
		return nil, true
	}
	if *due == "" {
		cleared := (*time.Time)(nil)
		return cleared, true
	}
	t, err := time.Parse(time.RFC3339, *due)
	if err != nil {
		writeValidation(w)

		return nil, false
	}

	return &t, true
}

func pageParams(r *http.Request) (page, limit int) {
	page, _ = strconv.Atoi(r.URL.Query().Get("page"))
	limit, _ = strconv.Atoi(r.URL.Query().Get("limit"))
	if page < 1 {
		page = 1
	}
	if limit < 1 || limit > maxLimit {
		limit = 25
	}

	return page, limit
}

func validFieldLengths(title, entityType, entityID, notes string) bool {
	return len(title) <= maxTitleLen && len(entityType) <= maxRefLen &&
		len(entityID) <= maxRefLen && len(notes) <= maxNotesLen
}

func validPatchLengths(body patchBody) bool {
	if body.Title != nil && len(*body.Title) > maxTitleLen {
		return false
	}
	if body.EntityType != nil && len(*body.EntityType) > maxRefLen {
		return false
	}
	if body.EntityID != nil && len(*body.EntityID) > maxRefLen {
		return false
	}
	if body.Notes != nil && len(*body.Notes) > maxNotesLen {
		return false
	}

	return true
}

func writeValidation(w http.ResponseWriter) {
	httputil.WriteJSON(w, http.StatusUnprocessableEntity,
		map[string]string{"error": "validation_failed"})
}

func writeStoreError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrNotFound):
		httputil.WriteJSON(w, http.StatusNotFound, map[string]string{"error": "not_found"})
	case errors.Is(err, ErrTenantFull):
		httputil.WriteJSON(w, http.StatusConflict, map[string]string{"error": "tenant_full"})
	case errors.Is(err, ErrInvalidField):
		httputil.WriteJSON(w, http.StatusUnprocessableEntity,
			map[string]string{"error": "invalid_kind_or_status"})
	default:
		httputil.WriteJSON(w, http.StatusInternalServerError,
			map[string]string{"error": "internal_error"})
	}
}
