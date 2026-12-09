// handler.go is the transport layer for the CRM endpoints: companies,
// contacts, deals (with the stage-move API), tasks/activities (with the
// per-entity activity feed filters) and global search. One handler struct
// per resource, each mounted behind auth.RequireAuth — the handlers read
// the verified JWT sub as the tenant, exactly like the leads handlers.

package crm

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/webdevshayan/entityflow/apps/api/audit"

	"github.com/webdevshayan/entityflow/apps/api/auth"
	"github.com/webdevshayan/entityflow/apps/api/internal/httputil"
	"github.com/webdevshayan/entityflow/apps/api/leads"
)

// maxBodyBytes caps every CRM request body read (matches auth/leads).
const maxBodyBytes = 1 << 20

// maxLimit caps page size so one request can never pull unbounded pages.
const maxLimit = 100

// Field caps bound every stored string so one record — and one tenant's
// whole collection — has a deterministic memory footprint (#24).
const (
	maxNameLen        = 200
	maxDomainLen      = 200
	maxIndustryLen    = 100
	maxNotesLen       = 10000
	maxEmailLen       = 320
	maxPhoneLen       = 40
	maxTitleLen       = 200
	maxSubjectLen     = 200
	maxAssignedLen    = 200
	maxDateLen        = 10
	maxQueryLen       = 200
	maxDealValueCents = 1 << 48 // ~281 trillion minor units; guards int64 overflow downstream
)

// validRefID bounds foreign-reference ids (company_id, contact_id,
// entity_id, lead_id): they are opaque random hex ids, so anything longer
// is junk.
const maxRefIDLen = 64

func writeNotFound(w http.ResponseWriter) {
	httputil.WriteJSON(w, http.StatusNotFound, map[string]string{"error": "not_found"})
}

func writeValidation(w http.ResponseWriter) {
	httputil.WriteJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": "validation_failed"})
}

func writeStoreError(w http.ResponseWriter) {
	httputil.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "store_error"})
}

// writeStoreErrorOrNotFound maps ErrNotFound to the id-hiding 404 and
// anything else to a 500, so callers never leak which ids exist.
func writeStoreErrorOrNotFound(w http.ResponseWriter, err error) {
	if !errors.Is(err, ErrNotFound) {
		writeStoreError(w)

		return
	}

	writeNotFound(w)
}

// writeCreateError maps the create-path store errors: a full tenant quota
// is a 409 the client can act on; anything else stays a generic 500.
func writeCreateError(w http.ResponseWriter, err error) {
	if errors.Is(err, ErrTenantFull) {
		httputil.WriteJSON(w, http.StatusConflict, map[string]string{"error": "tenant_limit_reached"})

		return
	}

	writeStoreError(w)
}

// decodeBody reads and bounds a JSON body into v.
func decodeBody(w http.ResponseWriter, r *http.Request, v any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		writeValidation(w)

		return false
	}

	return true
}

// pageParams reads ?page=&limit= with the leads contract's defaults (1 and
// 25), clamped to sane bounds; junk values fall back to the defaults.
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

// validRefID reports whether a foreign-reference id is shaped like an id.
func validRefID(id string) bool {
	return id == "" || len(id) <= maxRefIDLen
}

// nonEmpty reports whether s has visible content.
func nonEmpty(s string) bool {
	return strings.TrimSpace(s) != ""
}

// Auditor receives one row per successful mutation (issue #64). Handlers
// receive it as an interface; a nil Auditor (or a nil *audit.Recorder)
// silently skips recording so token-less local runs and focused package
// tests keep working unchanged.
type Auditor interface {
	Record(entry audit.Entry)
}

// recordMutation marshals the snapshots and writes one audit row: who (the
// verified tenant/actor id), what (action + entity), when (the store
// stamps it) and the before/after payloads. Ledger failures never break
// the mutation path — the ledger is advisory, not transactional.
func recordMutation(auditor Auditor, r *http.Request, action, entityType, entityID string, before, after any) {
	if auditor == nil {
		return
	}

	subject := auth.Subject(r.Context())
	entry := audit.Entry{
		TenantID: subject, ActorID: subject,
		Action: action, EntityType: entityType, EntityID: entityID,
	}
	if before != nil {
		if b, err := json.Marshal(before); err == nil {
			entry.Before = b
		}
	}
	if after != nil {
		if a, err := json.Marshal(after); err == nil {
			entry.After = a
		}
	}

	auditor.Record(entry)
}

