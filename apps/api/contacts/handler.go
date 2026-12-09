// Package contacts implements the tenant-scoped contact records of the CRM
// and their HTTP surface: CRUD and pagination with the same body/field caps
// as the leads handler. Mounted behind auth — every query is filtered by the
// verified JWT sub as the tenant id.
package contacts

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/webdevshayan/entityflow/apps/api/auth"
	"github.com/webdevshayan/entityflow/apps/api/internal/httputil"
)

// maxLimit caps page size; body/field caps mirror the leads handler.
const (
	maxLimit      = 100
	maxBodyBytes  = 1 << 20
	maxNameLen    = 200
	maxEmailLen   = 320
	maxTitleLen   = 200
	maxCompanyLen = 64 // an id, not a free-text field
	maxNotesLen   = 10000
)

type contactsHandler struct {
	store Store
}

// NewContactsHandler mounts the tenant-scoped contact CRUD routes. Must sit
// behind auth.RequireAuth: handlers read the verified JWT sub as tenant id.
func NewContactsHandler(store Store) http.Handler {
	h := &contactsHandler{store: store}

	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/contacts", h.handleCreate)
	mux.HandleFunc("GET /api/contacts", h.handleList)
	mux.HandleFunc("GET /api/contacts/{id}", h.handleGet)
	mux.HandleFunc("PATCH /api/contacts/{id}", h.handleUpdate)
	mux.HandleFunc("DELETE /api/contacts/{id}", h.handleDelete)

	return mux
}

type contactBody struct {
	Name      string `json:"name"`
	Email     string `json:"email"`
	Title     string `json:"title"`
	CompanyID string `json:"company_id"`
	Notes     string `json:"notes"`
}

func (h *contactsHandler) handleCreate(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)

	var body contactBody
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeValidation(w)
		return
	}
	if strings.TrimSpace(body.Name) == "" || !validFieldLengths(body.Name, body.Email, body.Title, body.CompanyID, body.Notes) {
		writeValidation(w)
		return
	}

	contact := Contact{
		TenantID:  auth.Subject(r.Context()),
		Name:      strings.TrimSpace(body.Name),
		Email:     body.Email,
		Title:     body.Title,
		CompanyID: body.CompanyID,
		Notes:     body.Notes,
	}
	created, err := h.store.Create(contact)
	if err != nil {
		writeStoreError(w, err)
		return
	}

	httputil.WriteJSON(w, http.StatusCreated, created)
}

func (h *contactsHandler) handleList(w http.ResponseWriter, r *http.Request) {
	page, limit := pageParams(r)

	// Optional company filter: /api/contacts?company_id=<id> returns the
	// contacts attached to that company (the company detail page uses it).
	if companyID := r.URL.Query().Get("company_id"); companyID != "" {
		items := h.store.ListByCompany(auth.Subject(r.Context()), companyID)
		if items == nil {
			// An unknown company id must behave like any other foreign
			// reference: an empty list, never another tenant's rows.
			items = []Contact{}
		}

		httputil.WriteJSON(w, http.StatusOK, map[string]any{
			"data": items,
			"meta": map[string]int{"page": 1, "limit": maxLimit, "total": len(items)},
		})

		return
	}

	items, total, err := h.store.List(auth.Subject(r.Context()), page, limit)
	if err != nil {
		writeStoreError(w, err)
		return
	}

	httputil.WriteJSON(w, http.StatusOK, map[string]any{
		"data": items,
		"meta": map[string]int{"page": page, "limit": limit, "total": total},
	})
}

func (h *contactsHandler) handleGet(w http.ResponseWriter, r *http.Request) {
	contact, err := h.store.Get(auth.Subject(r.Context()), r.PathValue("id"))
	if err != nil {
		writeStoreError(w, err)
		return
	}

	httputil.WriteJSON(w, http.StatusOK, contact)
}

func (h *contactsHandler) handleUpdate(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)

	var patch Patch
	if err := json.NewDecoder(r.Body).Decode(&patch); err != nil {
		writeValidation(w)
		return
	}
	if patch.Name != nil && strings.TrimSpace(*patch.Name) == "" {
		writeValidation(w)
		return
	}
	if !validPatchLengths(patch) {
		writeValidation(w)
		return
	}

	contact, err := h.store.Update(auth.Subject(r.Context()), r.PathValue("id"), patch)
	if err != nil {
		writeStoreError(w, err)
		return
	}

	httputil.WriteJSON(w, http.StatusOK, contact)
}

func (h *contactsHandler) handleDelete(w http.ResponseWriter, r *http.Request) {
	if err := h.store.Delete(auth.Subject(r.Context()), r.PathValue("id")); err != nil {
		writeStoreError(w, err)
		return
	}

	httputil.WriteJSON(w, http.StatusOK, map[string]string{"status": "deleted"})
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

func validFieldLengths(name, email, title, companyID, notes string) bool {
	return len(name) <= maxNameLen && len(email) <= maxEmailLen &&
		len(title) <= maxTitleLen && len(companyID) <= maxCompanyLen &&
		len(notes) <= maxNotesLen
}

func validPatchLengths(patch Patch) bool {
	if patch.Name != nil && len(*patch.Name) > maxNameLen {
		return false
	}
	if patch.Email != nil && len(*patch.Email) > maxEmailLen {
		return false
	}
	if patch.Title != nil && len(*patch.Title) > maxTitleLen {
		return false
	}
	if patch.CompanyID != nil && len(*patch.CompanyID) > maxCompanyLen {
		return false
	}
	if patch.Notes != nil && len(*patch.Notes) > maxNotesLen {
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
	default:
		httputil.WriteJSON(w, http.StatusInternalServerError,
			map[string]string{"error": "internal_error"})
	}
}
