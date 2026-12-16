package deals

import (
	"errors"
	"sort"
	"sync"
	"time"

	keyset "github.com/webdevshayan/entityflow/apps/api/internal/cursor"

	"github.com/webdevshayan/entityflow/apps/api/internal/crmhttp"
	"github.com/webdevshayan/entityflow/apps/api/internal/ids"
)

// DealStage enumerates the pipeline stages a deal moves through. The stage
// move API (PATCH /api/deals/{id}/stage) validates against this set.
type DealStage string

// Deal pipeline stage values, discovery through closed; Stages below is
// their canonical order.
const (
	StageDiscovery   DealStage = "discovery"
	StageQualified   DealStage = "qualified"
	StageProposal    DealStage = "proposal"
	StageNegotiation DealStage = "negotiation"
	StageWon         DealStage = "won"
	StageLost        DealStage = "lost"
)

// Stages is the canonical pipeline order used by the board UI and the
// stage-move validation (won/lost are terminal).
var Stages = []DealStage{StageDiscovery, StageQualified, StageProposal, StageNegotiation, StageWon, StageLost}

// ValidStage reports whether s names a pipeline stage.
func ValidStage(s string) bool {
	for _, stage := range Stages {
		if string(stage) == s {
			return true
		}
	}

	return false
}