// recordBeforeMissing writes the ledger row when the pre-mutation snapshot
// read failed but the mutation itself succeeded (review round 2, minor #3):
// silence would hide a real change, so the row carries an empty before
// snapshot and a .before-missing action flag that keeps the row queryable
// by the base action prefix.
func recordBeforeMissing(auditor Auditor, r *http.Request, action, entityType, entityID string, after any) {
	recordMutation(auditor, r, action+".before-missing", entityType, entityID, map[string]any{}, after)
}

// --- Companies ---

// companiesHandler carries the companies endpoints' shared dependency.
type companiesHandler struct {
	store   Store
	auditor Auditor
}

// NewCompaniesHandler mounts the tenant-scoped companies CRUD routes.
func NewCompaniesHandler(store Store, auditor Auditor) http.Handler {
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
	return nonEmpty(b.Name) &&
		len(b.Name) <= maxNameLen &&
		len(b.Domain) <= maxDomainLen &&
		len(b.Industry) <= maxIndustryLen &&
		len(b.Notes) <= maxNotesLen &&
		len(b.LeadID) <= maxRefIDLen
}

func (h *companiesHandler) handleCreate(w http.ResponseWriter, r *http.Request) {
	var body companyBody
	if !decodeBody(w, r, &body) || !body.valid() {
		writeValidation(w)

		return
	}

	created, err := h.store.CreateCompany(Company{
		TenantID: auth.Subject(r.Context()),
		Name:     strings.TrimSpace(body.Name),
		Domain:   body.Domain,
		Industry: body.Industry,
		Notes:    body.Notes,
		LeadID:   body.LeadID,
	})
	if err != nil {
		writeCreateError(w, err)

		return
	}

	recordMutation(h.auditor, r, "crm.company.created", "company", created.ID, nil, created)

	httputil.WriteJSON(w, http.StatusCreated, created)
}

func (h *companiesHandler) handleList(w http.ResponseWriter, r *http.Request) {
	page, limit := pageParams(r)

	items, total, err := h.store.ListCompanies(auth.Subject(r.Context()), page, limit)
	if err != nil {
		writeStoreError(w)

		return
	}

	httputil.WriteJSON(w, http.StatusOK, map[string]any{
		"data": items,
		"meta": map[string]int{"page": page, "limit": limit, "total": total},
	})
}

func (h *companiesHandler) handleGet(w http.ResponseWriter, r *http.Request) {
	company, err := h.store.GetCompany(auth.Subject(r.Context()), r.PathValue("id"))
	if err != nil {
		writeStoreErrorOrNotFound(w, err)

		return
	}

	httputil.WriteJSON(w, http.StatusOK, company)
}

func (h *companiesHandler) handleUpdate(w http.ResponseWriter, r *http.Request) {
	var patch CompanyPatch
	if !decodeBody(w, r, &patch) {
		return
	}
	if patch.Name != nil {
		if !nonEmpty(*patch.Name) || len(*patch.Name) > maxNameLen {
			writeValidation(w)

			return
		}
		*patch.Name = strings.TrimSpace(*patch.Name)
	}
	if patch.Domain != nil && len(*patch.Domain) > maxDomainLen ||
		patch.Industry != nil && len(*patch.Industry) > maxIndustryLen ||
		patch.Notes != nil && len(*patch.Notes) > maxNotesLen {
		writeValidation(w)

		return
	}

	before, beforeErr := h.store.GetCompany(auth.Subject(r.Context()), r.PathValue("id"))

	updated, err := h.store.UpdateCompany(auth.Subject(r.Context()), r.PathValue("id"), patch)
	if err != nil {
		writeStoreErrorOrNotFound(w, err)

		return
	}

	if beforeErr == nil {
		recordMutation(h.auditor, r, "crm.company.updated", "company", updated.ID, before, updated)
	} else {
		recordBeforeMissing(h.auditor, r, "crm.company.updated", "company", updated.ID, updated)
	}

	httputil.WriteJSON(w, http.StatusOK, updated)
}

