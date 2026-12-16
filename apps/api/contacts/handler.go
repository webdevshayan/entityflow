// Package contacts implements the tenant-scoped person records of the CRM
// and their HTTP surface: CRUD with page/limit pagination, the per-tenant
// record quota, optional company links (?company_id= on the list route
// powers a company detail page's people list) and provenance links back to
// the lead rows the contacts were promoted from (lead_id). Mounted behind
// auth.RequireAuth — every route reads the verified JWT sub as the tenant
// id and filters storage by it, exactly like the leads package.
package contacts

import (
	"net/http"
	"strings"

	"github.com/webdevshayan/entityflow/apps/api/auth"
	"github.com/webdevshayan/entityflow/apps/api/internal/crmhttp"
	"github.com/webdevshayan/entityflow/apps/api/internal/httputil"
)

// contactsHandler carries the contacts endpoints' shared dependency.
type contactsHandler struct {
	store   Store
	auditor crmhttp.Auditor
}

// NewContactsHandler mounts the tenant-scoped contacts CRUD routes. The
// list route honors ?company_id= so a company detail page can render its
// people.
func NewContactsHandler(store Store, auditor crmhttp.Auditor) http.Handler {
	h := &contactsHandler{store: store, auditor: auditor}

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
	Phone     string `json:"phone"`
	Title     string `json:"title"`
	CompanyID string `json:"company_id"`
	LeadID    string `json:"lead_id"`
}

func (b contactBody) valid() bool {
	return crmhttp.NonEmpty(b.Name) &&
		len(b.Name) <= crmhttp.MaxNameLen &&
		len(b.Email) <= crmhttp.MaxEmailLen &&
		len(b.Phone) <= crmhttp.MaxPhoneLen &&
		len(b.Title) <= crmhttp.MaxTitleLen &&
		len(b.CompanyID) <= crmhttp.MaxRefIDLen &&
		len(b.LeadID) <= crmhttp.MaxRefIDLen
}

func (h *contactsHandler) handleCreate(w http.ResponseWriter, r *http.Request) {
	var body contactBody
	if !crmhttp.DecodeBody(w, r, &body) || !body.valid() {
		crmhttp.WriteValidation(w)

		return
	}

	created, err := h.store.Create(Contact{
		TenantID:  auth.Subject(r.Context()),
		Name:      strings.TrimSpace(body.Name),
		Email:     body.Email,
		Phone:     body.Phone,
		Title:     body.Title,
		CompanyID: body.CompanyID,
		LeadID:    body.LeadID,
	})
	if err != nil {
		crmhttp.WriteCreateError(w, err)

		return
	}

	crmhttp.RecordMutation(h.auditor, r, "crm.contact.created", "contact", created.ID, nil, created)

	httputil.WriteJSON(w, http.StatusCreated, created)
}

func (h *contactsHandler) handleList(w http.ResponseWriter, r *http.Request) {
	page, limit := crmhttp.PageParams(r)
	companyID := r.URL.Query().Get("company_id")
	if !crmhttp.ValidRefID(companyID) {
		crmhttp.WriteValidation(w)

		return
	}

	items, total, err := h.store.List(auth.Subject(r.Context()), page, limit, companyID)
	if err != nil {
		crmhttp.WriteStoreError(w)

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
		crmhttp.WriteStoreErrorOrNotFound(w, err)

		return
	}

	httputil.WriteJSON(w, http.StatusOK, contact)
}

func (h *contactsHandler) handleUpdate(w http.ResponseWriter, r *http.Request) {
	var patch ContactPatch
	if !crmhttp.DecodeBody(w, r, &patch) {
		return
	}
	if patch.Name != nil {
		if !crmhttp.NonEmpty(*patch.Name) || len(*patch.Name) > crmhttp.MaxNameLen {
			crmhttp.WriteValidation(w)

			return
		}
		*patch.Name = strings.TrimSpace(*patch.Name)
	}
	if patch.Email != nil && len(*patch.Email) > crmhttp.MaxEmailLen ||
		patch.Phone != nil && len(*patch.Phone) > crmhttp.MaxPhoneLen ||
		patch.Title != nil && len(*patch.Title) > crmhttp.MaxTitleLen ||
		patch.CompanyID != nil && len(*patch.CompanyID) > crmhttp.MaxRefIDLen {
		crmhttp.WriteValidation(w)

		return
	}

	before, beforeErr := h.store.Get(auth.Subject(r.Context()), r.PathValue("id"))

	updated, err := h.store.Update(auth.Subject(r.Context()), r.PathValue("id"), patch)
	if err != nil {
		crmhttp.WriteStoreErrorOrNotFound(w, err)

		return
	}

	if beforeErr == nil {
		crmhttp.RecordMutation(h.auditor, r, "crm.contact.updated", "contact", updated.ID, before, updated)
	} else {
		crmhttp.RecordBeforeMissing(h.auditor, r, "crm.contact.updated", "contact", updated.ID, updated)
	}

	httputil.WriteJSON(w, http.StatusOK, updated)
}

func (h *contactsHandler) handleDelete(w http.ResponseWriter, r *http.Request) {
	before, beforeErr := h.store.Get(auth.Subject(r.Context()), r.PathValue("id"))

	if err := h.store.Delete(auth.Subject(r.Context()), r.PathValue("id")); err != nil {
		crmhttp.WriteStoreErrorOrNotFound(w, err)

		return
	}

	if beforeErr == nil {
		crmhttp.RecordMutation(h.auditor, r, "crm.contact.deleted", "contact", before.ID, before, nil)
	} else {
		crmhttp.RecordBeforeMissing(h.auditor, r, "crm.contact.deleted", "contact", r.PathValue("id"), nil)
	}

	w.WriteHeader(http.StatusNoContent)
}
