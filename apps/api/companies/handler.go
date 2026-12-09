// Package companies implements the tenant-scoped company records of the CRM
// and their HTTP surface: CRUD and pagination, with provenance links back to
// the lead rows they were converted from. Mounted behind auth — every query
// is filtered by the verified JWT sub as the tenant id.
package companies

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/webdevshayan/entityflow/apps/api/auth"
	"github.com/webdevshayan/entityflow/apps/api/internal/httputil"
)

// maxLimit caps page size so one request can never pull unbounded pages.
const maxLimit = 100

// Resource bounds mirroring the leads handler: the body cap matches the auth
// endpoints' 1MB limit; the field caps bound every stored string.
const (
	maxBodyBytes   = 1 << 20
	maxNameLen     = 200
	maxDomainLen   = 200
	maxIndustryLen = 120
	maxSizeLen     = 60
	maxNotesLen    = 10000
)

// companiesHandler carries the dependencies shared by the company endpoints.
type companiesHandler struct {
	store Store
}

// NewCompaniesHandler mounts the tenant-scoped company CRUD routes. It must
// sit behind auth.RequireAuth: the handlers read the verified JWT sub as the
// tenant id.
func NewCompaniesHandler(store Store) http.Handler {
	h := &companiesHandler{store: store}

	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/companies", h.handleCreate)
	mux.HandleFunc("GET /api/companies", h.handleList)
	mux.HandleFunc("GET /api/companies/{id}", h.handleGet)
	mux.HandleFunc("PATCH /api/companies/{id}", h.handleUpdate)
	mux.HandleFunc("DELETE /api/companies/{id}", h.handleDelete)

	return mux
}

// companyBody is the create payload. Name is required; the rest is optional.
type companyBody struct {
	Name     string `json:"name"`
	Domain   string `json:"domain"`
	Industry string `json:"industry"`
	Size     string `json:"size"`
	Notes    string `json:"notes"`
}

// handleCreate validates and stores a company owned by the JWT subject.
func (h *companiesHandler) handleCreate(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)

	var body companyBody
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeValidation(w)
		return
	}
	if strings.TrimSpace(body.Name) == "" || !validFieldLengths(body.Name, body.Domain, body.Industry, body.Size, body.Notes) {
		writeValidation(w)
		return
	}

	company := Company{
		TenantID: auth.Subject(r.Context()),
		Name:     strings.TrimSpace(body.Name),
		Domain:   body.Domain,
		Industry: body.Industry,
		Size:     body.Size,
		Notes:    body.Notes,
	}
	created, err := h.store.Create(company)
	if err != nil {
		writeStoreError(w, err)
		return
	}

	httputil.WriteJSON(w, http.StatusCreated, created)
}

// handleList returns one page of the tenant's companies, newest first.
func (h *companiesHandler) handleList(w http.ResponseWriter, r *http.Request) {
	page, limit := pageParams(r)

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

// handleGet returns one of the tenant's companies by id; unknown and foreign
// ids both 404 so ids stay non-enumerable.
func (h *companiesHandler) handleGet(w http.ResponseWriter, r *http.Request) {
	company, err := h.store.Get(auth.Subject(r.Context()), r.PathValue("id"))
	if err != nil {
		writeStoreError(w, err)
		return
	}

	httputil.WriteJSON(w, http.StatusOK, company)
}

// handleUpdate applies the patch: absent fields stay untouched, present
// fields are applied verbatim — including empty strings, so optional fields
// can be cleared — and a present-but-blank name is a 422, mirroring create's
// "name is required" rule.
func (h *companiesHandler) handleUpdate(w http.ResponseWriter, r *http.Request) {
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

	company, err := h.store.Update(auth.Subject(r.Context()), r.PathValue("id"), patch)
	if err != nil {
		writeStoreError(w, err)
		return
	}

	httputil.WriteJSON(w, http.StatusOK, company)
}

// handleDelete removes the tenant's company by id; unknown and foreign ids
// both 404.
func (h *companiesHandler) handleDelete(w http.ResponseWriter, r *http.Request) {
	if err := h.store.Delete(auth.Subject(r.Context()), r.PathValue("id")); err != nil {
		writeStoreError(w, err)
		return
	}

	httputil.WriteJSON(w, http.StatusOK, map[string]string{"status": "deleted"})
}

// pageParams clamps ?page and ?limit the same way the leads handler does, so
// every list endpoint in the API shares one pagination contract.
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

// validFieldLengths bounds every stored string at create time.
func validFieldLengths(name, domain, industry, size, notes string) bool {
	return len(name) <= maxNameLen && len(domain) <= maxDomainLen &&
		len(industry) <= maxIndustryLen && len(size) <= maxSizeLen &&
		len(notes) <= maxNotesLen
}

// validPatchLengths bounds only the fields the patch carries.
func validPatchLengths(patch Patch) bool {
	for _, s := range []*string{patch.Name, patch.Domain, patch.Industry, patch.Size} {
		if s == nil {
			continue
		}
		switch {
		case s == patch.Name && len(*s) > maxNameLen:
			return false
		case s == patch.Domain && len(*s) > maxDomainLen:
			return false
		case s == patch.Industry && len(*s) > maxIndustryLen:
			return false
		case s == patch.Size && len(*s) > maxSizeLen:
			return false
		}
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

// writeStoreError maps the two store errors the handler can see; everything
// else is a 500 without internals leaked.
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