func (h *companiesHandler) handleDelete(w http.ResponseWriter, r *http.Request) {
	before, beforeErr := h.store.GetCompany(auth.Subject(r.Context()), r.PathValue("id"))

	if err := h.store.DeleteCompany(auth.Subject(r.Context()), r.PathValue("id")); err != nil {
		writeStoreErrorOrNotFound(w, err)

		return
	}

	if beforeErr == nil {
		recordMutation(h.auditor, r, "crm.company.deleted", "company", before.ID, before, nil)
	} else {
		recordBeforeMissing(h.auditor, r, "crm.company.deleted", "company", r.PathValue("id"), nil)
	}

	w.WriteHeader(http.StatusNoContent)
}

// --- Contacts ---

// contactsHandler carries the contacts endpoints' shared dependency.
type contactsHandler struct {
	store   Store
	auditor Auditor
}

// NewContactsHandler mounts the tenant-scoped contacts CRUD routes. The
// list route honors ?company_id= so a company detail page can render its
// people.
func NewContactsHandler(store Store, auditor Auditor) http.Handler {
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
	return nonEmpty(b.Name) &&
		len(b.Name) <= maxNameLen &&
		len(b.Email) <= maxEmailLen &&
		len(b.Phone) <= maxPhoneLen &&
		len(b.Title) <= maxTitleLen &&
		len(b.CompanyID) <= maxRefIDLen &&
		len(b.LeadID) <= maxRefIDLen
}

func (h *contactsHandler) handleCreate(w http.ResponseWriter, r *http.Request) {
	var body contactBody
	if !decodeBody(w, r, &body) || !body.valid() {
		writeValidation(w)

		return
	}

	created, err := h.store.CreateContact(Contact{
		TenantID:  auth.Subject(r.Context()),
		Name:      strings.TrimSpace(body.Name),
		Email:     body.Email,
		Phone:     body.Phone,
		Title:     body.Title,
		CompanyID: body.CompanyID,
		LeadID:    body.LeadID,
	})
	if err != nil {
		writeCreateError(w, err)

		return
	}

	recordMutation(h.auditor, r, "crm.contact.created", "contact", created.ID, nil, created)

	httputil.WriteJSON(w, http.StatusCreated, created)
}

func (h *contactsHandler) handleList(w http.ResponseWriter, r *http.Request) {
	page, limit := pageParams(r)
	companyID := r.URL.Query().Get("company_id")
	if !validRefID(companyID) {
		writeValidation(w)

		return
	}

	items, total, err := h.store.ListContacts(auth.Subject(r.Context()), page, limit, companyID)
	if err != nil {
		writeStoreError(w)

		return
	}

	httputil.WriteJSON(w, http.StatusOK, map[string]any{
		"data": items,
		"meta": map[string]int{"page": page, "limit": limit, "total": total},
	})
}

func (h *contactsHandler) handleGet(w http.ResponseWriter, r *http.Request) {
	contact, err := h.store.GetContact(auth.Subject(r.Context()), r.PathValue("id"))
	if err != nil {
		writeStoreErrorOrNotFound(w, err)

		return
	}

	httputil.WriteJSON(w, http.StatusOK, contact)
}

func (h *contactsHandler) handleUpdate(w http.ResponseWriter, r *http.Request) {
	var patch ContactPatch
	if !decodeBody(w, r, &patch) {
		return
	}
	if patch.Name != nil {
		if !nonEmpty(*patch.Name) || len(*patch.Name) > maxNameLen {
			writeValidation(w)

			return
		}
		*patch.Name = strings.TrimSpace(*patch.Name)
	}
	if patch.Email != nil && len(*patch.Email) > maxEmailLen ||
		patch.Phone != nil && len(*patch.Phone) > maxPhoneLen ||
		patch.Title != nil && len(*patch.Title) > maxTitleLen ||
		patch.CompanyID != nil && len(*patch.CompanyID) > maxRefIDLen {
		writeValidation(w)

		return
	}

	before, beforeErr := h.store.GetContact(auth.Subject(r.Context()), r.PathValue("id"))

	updated, err := h.store.UpdateContact(auth.Subject(r.Context()), r.PathValue("id"), patch)
	if err != nil {
		writeStoreErrorOrNotFound(w, err)

		return
	}

	if beforeErr == nil {
		recordMutation(h.auditor, r, "crm.contact.updated", "contact", updated.ID, before, updated)
	} else {
		recordBeforeMissing(h.auditor, r, "crm.contact.updated", "contact", updated.ID, updated)
	}

	httputil.WriteJSON(w, http.StatusOK, updated)
}

