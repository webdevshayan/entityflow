package deals

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/webdevshayan/entityflow/apps/api/auth"
	"github.com/webdevshayan/entityflow/apps/api/internal/httputil"
)

const (
	maxLimit      = 100
	maxBodyBytes  = 1 << 20
	maxTitleLen   = 200
	maxRefLen     = 64
	maxNotesLen   = 10000
	maxCurrency   = 8
	maxValueCents = int64(1) << 53 // ~9e15 cents: keep inside float53 so JS clients stay exact
)

type dealsHandler struct {
	store Store
}

// NewDealsHandler mounts the tenant-scoped deal CRUD routes. Must sit behind
// auth.RequireAuth: handlers read the verified JWT sub as tenant id.
func NewDealsHandler(store Store) http.Handler {
	h := &dealsHandler{store: store}

	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/deals", h.handleCreate)
	mux.HandleFunc("GET /api/deals", h.handleList)
	mux.HandleFunc("GET /api/deals/board", h.handleBoard)
	mux.HandleFunc("GET /api/deals/{id}", h.handleGet)
	mux.HandleFunc("PATCH /api/deals/{id}", h.handleUpdate)
	mux.HandleFunc("DELETE /api/deals/{id}", h.handleDelete)

	return mux
}

type dealBody struct {
	Title      string `json:"title"`
	CompanyID  string `json:"company_id"`
	ContactID  string `json:"contact_id"`
	ValueCents *int64 `json:"value_cents"`
	Currency   string `json:"currency"`
	Stage      string `json:"stage"`
	Notes      string `json:"notes"`
}

func (h *dealsHandler) handleCreate(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)

	var body dealBody
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeValidation(w)
		return
	}
	if strings.TrimSpace(body.Title) == "" || !validFieldLengths(body.Title, body.CompanyID, body.ContactID, body.Notes, body.Currency) {
		writeValidation(w)
		return
	}
	if body.ValueCents != nil && (*body.ValueCents < 0 || *body.ValueCents > maxValueCents) {
		writeValidation(w)
		return
	}
	if body.Stage != "" && !ValidStage(body.Stage) {
		writeValidation(w)
		return
	}

	deal := Deal{
		TenantID:  auth.Subject(r.Context()),
		Title:     strings.TrimSpace(body.Title),
		CompanyID: body.CompanyID,
		ContactID: body.ContactID,
		Stage:     body.Stage,
		Notes:     body.Notes,
		Currency:  body.Currency,
	}
	if body.ValueCents != nil {
		deal.ValueCents = *body.ValueCents
	}
	created, err := h.store.Create(deal)
	if err != nil {
		writeStoreError(w, err)
		return
	}

	httputil.WriteJSON(w, http.StatusCreated, created)
}

func (h *dealsHandler) handleList(w http.ResponseWriter, r *http.Request) {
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

// handleBoard returns the full unpaged board grouped by stage — the kanban
// view's one-shot fetch. Grouping lives here so every client sees the same
// column order (Stages) with zero client-side stage plumbing.
func (h *dealsHandler) handleBoard(w http.ResponseWriter, r *http.Request) {
	all := h.store.ListAll(auth.Subject(r.Context()))
	board := make(map[string][]Deal, len(Stages))
	for _, stage := range Stages {
		board[string(stage)] = []Deal{}
	}
	for _, deal := range all {
		if _, ok := board[deal.Stage]; ok {
			board[deal.Stage] = append(board[deal.Stage], deal)
		}
	}

	httputil.WriteJSON(w, http.StatusOK, map[string]any{"board": board, "total": len(all)})
}

func (h *dealsHandler) handleGet(w http.ResponseWriter, r *http.Request) {
	deal, err := h.store.Get(auth.Subject(r.Context()), r.PathValue("id"))
	if err != nil {
		writeStoreError(w, err)
		return
	}

	httputil.WriteJSON(w, http.StatusOK, deal)
}

func (h *dealsHandler) handleUpdate(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)

	var patch Patch
	if err := json.NewDecoder(r.Body).Decode(&patch); err != nil {
		writeValidation(w)
		return
	}
	if patch.Title != nil && strings.TrimSpace(*patch.Title) == "" {
		writeValidation(w)
		return
	}
	if patch.ValueCents != nil && (*patch.ValueCents < 0 || *patch.ValueCents > maxValueCents) {
		writeValidation(w)
		return
	}
	if !validPatchLengths(patch) {
		writeValidation(w)
		return
	}

	deal, err := h.store.Update(auth.Subject(r.Context()), r.PathValue("id"), patch)
	if err != nil {
		writeStoreError(w, err)
		return
	}

	httputil.WriteJSON(w, http.StatusOK, deal)
}

func (h *dealsHandler) handleDelete(w http.ResponseWriter, r *http.Request) {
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

func validFieldLengths(title, companyID, contactID, notes, currency string) bool {
	return len(title) <= maxTitleLen && len(companyID) <= maxRefLen &&
		len(contactID) <= maxRefLen && len(notes) <= maxNotesLen &&
		len(currency) <= maxCurrency
}

func validPatchLengths(patch Patch) bool {
	if patch.Title != nil && len(*patch.Title) > maxTitleLen {
		return false
	}
	if patch.CompanyID != nil && len(*patch.CompanyID) > maxRefLen {
		return false
	}
	if patch.ContactID != nil && len(*patch.ContactID) > maxRefLen {
		return false
	}
	if patch.Currency != nil && len(*patch.Currency) > maxCurrency {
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
	case errors.Is(err, ErrInvalidStage):
		httputil.WriteJSON(w, http.StatusUnprocessableEntity,
			map[string]string{"error": "invalid_stage"})
	default:
		httputil.WriteJSON(w, http.StatusInternalServerError,
			map[string]string{"error": "internal_error"})
	}
}
