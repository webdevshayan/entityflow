// Package tasks implements the tenant-scoped activities layer of the CRM
// and its HTTP surface: calls, emails and notes with due dates and
// assignees, linkable to any CRM entity (lead | company | contact | deal)
// through entity_type + entity_id — the pair that powers the per-entity
// activity feed — plus the keyset (cursor) listing that stays stable under
// concurrent inserts (issue #64). Mounted behind auth.RequireAuth — every
// route reads the verified JWT sub as the tenant id and filters storage by
// it, exactly like the leads package.
package tasks

import (
	"errors"
	"net/http"
	"strings"

	keyset "github.com/webdevshayan/entityflow/apps/api/internal/cursor"

	"github.com/webdevshayan/entityflow/apps/api/auth"
	"github.com/webdevshayan/entityflow/apps/api/internal/crmhttp"
	"github.com/webdevshayan/entityflow/apps/api/internal/httputil"
)

// tasksHandler carries the tasks endpoints' shared dependency.
type tasksHandler struct {
	store   Store
	auditor crmhttp.Auditor
}

// NewTasksHandler mounts the tenant-scoped tasks CRUD routes. The list
// route honors ?type=&status=&entity_type=&entity_id= — the entity pair is
// the per-entity activity feed.
func NewTasksHandler(store Store, auditor crmhttp.Auditor) http.Handler {
	h := &tasksHandler{store: store, auditor: auditor}

	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/tasks", h.handleCreate)
	mux.HandleFunc("GET /api/tasks", h.handleList)
	mux.HandleFunc("GET /api/tasks/{id}", h.handleGet)
	mux.HandleFunc("PATCH /api/tasks/{id}", h.handleUpdate)
	mux.HandleFunc("DELETE /api/tasks/{id}", h.handleDelete)

	return mux
}

type taskBody struct {
	Type       string `json:"type"`
	Subject    string `json:"subject"`
	Notes      string `json:"notes"`
	DueDate    string `json:"due_date"`
	AssignedTo string `json:"assigned_to"`
	EntityType string `json:"entity_type"`
	EntityID   string `json:"entity_id"`
}

func (b taskBody) valid() bool {
	if !ValidTaskType(b.Type) {
		return false
	}
	if !crmhttp.NonEmpty(b.Subject) || len(b.Subject) > crmhttp.MaxSubjectLen {
		return false
	}
	if len(b.Notes) > crmhttp.MaxNotesLen || len(b.AssignedTo) > crmhttp.MaxAssignedLen {
		return false
	}
	if !crmhttp.ValidDate(b.DueDate) {
		return false
	}
	if b.EntityType != "" && !ValidEntityType(b.EntityType) {
		return false
	}
	if len(b.EntityID) > crmhttp.MaxRefIDLen {
		return false
	}

	return true
}

func (h *tasksHandler) handleCreate(w http.ResponseWriter, r *http.Request) {
	var body taskBody
	if !crmhttp.DecodeBody(w, r, &body) || !body.valid() {
		crmhttp.WriteValidation(w)

		return
	}

	created, err := h.store.CreateTask(Task{
		TenantID:   auth.Subject(r.Context()),
		Type:       TaskType(body.Type),
		Subject:    strings.TrimSpace(body.Subject),
		Notes:      body.Notes,
		DueDate:    body.DueDate,
		AssignedTo: body.AssignedTo,
		Status:     TaskOpen,
		EntityType: EntityType(body.EntityType),
		EntityID:   body.EntityID,
	})
	if err != nil {
		crmhttp.WriteCreateError(w, err)

		return
	}

	crmhttp.RecordMutation(h.auditor, r, "crm.task.created", "task", created.ID, nil, created)

	httputil.WriteJSON(w, http.StatusCreated, created)
}