func (h *contactsHandler) handleDelete(w http.ResponseWriter, r *http.Request) {
	before, beforeErr := h.store.GetContact(auth.Subject(r.Context()), r.PathValue("id"))

	if err := h.store.DeleteContact(auth.Subject(r.Context()), r.PathValue("id")); err != nil {
		writeStoreErrorOrNotFound(w, err)

		return
	}

	if beforeErr == nil {
		recordMutation(h.auditor, r, "crm.contact.deleted", "contact", before.ID, before, nil)
	} else {
		recordBeforeMissing(h.auditor, r, "crm.contact.deleted", "contact", r.PathValue("id"), nil)
	}

	w.WriteHeader(http.StatusNoContent)
}

// --- Deals ---

// dealsHandler carries the deals endpoints' shared dependency.
type dealsHandler struct {
	store   Store
	auditor Auditor
}

// NewDealsHandler mounts the tenant-scoped deals CRUD routes plus the
// stage-move API (PATCH /api/deals/{id}/stage) the kanban board calls.
func NewDealsHandler(store Store, auditor Auditor) http.Handler {
	h := &dealsHandler{store: store, auditor: auditor}

	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/deals", h.handleCreate)
	mux.HandleFunc("GET /api/deals", h.handleList)
	mux.HandleFunc("GET /api/deals/{id}", h.handleGet)
	mux.HandleFunc("PATCH /api/deals/{id}", h.handleUpdate)
	mux.HandleFunc("PATCH /api/deals/{id}/stage", h.handleMoveStage)
	mux.HandleFunc("DELETE /api/deals/{id}", h.handleDelete)

	return mux
}

type dealBody struct {
	Name       string `json:"name"`
	CompanyID  string `json:"company_id"`
	ContactID  string `json:"contact_id"`
	ValueCents *int64 `json:"value_cents"`
	Stage      string `json:"stage"`
	CloseDate  string `json:"close_date"`
}

func (b dealBody) valid() bool {
	if !nonEmpty(b.Name) || len(b.Name) > maxNameLen {
		return false
	}
	if len(b.CompanyID) > maxRefIDLen || len(b.ContactID) > maxRefIDLen {
		return false
	}
	if b.ValueCents != nil && (*b.ValueCents < 0 || *b.ValueCents > maxDealValueCents) {
		return false
	}
	if b.Stage != "" && !ValidStage(b.Stage) {
		return false
	}
	if !ValidDate(b.CloseDate) {
		return false
	}

	return true
}

func (h *dealsHandler) handleCreate(w http.ResponseWriter, r *http.Request) {
	var body dealBody
	if !decodeBody(w, r, &body) || !body.valid() {
		writeValidation(w)

		return
	}

	deal := Deal{
		TenantID:  auth.Subject(r.Context()),
		Name:      strings.TrimSpace(body.Name),
		CompanyID: body.CompanyID,
		ContactID: body.ContactID,
		Stage:     DealStage(body.Stage),
		CloseDate: body.CloseDate,
	}
	if body.ValueCents != nil {
		deal.ValueCents = *body.ValueCents
	}

	created, err := h.store.CreateDeal(deal)
	if err != nil {
		writeCreateError(w, err)

		return
	}

	recordMutation(h.auditor, r, "crm.deal.created", "deal", created.ID, nil, created)

	httputil.WriteJSON(w, http.StatusCreated, created)
}

func (h *dealsHandler) handleList(w http.ResponseWriter, r *http.Request) {
	page, limit := pageParams(r)
	stage := r.URL.Query().Get("stage")
	if stage != "" && !ValidStage(stage) {
		writeValidation(w)

		return
	}

	// Cursor (keyset) mode, issue #64: any presence of ?cursor= - including
	// the empty value, which starts the walk - opts the request into the
	// insert-safe listing and retires the offset contract on this path.
	if _, cursorMode := r.URL.Query()["cursor"]; cursorMode {
		cursor := r.URL.Query().Get("cursor")
		if cursor != "" {
			if _, _, err := DecodeCursor(cursor); err != nil {
				writeValidation(w)

				return
			}
		}

		items, next, total, err := h.store.ListDealsCursor(auth.Subject(r.Context()), stage, cursor, limit)
		if err != nil {
			if errors.Is(err, ErrInvalidCursor) || errors.Is(err, ErrInvalidStage) {
				writeValidation(w)

				return
			}
			writeStoreError(w)

			return
		}

		httputil.WriteJSON(w, http.StatusOK, map[string]any{
			"data": items,
			"meta": map[string]any{"limit": limit, "total": total, "next_cursor": next},
		})

		return
	}

	items, total, err := h.store.ListDeals(auth.Subject(r.Context()), page, limit, stage)
	if err != nil {
		writeStoreError(w)

		return
	}

	httputil.WriteJSON(w, http.StatusOK, map[string]any{
		"data": items,
		"meta": map[string]int{"page": page, "limit": limit, "total": total},
	})
}

