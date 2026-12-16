// Package companies implements the tenant-scoped company records of the
// CRM and their HTTP surface: CRUD with page/limit pagination, the
// per-tenant record quota, and provenance links back to the lead rows the
// companies were promoted from (lead_id). Mounted behind auth.RequireAuth —
// every route reads the verified JWT sub as the tenant id and filters
// storage by it, exactly like the leads package.
package companies

import (
	"net/http"
	"strings"

	"github.com/webdevshayan/entityflow/apps/api/auth"
	"github.com/webdevshayan/entityflow/apps/api/internal/crmhttp"
	"github.com/webdevshayan/entityflow/apps/api/internal/httputil"
)

// companiesHandler carries the companies endpoints' shared dependency.
type companiesHandler struct {
	store   Store
	auditor crmhttp.Auditor
}

// NewCompaniesHandler mounts the tenant-scoped companies CRUD routes. It
// must sit behind auth.RequireAuth: the handlers read the verified JWT sub
// as the tenant id.
func NewCompaniesHandler(store Store, auditor crmhttp.Auditor) http.Handler {
	h := &companiesHandler{store: store, auditor: auditor}

	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/companies", h.handleCreate)
	mux.HandleFunc("GET /api/companies", h.handleList)
	mux.HandleFunc("GET /api/companies/{id}", h.handleGet)
	mux.HandleFunc("PATCH /api/companies/{id}", h.handleUpdate)
	mux.HandleFunc("DELETE /api/companies/{id}", h.handleDelete)

	return mux
}

type companyBody struct {
	Name     string `json:"name"`
	Domain   string `json:"domain"`
	Industry string `json:"industry"`
	Notes    string `json:"notes"`
	LeadID   string `json:"lead_id"`
}

func (b companyBody) valid() bool {
	return crmhttp.NonEmpty(b.Name) &&
		len(b.Name) <= crmhttp.MaxNameLen &&
		len(b.Domain) <= crmhttp.MaxDomainLen &&
		len(b.Industry) <= crmhttp.MaxIndustryLen &&
		len(b.Notes) <= crmhttp.MaxNotesLen &&
		len(b.LeadID) <= crmhttp.MaxRefIDLen
}

func (h *companiesHandler) handleCreate(w http.ResponseWriter, r *http.Request) {
	var body companyBody
	if !crmhttp.DecodeBody(w, r, &body) || !body.valid() {
		crmhttp.WriteValidation(w)

		return
	}

	created, err := h.store.Create(Company{
		TenantID: auth.Subject(r.Context()),
		Name:     strings.TrimSpace(body.Name),
		Domain:   body.Domain,
		Industry: body.Industry,
		Notes:    body.Notes,
		LeadID:   body.LeadID,
	})
	if err != nil {
		crmhttp.WriteCreateError(w, err)

		return
	}

	crmhttp.RecordMutation(h.auditor, r, "crm.company.created", "company", created.ID, nil, created)

	httputil.WriteJSON(w, http.StatusCreated, created)
}

func (h *companiesHandler) handleList(w http.ResponseWriter, r *http.Request) {
	page, limit := crmhttp.PageParams(r)

	items, total, err := h.store.List(auth.Subject(r.Context()), page, limit)
	if err != nil {
		crmhttp.WriteStoreError(w)

		return
	}

	httputil.WriteJSON(w, http.StatusOK, map[string]any{
		"data": items,
		"meta": map[string]int{"page": page, "limit": limit, "total": total},
	})
}

func (h *companiesHandler) handleGet(w http.ResponseWriter, r *http.Request) {
	company, err := h.store.Get(auth.Subject(r.Context()), r.PathValue("id"))
	if err != nil {
		crmhttp.WriteStoreErrorOrNotFound(w, err)

		return
	}

	httputil.WriteJSON(w, http.StatusOK, company)
}

func (h *companiesHandler) handleUpdate(w http.ResponseWriter, r *http.Request) {
	var patch CompanyPatch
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
	if patch.Domain != nil && len(*patch.Domain) > crmhttp.MaxDomainLen ||
		patch.Industry != nil && len(*patch.Industry) > crmhttp.MaxIndustryLen ||
		patch.Notes != nil && len(*patch.Notes) > crmhttp.MaxNotesLen {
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
		crmhttp.RecordMutation(h.auditor, r, "crm.company.updated", "company", updated.ID, before, updated)
	} else {
		crmhttp.RecordBeforeMissing(h.auditor, r, "crm.company.updated", "company", updated.ID, updated)
	}

	httputil.WriteJSON(w, http.StatusOK, updated)
}

func (h *companiesHandler) handleDelete(w http.ResponseWriter, r *http.Request) {
	before, beforeErr := h.store.Get(auth.Subject(r.Context()), r.PathValue("id"))

	if err := h.store.Delete(auth.Subject(r.Context()), r.PathValue("id")); err != nil {
		crmhttp.WriteStoreErrorOrNotFound(w, err)

		return
	}

	if beforeErr == nil {
		crmhttp.RecordMutation(h.auditor, r, "crm.company.deleted", "company", before.ID, before, nil)
	} else {
		crmhttp.RecordBeforeMissing(h.auditor, r, "crm.company.deleted", "company", r.PathValue("id"), nil)
	}

	w.WriteHeader(http.StatusNoContent)
}
