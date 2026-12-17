// Package deals implements the tenant-scoped pipeline of the CRM and its
// HTTP surface: CRUD, the kanban stage-move API (PATCH
// /api/deals/{id}/stage) with terminal-stage protection, per-stage and
// page/limit listing, and the keyset (cursor) listing that stays stable
// under concurrent inserts (issue #64). Deals link to companies and
// contacts as opaque ids and stamp StageEnteredAt on every stage move so
// the deal-risk agent's stalled-stage timers stay truthful. Mounted behind
// auth.RequireAuth — every route reads the verified JWT sub as the tenant
// id and filters storage by it, exactly like the leads package.
package deals

import (
	"errors"
	"net/http"
	"strings"

	keyset "github.com/webdevshayan/entityflow/apps/api/internal/cursor"

	"github.com/webdevshayan/entityflow/apps/api/auth"
	"github.com/webdevshayan/entityflow/apps/api/internal/crmhttp"
	"github.com/webdevshayan/entityflow/apps/api/internal/httputil"
)

// dealsHandler carries the deals endpoints' shared dependency.
type dealsHandler struct {
	store   Store
	auditor crmhttp.Auditor
}

// NewDealsHandler mounts the tenant-scoped deals CRUD routes plus the
// stage-move API (PATCH /api/deals/{id}/stage) the kanban board calls.
func NewDealsHandler(store Store, auditor crmhttp.Auditor) http.Handler {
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
	if !crmhttp.NonEmpty(b.Name) || len(b.Name) > crmhttp.MaxNameLen {
		return false
	}
	if len(b.CompanyID) > crmhttp.MaxRefIDLen || len(b.ContactID) > crmhttp.MaxRefIDLen {
		return false
	}
	if b.ValueCents != nil && (*b.ValueCents < 0 || *b.ValueCents > crmhttp.MaxDealValueCents) {
		return false
	}
	if b.Stage != "" && !ValidStage(b.Stage) {
		return false
	}
	if !crmhttp.ValidDate(b.CloseDate) {
		return false
	}

	return true
}

func (h *dealsHandler) handleCreate(w http.ResponseWriter, r *http.Request) {
	var body dealBody
	if !crmhttp.DecodeBody(w, r, &body) || !body.valid() {
		crmhttp.WriteValidation(w)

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
		crmhttp.WriteCreateError(w, err)

		return
	}

	crmhttp.RecordMutation(h.auditor, r, "crm.deal.created", "deal", created.ID, nil, created)

	httputil.WriteJSON(w, http.StatusCreated, created)
}