func (h *dealsHandler) handleGet(w http.ResponseWriter, r *http.Request) {
	deal, err := h.store.GetDeal(auth.Subject(r.Context()), r.PathValue("id"))
	if err != nil {
		writeStoreErrorOrNotFound(w, err)

		return
	}

	httputil.WriteJSON(w, http.StatusOK, deal)
}

func (h *dealsHandler) handleUpdate(w http.ResponseWriter, r *http.Request) {
	var patch DealPatch
	if !decodeBody(w, r, &patch) {
		return
	}
	if patch.Name != nil {
		if !nonEmpty(*patch.Name) || len(*patch.Name) > maxNameLen {
			writeValidation(w)

			return
		}
		*patch.Name = strings.TrimSpace(*patch.Name)
	}
	if patch.Stage != nil && !ValidStage(*patch.Stage) {
		writeValidation(w)

		return
	}
	if patch.CloseDate != nil && !ValidDate(*patch.CloseDate) {
		writeValidation(w)

		return
	}
	if patch.CompanyID != nil && len(*patch.CompanyID) > maxRefIDLen ||
		patch.ContactID != nil && len(*patch.ContactID) > maxRefIDLen ||
		patch.ValueCents != nil && (*patch.ValueCents < 0 || *patch.ValueCents > maxDealValueCents) {
		writeValidation(w)

		return
	}

	before, beforeErr := h.store.GetDeal(auth.Subject(r.Context()), r.PathValue("id"))

	updated, err := h.store.UpdateDeal(auth.Subject(r.Context()), r.PathValue("id"), patch)
	if err != nil {
		writeDealStoreError(w, err)

		return
	}

	if beforeErr == nil {
		recordMutation(h.auditor, r, "crm.deal.updated", "deal", updated.ID, before, updated)
	} else {
		recordBeforeMissing(h.auditor, r, "crm.deal.updated", "deal", updated.ID, updated)
	}

	httputil.WriteJSON(w, http.StatusOK, updated)
}

// stageBody is the stage-move payload.
type stageBody struct {
	Stage string `json:"stage"`
}

// handleMoveStage is the stage-move API: PATCH /api/deals/{id}/stage with
// {"stage":"won"}. An invalid stage is a 422; a terminal deal asked to move
// again is a 409 the board disables ahead of time.
func (h *dealsHandler) handleMoveStage(w http.ResponseWriter, r *http.Request) {
	var body stageBody
	if !decodeBody(w, r, &body) {
		return
	}
	if !ValidStage(body.Stage) {
		writeValidation(w)

		return
	}

	before, beforeErr := h.store.GetDeal(auth.Subject(r.Context()), r.PathValue("id"))

	updated, err := h.store.MoveDealStage(auth.Subject(r.Context()), r.PathValue("id"), DealStage(body.Stage))
	if err != nil {
		writeDealStoreError(w, err)

		return
	}

	if beforeErr == nil {
		recordMutation(h.auditor, r, "crm.deal.stage_moved", "deal", updated.ID, before, updated)
	} else {
		recordBeforeMissing(h.auditor, r, "crm.deal.stage_moved", "deal", updated.ID, updated)
	}

	httputil.WriteJSON(w, http.StatusOK, updated)
}