// Deal is a pipeline opportunity. Stage is one of the DealStage values;
// StageEnteredAt records when the deal last moved, which the deal-risk
// agent and the automation rules read to detect stalled deals. ValueCents
// is the deal value in minor units (cents) so money never crosses the API
// as a float. CloseDate is a plain YYYY-MM-DD calendar date.
type Deal struct {
	ID             string    `json:"id"`
	TenantID       string    `json:"tenant_id"`
	Name           string    `json:"name"`
	CompanyID      string    `json:"company_id,omitempty"`
	ContactID      string    `json:"contact_id,omitempty"`
	ValueCents     int64     `json:"value_cents"`
	Stage          DealStage `json:"stage"`
	CloseDate      string    `json:"close_date,omitempty"`
	StageEnteredAt time.Time `json:"stage_entered_at"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
}

// DealPatch is the update payload for deals. A present Stage applies through
// the generic PATCH too and re-stamps StageEnteredAt, so the stalled-stage
// timers stay truthful no matter which endpoint moved the deal.
type DealPatch struct {
	Name       *string `json:"name"`
	CompanyID  *string `json:"company_id"`
	ContactID  *string `json:"contact_id"`
	ValueCents *int64  `json:"value_cents"`
	Stage      *string `json:"stage"`
	CloseDate  *string `json:"close_date"`
}

// ErrDealClosed is returned by MoveDealStage when a terminal deal (won or
// lost) is asked to move again — the state machine never loops back.
var ErrDealClosed = errors.New("deal already closed")

// Deal-specific validation errors; the shared sentinels (not-found,
// tenant-full, invalid date, invalid cursor) come from internal/crmhttp.
var (
	ErrInvalidStage = errors.New("invalid stage")
	ErrInvalidValue = errors.New("invalid deal value")
)

// Sentinel store errors, shared with the other CRM entity families through
// internal/crmhttp so unknown ids stay non-enumerable everywhere.
var (
	ErrNotFound      = crmhttp.ErrNotFound
	ErrTenantFull    = crmhttp.ErrTenantFull
	ErrInvalidDate   = crmhttp.ErrInvalidDate
	ErrInvalidCursor = crmhttp.ErrInvalidCursor
)

// maxDealsPerTenant bounds the in-memory footprint of any single tenant,
// mirroring maxLeadsPerTenant (security flaw #24).
const maxDealsPerTenant = 1000

// Store persists the tenant's deals. Every method scopes by tenantID so the
// tenant scope is structural rather than a remembered WHERE clause. The
// Postgres implementation lands with the persistence work; tests and the
// current deployment use the in-memory one.
type Store interface {
	CreateDeal(deal Deal) (Deal, error)
	List(tenantID string, page, limit int, stage string) ([]Deal, int, error)

	// Cursor (keyset) variant - issue #64: offset pagination serves
	// duplicates or skips rows when inserts land between pages; this
	// anchors each page on the last row's (created_at, id) pair instead.
	// It returns the page, the opaque next cursor ("" when the walk is
	// done), and the filtered total, in (created_at DESC, id DESC) order.
	ListDealsCursor(tenantID, stage, cursor string, limit int) ([]Deal, string, int, error)
	Get(tenantID, id string) (Deal, error)
	Update(tenantID, id string, patch DealPatch) (Deal, error)
	MoveDealStage(tenantID, id string, stage DealStage) (Deal, error)
	Delete(tenantID, id string) error
}

// InMemoryStore is a process-local store guarded by its own mutex, keyed by
// tenant so the tenant scope is structural. Insertion order per collection
// gives deterministic newest-first listings. Data is lost on restart —
// acceptable until the Postgres store lands.
type InMemoryStore struct {
	mu    sync.Mutex
	deals map[string][]Deal
}

// NewInMemoryStore returns an empty, ready-to-use store.
func NewInMemoryStore() *InMemoryStore {
	return &InMemoryStore{
		deals: map[string][]Deal{},
	}
}

// CreateDeal stores a new deal. An empty stage defaults to discovery and
// StageEnteredAt is stamped now — a deal never exists outside the pipeline.
func (s *InMemoryStore) CreateDeal(deal Deal) (Deal, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if len(s.deals[deal.TenantID]) >= maxDealsPerTenant {
		return Deal{}, ErrTenantFull
	}

	if deal.Stage == "" {
		deal.Stage = StageDiscovery
	}
	if !ValidStage(string(deal.Stage)) {
		return Deal{}, ErrInvalidStage
	}

	now := time.Now().UTC()
	deal.ID = ids.New()
	deal.StageEnteredAt = now
	deal.CreatedAt = now
	deal.UpdatedAt = now
	s.deals[deal.TenantID] = append(s.deals[deal.TenantID], deal)

	return deal, nil
}

// List returns one page of the tenant's deals, newest first, optionally
// narrowed to one stage (the kanban board fetches per stage).
func (s *InMemoryStore) List(tenantID string, page, limit int, stage string) ([]Deal, int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	var scoped []Deal
	if stage == "" {
		scoped = s.deals[tenantID]
	} else {
		scoped = []Deal{}
		for _, deal := range s.deals[tenantID] {
			if string(deal.Stage) == stage {
				scoped = append(scoped, deal)
			}
		}
	}

	items, total := crmhttp.Paginate(scoped, page, limit)
	out := make([]Deal, len(items))
	copy(out, items)

	return out, total, nil
}

// Get returns the tenant's deal with the given id, or ErrNotFound.
func (s *InMemoryStore) Get(tenantID, id string) (Deal, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return findDeal(s.deals[tenantID], id)
}

// Update applies exactly the present fields of patch. A stage change
// re-stamps StageEnteredAt so the stalled-stage timers stay truthful no
// matter which endpoint moved the deal.
func (s *InMemoryStore) Update(tenantID, id string, patch DealPatch) (Deal, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	items := s.deals[tenantID]
	for i := range items {
		if items[i].ID != id {
			continue
		}
		if patch.Name != nil {
			items[i].Name = *patch.Name
		}
		if patch.CompanyID != nil {
			items[i].CompanyID = *patch.CompanyID
		}
		if patch.ContactID != nil {
			items[i].ContactID = *patch.ContactID
		}
		if patch.ValueCents != nil {
			if *patch.ValueCents < 0 {
				return Deal{}, ErrInvalidValue
			}
			items[i].ValueCents = *patch.ValueCents
		}
		if patch.CloseDate != nil {
			if !crmhttp.ValidDate(*patch.CloseDate) {
				return Deal{}, ErrInvalidDate
			}
			items[i].CloseDate = *patch.CloseDate
		}
		if patch.Stage != nil {
			if !ValidStage(*patch.Stage) {
				return Deal{}, ErrInvalidStage
			}
			if DealStage(*patch.Stage) != items[i].Stage {
				items[i].Stage = DealStage(*patch.Stage)
				items[i].StageEnteredAt = time.Now().UTC()
			}
		}
		items[i].UpdatedAt = time.Now().UTC()

		return items[i], nil
	}

	return Deal{}, ErrNotFound
}

// MoveDealStage is the stage-move endpoint's store path: it validates the
// stage, refuses to reopen terminal deals, and stamps StageEnteredAt so the
// deal-risk agent's stalled-stage timers measure from the last move.
func (s *InMemoryStore) MoveDealStage(tenantID, id string, stage DealStage) (Deal, error) {
	if !ValidStage(string(stage)) {
		return Deal{}, ErrInvalidStage
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	items := s.deals[tenantID]
	for i := range items {
		if items[i].ID != id {
			continue
		}
		if items[i].Stage == StageWon || items[i].Stage == StageLost {
			return Deal{}, ErrDealClosed
		}
		if items[i].Stage != stage {
			items[i].Stage = stage
			items[i].StageEnteredAt = time.Now().UTC()
		}
		items[i].UpdatedAt = time.Now().UTC()

		return items[i], nil
	}

	return Deal{}, ErrNotFound
}

// Delete removes the tenant's deal with the given id, or returns
// ErrNotFound.
func (s *InMemoryStore) Delete(tenantID, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	items := s.deals[tenantID]
	for i := range items {
		if items[i].ID == id {
			s.deals[tenantID] = append(items[:i], items[i+1:]...)

			return nil
		}
	}

	return ErrNotFound
}

// SearchScan visits the tenant's deals in insertion order (oldest first)
// under the store lock and returns the first limit rows for which match
// reports true. The search package uses it to reproduce the exact group
// scan the pre-split shared SearchCRM performed — the Store interface's
// List returns newest-first pages, which cannot express that walk.
func (s *InMemoryStore) SearchScan(tenantID string, match func(Deal) bool, limit int) []Deal {
	s.mu.Lock()
	defer s.mu.Unlock()

	out := []Deal{}
	for _, deal := range s.deals[tenantID] {
		if len(out) >= limit {
			break
		}
		if match(deal) {
			out = append(out, deal)
		}
	}

	return out
}

// cursorMaxLimit is the page-size ceiling for the cursor listing; the
// legacy page/limit endpoints keep their own Paginate clamp.
const cursorMaxLimit = 100

// clampCursorLimit bounds a client-supplied page size to [1, cursorMaxLimit].
func clampCursorLimit(limit int) int {
	if limit < 1 {
		return 1
	}
	if limit > cursorMaxLimit {
		return cursorMaxLimit
	}

	return limit
}

// sortedDeals returns the tenant's deals in (created_at DESC, id DESC) -
// the total order the keyset walk needs; the legacy reverse-walk listing
// only orders by insertion time.
func (s *InMemoryStore) sortedDeals(tenantID string) []Deal {
	out := make([]Deal, len(s.deals[tenantID]))
	copy(out, s.deals[tenantID])
	sort.Slice(out, func(i, j int) bool {
		if out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].ID > out[j].ID
		}

		return out[i].CreatedAt.After(out[j].CreatedAt)
	})

	return out
}

// ListDealsCursor serves one keyset page of the tenant's deals, optionally
// filtered by pipeline stage. cursor "" starts the walk; a malformed cursor
// is ErrInvalidCursor so the handler can 422 instead of silently restarting
// the walk.
func (s *InMemoryStore) ListDealsCursor(tenantID, stage, cursor string, limit int) ([]Deal, string, int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	limit = clampCursorLimit(limit)

	var anchorTS time.Time
	var anchorID string
	if cursor != "" {
		ts, id, err := keyset.Decode(cursor)
		if err != nil {
			return nil, "", 0, ErrInvalidCursor
		}
		anchorTS, anchorID = ts, id
	}

	all := s.sortedDeals(tenantID)
	// The total is the stage-filtered row count across the whole walk —
	// stable on every page — while the keyset filter only positions the
	// page inside it.
	matching := 0
	for _, deal := range all {
		if stage != "" && deal.Stage != DealStage(stage) {
			continue
		}
		matching++
	}
	items := []Deal{}
	for _, deal := range all {
		if stage != "" {
			if !ValidStage(stage) {
				return nil, "", 0, ErrInvalidStage
			}
			if deal.Stage != DealStage(stage) {
				continue
			}
		}
		if cursor != "" && !keyset.KeyLess(deal.CreatedAt, deal.ID, anchorTS, anchorID) {
			continue
		}
		items = append(items, deal)
	}
	total := matching
	if len(items) > limit {
		items = items[:limit]
	}

	next := ""
	if len(items) == limit {
		last := items[len(items)-1]
		next = keyset.Encode(last.CreatedAt, last.ID)
	}

	return items, next, total, nil
}

func findDeal(items []Deal, id string) (Deal, error) {
	for _, item := range items {
		if item.ID == id {
			return item, nil
		}
	}

	return Deal{}, ErrNotFound
}