func (h *dealsHandler) handleList(w http.ResponseWriter, r *http.Request) {
	page, limit := crmhttp.PageParams(r)
	stage := r.URL.Query().Get("stage")
	if stage != "" && !ValidStage(stage) {
		crmhttp.WriteValidation(w)

		return
	}

	// Cursor (keyset) mode, issue #64: any presence of ?cursor= - including
	// the empty value, which starts the walk - opts the request into the
	// insert-safe listing and retires the offset contract on this path.
	if _, cursorMode := r.URL.Query()["cursor"]; cursorMode {
		cursor := r.URL.Query().Get("cursor")
		if cursor != "" {
			if _, _, err := keyset.Decode(cursor); err != nil {
				crmhttp.WriteValidation(w)

				return
			}
		}

		items, next, total, err := h.store.ListDealsCursor(auth.Subject(r.Context()), stage, cursor, limit)
		if err != nil {
			if errors.Is(err, ErrInvalidCursor) || errors.Is(err, ErrInvalidStage) {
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

	items, total, err := h.store.List(auth.Subject(r.Context()), page, limit, stage)
	if err != nil {
		crmhttp.WriteStoreError(w)

		return
	}

	httputil.WriteJSON(w, http.StatusOK, map[string]any{
		"data": items,
		"meta": map[string]int{"page": page, "limit": limit, "total": total},
	})
}

func (h *dealsHandler) handleGet(w http.ResponseWriter, r *http.Request) {
	deal, err := h.store.Get(auth.Subject(r.Context()), r.PathValue("id"))
	if err != nil {
		crmhttp.WriteStoreErrorOrNotFound(w, err)

		return
	}

	httputil.WriteJSON(w, http.StatusOK, deal)
}

func (h *dealsHandler) handleUpdate(w http.ResponseWriter, r *http.Request) {
	var patch DealPatch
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
	if patch.Stage != nil && !ValidStage(*patch.Stage) {
		crmhttp.WriteValidation(w)

		return
	}
	if patch.CloseDate != nil && !crmhttp.ValidDate(*patch.CloseDate) {
		crmhttp.WriteValidation(w)

		return
	}
	if patch.CompanyID != nil && len(*patch.CompanyID) > crmhttp.MaxRefIDLen ||
		patch.ContactID != nil && len(*patch.ContactID) > crmhttp.MaxRefIDLen ||
		patch.ValueCents != nil && (*patch.ValueCents < 0 || *patch.ValueCents > crmhttp.MaxDealValueCents) {
		crmhttp.WriteValidation(w)

		return
	}

	before, beforeErr := h.store.Get(auth.Subject(r.Context()), r.PathValue("id"))

	updated, err := h.store.Update(auth.Subject(r.Context()), r.PathValue("id"), patch)
	if err != nil {
		writeDealStoreError(w, err)

		return
	}

	if beforeErr == nil {
		crmhttp.RecordMutation(h.auditor, r, "crm.deal.updated", "deal", updated.ID, before, updated)
	} else {
		crmhttp.RecordBeforeMissing(h.auditor, r, "crm.deal.updated", "deal", updated.ID, updated)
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
	if !crmhttp.DecodeBody(w, r, &body) {
		return
	}
	if !ValidStage(body.Stage) {
		crmhttp.WriteValidation(w)

		return
	}

	before, beforeErr := h.store.Get(auth.Subject(r.Context()), r.PathValue("id"))

	updated, err := h.store.MoveDealStage(auth.Subject(r.Context()), r.PathValue("id"), DealStage(body.Stage))
	if err != nil {
		writeDealStoreError(w, err)

		return
	}

	if beforeErr == nil {
		crmhttp.RecordMutation(h.auditor, r, "crm.deal.stage_moved", "deal", updated.ID, before, updated)
	} else {
		crmhttp.RecordBeforeMissing(h.auditor, r, "crm.deal.stage_moved", "deal", updated.ID, updated)
	}

	httputil.WriteJSON(w, http.StatusOK, updated)
}

func (h *dealsHandler) handleDelete(w http.ResponseWriter, r *http.Request) {
	before, beforeErr := h.store.Get(auth.Subject(r.Context()), r.PathValue("id"))

	if err := h.store.Delete(auth.Subject(r.Context()), r.PathValue("id")); err != nil {
		crmhttp.WriteStoreErrorOrNotFound(w, err)

		return
	}

	if beforeErr == nil {
		crmhttp.RecordMutation(h.auditor, r, "crm.deal.deleted", "deal", before.ID, before, nil)
	} else {
		crmhttp.RecordBeforeMissing(h.auditor, r, "crm.deal.deleted", "deal", r.PathValue("id"), nil)
	}

	w.WriteHeader(http.StatusNoContent)
}

// writeDealStoreError maps the deal-specific store errors onto statuses:
// invalid stage/value/date are client errors, a terminal deal's re-move is
// a 409, unknown ids are 404, anything else is a 500.
func writeDealStoreError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrInvalidStage), errors.Is(err, ErrInvalidValue), errors.Is(err, ErrInvalidDate):
		crmhttp.WriteValidation(w)
	case errors.Is(err, ErrDealClosed):
		httputil.WriteJSON(w, http.StatusConflict, map[string]string{"error": "deal_closed"})
	default:
		crmhttp.WriteStoreErrorOrNotFound(w, err)
	}
}
