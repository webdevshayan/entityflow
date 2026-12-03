package leads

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

// Resource bounds so one tenant (or one request) can never balloon the
// process's memory (security flaw #24). The body cap matches the auth
// endpoints' 1MB limit; the field caps bound every stored string.
const (
        maxBodyBytes  = 1 << 20
        maxNameLen    = 200
        maxCompanyLen = 200
        maxEmailLen   = 320
        maxNotesLen   = 10000
)

// leadsHandler carries the dependencies shared by the leads endpoints.
type leadsHandler struct {
        store Store
}

// NewLeadsHandler mounts the tenant-scoped leads CRUD routes. It must sit
// behind auth.RequireAuth: the handlers read the verified JWT sub as the
// tenant id.
func NewLeadsHandler(store Store) http.Handler {
        h := &leadsHandler{store: store}

        mux := http.NewServeMux()
        mux.HandleFunc("POST /api/leads", h.handleCreate)
        mux.HandleFunc("GET /api/leads", h.handleList)
        mux.HandleFunc("GET /api/leads/{id}", h.handleGet)
        mux.HandleFunc("PATCH /api/leads/{id}", h.handleUpdate)
        mux.HandleFunc("DELETE /api/leads/{id}", h.handleDelete)

        return mux
}

// leadBody is the create payload. Name is required; the rest is optional.
type leadBody struct {
        Name    string `json:"name"`
        Company string `json:"company"`
        Email   string `json:"email"`
        Notes   string `json:"notes"`
}

// leadPatch is the update payload; pointers separate "absent" from empty.
type leadPatch struct {
        Name    *string `json:"name"`
        Company *string `json:"company"`
        Email   *string `json:"email"`
        Notes   *string `json:"notes"`
}

// handleCreate validates and stores a lead owned by the JWT subject.
func (h *leadsHandler) handleCreate(w http.ResponseWriter, r *http.Request) {
        r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)

        var body leadBody
        if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
                writeValidation(w)
                return
        }
        if strings.TrimSpace(body.Name) == "" || !validFieldLengths(body.Name, body.Company, body.Email, body.Notes) {
                writeValidation(w)
                return
        }

        lead := Lead{
                TenantID: auth.Subject(r.Context()),
                Name:     strings.TrimSpace(body.Name),
                Company:  body.Company,
                Email:    body.Email,
                Notes:    body.Notes,
        }
        created, err := h.store.Create(lead)
        if err != nil {
                writeCreateError(w, err)
                return
        }

        httputil.WriteJSON(w, http.StatusCreated, created)
}

// handleList returns one page of the tenant's leads, newest first.
func (h *leadsHandler) handleList(w http.ResponseWriter, r *http.Request) {
        page, limit := pageParams(r)

        items, total, err := h.store.List(auth.Subject(r.Context()), page, limit)
        if err != nil {
                writeStoreError(w)
                return
        }

        httputil.WriteJSON(w, http.StatusOK, map[string]any{
                "data": items,
                "meta": map[string]int{"page": page, "limit": limit, "total": total},
        })
}

// handleGet returns one of the tenant's leads by id; unknown and foreign ids
// both 404.
func (h *leadsHandler) handleGet(w http.ResponseWriter, r *http.Request) {
        lead, ok := h.leadOrError(w, r)
        if !ok {
                return
        }

        httputil.WriteJSON(w, http.StatusOK, lead)
}

// handleUpdate merges the provided fields; unknown and foreign ids both 404.
func (h *leadsHandler) handleUpdate(w http.ResponseWriter, r *http.Request) {
        r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)

        var patch leadPatch
        if err := json.NewDecoder(r.Body).Decode(&patch); err != nil {
                writeValidation(w)
                return
        }
        if !validPatchLengths(patch) {
                writeValidation(w)
                return
        }

        changes := Lead{}
        if patch.Name != nil && strings.TrimSpace(*patch.Name) != "" {
                changes.Name = strings.TrimSpace(*patch.Name)
        }
        if patch.Company != nil {
                changes.Company = *patch.Company
        }
        if patch.Email != nil {
                changes.Email = *patch.Email
        }
        if patch.Notes != nil {
                changes.Notes = *patch.Notes
        }

        updated, err := h.store.Update(auth.Subject(r.Context()), r.PathValue("id"), changes)
        if err != nil {
                writeStoreErrorOrNotFound(w, err)
                return
        }

        httputil.WriteJSON(w, http.StatusOK, updated)
}