func (h *tasksHandler) handleList(w http.ResponseWriter, r *http.Request) {
	page, limit := crmhttp.PageParams(r)

	filter := TaskFilter{
		Type:       r.URL.Query().Get("type"),
		Status:     r.URL.Query().Get("status"),
		EntityType: r.URL.Query().Get("entity_type"),
		EntityID:   r.URL.Query().Get("entity_id"),
	}
	if filter.Type != "" && !ValidTaskType(filter.Type) ||
		filter.Status != "" && filter.Status != TaskOpen && filter.Status != TaskDone ||
		filter.EntityType != "" && !ValidEntityType(filter.EntityType) ||
		len(filter.EntityID) > crmhttp.MaxRefIDLen {
		crmhttp.WriteValidation(w)

		return
	}

	// Cursor (keyset) mode, issue #64: the activity feed walks this listing,
	// so ?cursor= opts into the insert-safe keyset walk (the empty cursor
	// value starts it).
	if _, cursorMode := r.URL.Query()["cursor"]; cursorMode {
		cursor := r.URL.Query().Get("cursor")
		if cursor != "" {
			if _, _, err := keyset.Decode(cursor); err != nil {
				crmhttp.WriteValidation(w)

				return
			}
		}

		items, next, total, err := h.store.ListTasksCursor(auth.Subject(r.Context()), filter, cursor, limit)
		if err != nil {
			if errors.Is(err, ErrInvalidCursor) {
				crmhttp.WriteValidation(w)

				return
			}
			crmhttp.WriteStoreError(w)

			return
		}

		httputil.WriteJSON(w, http.StatusOK, map[string]any{
			"data": items,
			"meta": map[string]any{"limit": limit, "total": total, "next_cursor": next},
		})

		return
	}

	items, total, err := h.store.ListTasks(auth.Subject(r.Context()), filter)
	if err != nil {
		crmhttp.WriteStoreError(w)

		return
	}

	start := (page - 1) * limit
	if start > total {
		start = total
	}
	end := start + limit
	if end > total {
		end = total
	}

	httputil.WriteJSON(w, http.StatusOK, map[string]any{
		"data": items[start:end],
		"meta": map[string]int{"page": page, "limit": limit, "total": total},
	})
}

func (h *tasksHandler) handleGet(w http.ResponseWriter, r *http.Request) {
	task, err := h.store.GetTask(auth.Subject(r.Context()), r.PathValue("id"))
	if err != nil {
		crmhttp.WriteStoreErrorOrNotFound(w, err)

		return
	}

	httputil.WriteJSON(w, http.StatusOK, task)
}

func (h *tasksHandler) handleUpdate(w http.ResponseWriter, r *http.Request) {
	var patch TaskPatch
	if !crmhttp.DecodeBody(w, r, &patch) {
		return
	}
	if patch.Subject != nil {
		if !crmhttp.NonEmpty(*patch.Subject) || len(*patch.Subject) > crmhttp.MaxSubjectLen {
			crmhttp.WriteValidation(w)

			return
		}
		*patch.Subject = strings.TrimSpace(*patch.Subject)
	}
	if patch.Type != nil && !ValidTaskType(*patch.Type) {
		crmhttp.WriteValidation(w)

		return
	}
	if patch.DueDate != nil && !crmhttp.ValidDate(*patch.DueDate) {
		crmhttp.WriteValidation(w)

		return
	}
	if patch.Status != nil && *patch.Status != TaskOpen && *patch.Status != TaskDone {
		crmhttp.WriteValidation(w)

		return
	}
	if patch.Notes != nil && len(*patch.Notes) > crmhttp.MaxNotesLen ||
		patch.AssignedTo != nil && len(*patch.AssignedTo) > crmhttp.MaxAssignedLen {
		crmhttp.WriteValidation(w)

		return
	}

	before, beforeErr := h.store.GetTask(auth.Subject(r.Context()), r.PathValue("id"))

	updated, err := h.store.UpdateTask(auth.Subject(r.Context()), r.PathValue("id"), patch)
	if err != nil {
		writeTaskStoreError(w, err)

		return
	}

	if beforeErr == nil {
		crmhttp.RecordMutation(h.auditor, r, "crm.task.updated", "task", updated.ID, before, updated)
	} else {
		crmhttp.RecordBeforeMissing(h.auditor, r, "crm.task.updated", "task", updated.ID, updated)
	}

	httputil.WriteJSON(w, http.StatusOK, updated)
}

func (h *tasksHandler) handleDelete(w http.ResponseWriter, r *http.Request) {
	before, beforeErr := h.store.GetTask(auth.Subject(r.Context()), r.PathValue("id"))

	if err := h.store.DeleteTask(auth.Subject(r.Context()), r.PathValue("id")); err != nil {
		crmhttp.WriteStoreErrorOrNotFound(w, err)

		return
	}

	if beforeErr == nil {
		crmhttp.RecordMutation(h.auditor, r, "crm.task.deleted", "task", before.ID, before, nil)
	} else {
		crmhttp.RecordBeforeMissing(h.auditor, r, "crm.task.deleted", "task", r.PathValue("id"), nil)
	}

	w.WriteHeader(http.StatusNoContent)
}

// writeTaskStoreError maps the task-specific store errors onto statuses.
func writeTaskStoreError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrInvalidTaskType), errors.Is(err, ErrInvalidStatus), errors.Is(err, ErrInvalidDate):
		crmhttp.WriteValidation(w)
	default:
		crmhttp.WriteStoreErrorOrNotFound(w, err)
	}
}