func (h *dealsHandler) handleDelete(w http.ResponseWriter, r *http.Request) {
	before, beforeErr := h.store.GetDeal(auth.Subject(r.Context()), r.PathValue("id"))

	if err := h.store.DeleteDeal(auth.Subject(r.Context()), r.PathValue("id")); err != nil {
		writeStoreErrorOrNotFound(w, err)

		return
	}

	if beforeErr == nil {
		recordMutation(h.auditor, r, "crm.deal.deleted", "deal", before.ID, before, nil)
	} else {
		recordBeforeMissing(h.auditor, r, "crm.deal.deleted", "deal", r.PathValue("id"), nil)
	}

	w.WriteHeader(http.StatusNoContent)
}

// writeDealStoreError maps the deal-specific store errors onto statuses:
// invalid stage/value/date are client errors, a terminal deal's re-move is
// a 409, unknown ids are 404, anything else is a 500.
func writeDealStoreError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrInvalidStage), errors.Is(err, ErrInvalidValue), errors.Is(err, ErrInvalidDate):
		writeValidation(w)
	case errors.Is(err, ErrDealClosed):
		httputil.WriteJSON(w, http.StatusConflict, map[string]string{"error": "deal_closed"})
	default:
		writeStoreErrorOrNotFound(w, err)
	}
}

// --- Tasks / activities ---

// tasksHandler carries the tasks endpoints' shared dependency.
type tasksHandler struct {
	store   Store
	auditor Auditor
}

// NewTasksHandler mounts the tenant-scoped tasks CRUD routes. The list
// route honors ?type=&status=&entity_type=&entity_id= — the entity pair is
// the per-entity activity feed.
func NewTasksHandler(store Store, auditor Auditor) http.Handler {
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
	if !nonEmpty(b.Subject) || len(b.Subject) > maxSubjectLen {
		return false
	}
	if len(b.Notes) > maxNotesLen || len(b.AssignedTo) > maxAssignedLen {
		return false
	}
	if !ValidDate(b.DueDate) {
		return false
	}
	if b.EntityType != "" && !ValidEntityType(b.EntityType) {
		return false
	}
	if len(b.EntityID) > maxRefIDLen {
		return false
	}

	return true
}

func (h *tasksHandler) handleCreate(w http.ResponseWriter, r *http.Request) {
	var body taskBody
	if !decodeBody(w, r, &body) || !body.valid() {
		writeValidation(w)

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
		writeCreateError(w, err)

		return
	}

	recordMutation(h.auditor, r, "crm.task.created", "task", created.ID, nil, created)

	httputil.WriteJSON(w, http.StatusCreated, created)
}