// handleDelete removes one of the tenant's leads and answers 204 with an
// empty body; unknown and foreign ids both 404.
func (h *leadsHandler) handleDelete(w http.ResponseWriter, r *http.Request) {
        err := h.store.Delete(auth.Subject(r.Context()), r.PathValue("id"))
        if err != nil {
                writeStoreErrorOrNotFound(w, err)
                return
        }

        w.WriteHeader(http.StatusNoContent)
}

// leadOrError resolves {id} for the current tenant, writing the 404/500 the
// caller should stop at. The bool tells the caller whether to continue.
func (h *leadsHandler) leadOrError(w http.ResponseWriter, r *http.Request) (Lead, bool) {
        lead, err := h.store.Get(auth.Subject(r.Context()), r.PathValue("id"))
        if err != nil {
                writeStoreErrorOrNotFound(w, err)

                return Lead{}, false
        }

        return lead, true
}

// pageParams reads ?page=&limit= with the contract defaults (1 and 25),
// clamped to sane bounds; junk values fall back to the defaults.
func pageParams(r *http.Request) (int, int) {
        const defaultPage, defaultLimit = 1, 25

        page := intParam(r, "page", defaultPage)
        limit := intParam(r, "limit", defaultLimit)
        if page < 1 {
                page = 1
        }
        if limit < 1 {
                limit = defaultLimit
        }
        if limit > maxLimit {
                limit = maxLimit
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

func writeNotFound(w http.ResponseWriter) {
        httputil.WriteJSON(w, http.StatusNotFound, map[string]string{"error": "not_found"})
}

func writeValidation(w http.ResponseWriter) {
        httputil.WriteJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": "validation_failed"})
}

func writeStoreError(w http.ResponseWriter) {
        httputil.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "store_error"})
}

// writeStoreErrorOrNotFound maps ErrNotFound to the id-hiding 404 and anything
// else to a 500, so callers never leak which ids exist.
func writeStoreErrorOrNotFound(w http.ResponseWriter, err error) {
        if !errors.Is(err, ErrNotFound) {
                writeStoreError(w)
                return
        }

        writeNotFound(w)
}

// writeCreateError maps the create-path store errors: a full tenant quota is
// a 409 the client can act on; anything else stays a generic 500.
func writeCreateError(w http.ResponseWriter, err error) {
        if errors.Is(err, ErrTenantFull) {
                httputil.WriteJSON(w, http.StatusConflict, map[string]string{"error": "tenant_limit_reached"})
                return
        }

        writeStoreError(w)
}

// validFieldLengths bounds every stored string so one lead — and one tenant's
// whole collection — has a deterministic memory footprint (#24).
func validFieldLengths(name, company, email, notes string) bool {
        return len(name) <= maxNameLen &&
                len(company) <= maxCompanyLen &&
                len(email) <= maxEmailLen &&
                len(notes) <= maxNotesLen
}

// validPatchLengths applies the same bounds to present patch fields.
func validPatchLengths(patch leadPatch) bool {
        if patch.Name != nil && len(*patch.Name) > maxNameLen {
                return false
        }
        if patch.Company != nil && len(*patch.Company) > maxCompanyLen {
                return false
        }
        if patch.Email != nil && len(*patch.Email) > maxEmailLen {
                return false
        }
        if patch.Notes != nil && len(*patch.Notes) > maxNotesLen {
                return false
        }

        return true
}