func (h *tasksHandler) handleList(w http.ResponseWriter, r *http.Request) {
	page, limit := pageParams(r)

	filter := TaskFilter{
		Type:       r.URL.Query().Get("type"),
		Status:     r.URL.Query().Get("status"),
		EntityType: r.URL.Query().Get("entity_type"),
		EntityID:   r.URL.Query().Get("entity_id"),
	}
	if filter.Type != "" && !ValidTaskType(filter.Type) ||
		filter.Status != "" && filter.Status != TaskOpen && filter.Status != TaskDone ||
		filter.EntityType != "" && !ValidEntityType(filter.EntityType) ||
		len(filter.EntityID) > maxRefIDLen {
		writeValidation(w)

		return
	}

	// Cursor (keyset) mode, issue #64: the activity feed walks this listing,
	// so ?cursor= opts into the insert-safe keyset walk (the empty cursor
	// value starts it).
	if _, cursorMode := r.URL.Query()["cursor"]; cursorMode {
		cursor := r.URL.Query().Get("cursor")
		if cursor != "" {
			if _, _, err := DecodeCursor(cursor); err != nil {
				writeValidation(w)

				return
			}
		}

		items, next, total, err := h.store.ListTasksCursor(auth.Subject(r.Context()), filter, cursor, limit)
		if err != nil {
			if errors.Is(err, ErrInvalidCursor) {
				writeValidation(w)

				return
			}
			writeStoreError(w)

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
		writeStoreError(w)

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
		writeStoreErrorOrNotFound(w, err)

		return
	}

	httputil.WriteJSON(w, http.StatusOK, task)
}

func (h *tasksHandler) handleUpdate(w http.ResponseWriter, r *http.Request) {
	var patch TaskPatch
	if !decodeBody(w, r, &patch) {
		return
	}
	if patch.Subject != nil {
		if !nonEmpty(*patch.Subject) || len(*patch.Subject) > maxSubjectLen {
			writeValidation(w)

			return
		}
		*patch.Subject = strings.TrimSpace(*patch.Subject)
	}
	if patch.Type != nil && !ValidTaskType(*patch.Type) {
		writeValidation(w)

		return
	}
	if patch.DueDate != nil && !ValidDate(*patch.DueDate) {
		writeValidation(w)

		return
	}
	if patch.Status != nil && *patch.Status != TaskOpen && *patch.Status != TaskDone {
		writeValidation(w)

		return
	}
	if patch.Notes != nil && len(*patch.Notes) > maxNotesLen ||
		patch.AssignedTo != nil && len(*patch.AssignedTo) > maxAssignedLen {
		writeValidation(w)

		return
	}

	before, beforeErr := h.store.GetTask(auth.Subject(r.Context()), r.PathValue("id"))

	updated, err := h.store.UpdateTask(auth.Subject(r.Context()), r.PathValue("id"), patch)
	if err != nil {
		writeTaskStoreError(w, err)

		return
	}

	if beforeErr == nil {
		recordMutation(h.auditor, r, "crm.task.updated", "task", updated.ID, before, updated)
	} else {
		recordBeforeMissing(h.auditor, r, "crm.task.updated", "task", updated.ID, updated)
	}

	httputil.WriteJSON(w, http.StatusOK, updated)
}

func (h *tasksHandler) handleDelete(w http.ResponseWriter, r *http.Request) {
	before, beforeErr := h.store.GetTask(auth.Subject(r.Context()), r.PathValue("id"))

	if err := h.store.DeleteTask(auth.Subject(r.Context()), r.PathValue("id")); err != nil {
		writeStoreErrorOrNotFound(w, err)

		return
	}

	if beforeErr == nil {
		recordMutation(h.auditor, r, "crm.task.deleted", "task", before.ID, before, nil)
	} else {
		recordBeforeMissing(h.auditor, r, "crm.task.deleted", "task", r.PathValue("id"), nil)
	}

	w.WriteHeader(http.StatusNoContent)
}

// writeTaskStoreError maps the task-specific store errors onto statuses.
func writeTaskStoreError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrInvalidTaskType), errors.Is(err, ErrInvalidStatus), errors.Is(err, ErrInvalidDate):
		writeValidation(w)
	default:
		writeStoreErrorOrNotFound(w, err)
	}
}

// --- Global search ---

// searchHandler serves GET /api/search?q= across the CRM collections and
// the original leads, merging the two stores' hits into one envelope.
type searchHandler struct {
	store Store
	leads leads.Store
}

// NewSearchHandler mounts the global search route. The lead group comes
// from the leads store so the results page can link back to the original
// entity rows.
func NewSearchHandler(store Store, leadStore leads.Store) http.Handler {
	h := &searchHandler{store: store, leads: leadStore}

	return http.HandlerFunc(h.handleSearch)
}

func (h *searchHandler) handleSearch(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query().Get("q")
	if len(query) > maxQueryLen {
		writeValidation(w)

		return
	}

	tenant := auth.Subject(r.Context())
	results := h.store.SearchCRM(tenant, query)

	// Lead hits: the leads store lists newest-first pages, so scan up to
	// maxSearchPerGroup pages until the cap is reached — bounded by the
	// store's maxListLimit, never a full-table walk in the common case.
	if needle := strings.ToLower(strings.TrimSpace(query)); needle != "" {
		for page := 1; len(results.Leads) < maxSearchPerGroup && page <= maxLimit; page++ {
			items, total, err := h.leads.List(tenant, page, maxLimit)
			if err != nil || len(items) == 0 {
				break
			}
			for _, lead := range items {
				if len(results.Leads) >= maxSearchPerGroup {
					break
				}
				if containsAny(needle, lead.Name, lead.Company, lead.Email, lead.Notes) {
					results.Leads = append(results.Leads, SearchHit{
						ID: lead.ID, Name: lead.Name, Subtitle: lead.Company, Href: "/leads/" + lead.ID,
					})
				}
			}
			if page*maxLimit >= total {
				break
			}
		}
	}

	results.Total = len(results.Leads) + len(results.Companies) + len(results.Contacts) + len(results.Deals) + len(results.Tasks)

	httputil.WriteJSON(w, http.StatusOK, map[string]any{
		"results": results,
		"meta":    map[string]any{"q": query, "total": results.Total},
	})
}
