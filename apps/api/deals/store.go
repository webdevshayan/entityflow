// Package deals implements the tenant-scoped sales pipeline: deals with
// explicit stages (kanban board), stage-entry timestamps for the stall
// timers the agent layer uses, and value kept in integer cents so no float
// money ever reaches the wire.
package deals

import (
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/webdevshayan/entityflow/apps/api/internal/ids"
)

// Stage is one pipeline column. The stage list is deliberately short and
// closed — the kanban UI and the deal-risk agent both depend on it.
type Stage string

// Deal stage values; Stages below is the canonical pipeline order.
const (
	StageNew         Stage = "new"
	StageQualified   Stage = "qualified"
	StageProposal    Stage = "proposal"
	StageNegotiation Stage = "negotiation"
	StageWon         Stage = "won"
	StageLost        Stage = "lost"
)

// Stages is the closed stage list in pipeline order.
var Stages = []Stage{StageNew, StageQualified, StageProposal, StageNegotiation, StageWon, StageLost}

// ValidStage reports whether s is one of the closed stage list values.
func ValidStage(s string) bool {
	for _, stage := range Stages {
		if string(stage) == s {
			return true
		}
	}

	return false
}

// Deal is one pipeline card. JSON uses snake_case for the API envelope.
type Deal struct {
	ID             string    `json:"id"`
	TenantID       string    `json:"tenant_id"`
	Title          string    `json:"title"`
	CompanyID      string    `json:"company_id"`
	ContactID      string    `json:"contact_id"`
	ValueCents     int64     `json:"value_cents"`
	Currency       string    `json:"currency"`
	Stage          string    `json:"stage"`
	StageEnteredAt time.Time `json:"stage_entered_at"`
	Notes          string    `json:"notes"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
}

// ErrNotFound is returned when no deal matches the id for the given tenant.
var ErrNotFound = errors.New("deal not found")

// ErrTenantFull is returned when a tenant hits maxDealsPerTenant.
var ErrTenantFull = errors.New("tenant deal limit reached")

// ErrInvalidStage is returned for a stage value outside the closed list.
var ErrInvalidStage = errors.New("invalid stage")

const (
	maxDealsPerTenant = 1000
	maxListLimit      = 1000
)

// Patch is the update payload; nil means untouched. Stage transitions go
// through the same patch — the store stamps StageEnteredAt on change.
type Patch struct {
	Title      *string `json:"title"`
	CompanyID  *string `json:"company_id"`
	ContactID  *string `json:"contact_id"`
	ValueCents *int64  `json:"value_cents"`
	Currency   *string `json:"currency"`
	Stage      *string `json:"stage"`
	Notes      *string `json:"notes"`
}

// Store persists deals scoped by tenant.
type Store interface {
	Create(deal Deal) (Deal, error)
	List(tenantID string, page, limit int) (items []Deal, total int, err error)
	Get(tenantID, id string) (Deal, error)
	Update(tenantID, id string, patch Patch) (Deal, error)
	Delete(tenantID, id string) error
	// Search returns newest-first matches across title/notes.
	Search(tenantID, query string) []Deal
	// ListAll returns every deal of the tenant, newest first, no paging —
	// the kanban board and the agent layer both need the full board.
	ListAll(tenantID string) []Deal
}

// InMemoryStore is a process-local store guarded by a mutex, keyed by tenant
// with per-tenant insertion order giving a deterministic newest-first list.
type InMemoryStore struct {
	mu       sync.Mutex
	byTenant map[string][]Deal
}

// NewInMemoryStore returns an empty, ready-to-use store.
func NewInMemoryStore() *InMemoryStore {
	return &InMemoryStore{byTenant: map[string][]Deal{}}
}

// Create stores a new deal with a fresh id, timestamps, and a defaulted
// stage ("new") whose entry time is now.
func (s *InMemoryStore) Create(deal Deal) (Deal, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if len(s.byTenant[deal.TenantID]) >= maxDealsPerTenant {
		return Deal{}, ErrTenantFull
	}

	now := time.Now().UTC()
	deal.ID = ids.New()
	deal.CreatedAt = now
	deal.UpdatedAt = now
	deal.StageEnteredAt = now
	if deal.Stage == "" {
		deal.Stage = string(StageNew)
	}
	if !ValidStage(deal.Stage) {
		return Deal{}, ErrInvalidStage
	}
	if deal.Currency == "" {
		deal.Currency = "USD"
	}
	s.byTenant[deal.TenantID] = append(s.byTenant[deal.TenantID], deal)

	return deal, nil
}

// List returns one page of the tenant's deals, newest first, plus the total.
func (s *InMemoryStore) List(tenantID string, page, limit int) ([]Deal, int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	items := s.byTenant[tenantID]
	total := len(items)

	if limit < 1 {
		limit = 1
	}
	if limit > maxListLimit {
		limit = maxListLimit
	}
	if page < 1 {
		page = 1
	}
	if page > total/limit+2 {
		page = total/limit + 2
	}

	lo := (page - 1) * limit
	if lo > total {
		lo = total
	}
	hi := lo + limit
	if hi > total {
		hi = total
	}

	out := make([]Deal, 0, hi-lo)
	for i := total - 1 - lo; i >= total-hi; i-- {
		out = append(out, items[i])
	}

	return out, total, nil
}

// Get returns the tenant's deal with the given id, or ErrNotFound.
func (s *InMemoryStore) Get(tenantID, id string) (Deal, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return find(s.byTenant[tenantID], id)
}

// Update applies exactly the present fields of patch. A stage change to a
// value inside the closed list re-stamps StageEnteredAt (the stall timers
// read it); a change to a value outside the list is ErrInvalidStage — the
// pipeline columns are closed, typos never silently create stages.
func (s *InMemoryStore) Update(tenantID, id string, patch Patch) (Deal, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	items := s.byTenant[tenantID]
	for i := range items {
		if items[i].ID != id {
			continue
		}
		if patch.Stage != nil {
			if !ValidStage(*patch.Stage) {
				return Deal{}, ErrInvalidStage
			}
		}
		if patch.Title != nil {
			items[i].Title = *patch.Title
		}
		if patch.CompanyID != nil {
			items[i].CompanyID = *patch.CompanyID
		}
		if patch.ContactID != nil {
			items[i].ContactID = *patch.ContactID
		}
		if patch.ValueCents != nil {
			items[i].ValueCents = *patch.ValueCents
		}
		if patch.Currency != nil {
			items[i].Currency = *patch.Currency
		}
		if patch.Notes != nil {
			items[i].Notes = *patch.Notes
		}
		if patch.Stage != nil && *patch.Stage != items[i].Stage {
			items[i].Stage = *patch.Stage
			items[i].StageEnteredAt = time.Now().UTC()
		}
		items[i].UpdatedAt = time.Now().UTC()

		return items[i], nil
	}

	return Deal{}, ErrNotFound
}

// Delete removes the tenant's deal by id, or ErrNotFound.
func (s *InMemoryStore) Delete(tenantID, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	items := s.byTenant[tenantID]
	for i := range items {
		if items[i].ID == id {
			s.byTenant[tenantID] = append(items[:i], items[i+1:]...)

			return nil
		}
	}

	return ErrNotFound
}

// Search returns newest-first matches across title/notes.
func (s *InMemoryStore) Search(tenantID, query string) []Deal {
	s.mu.Lock()
	defer s.mu.Unlock()

	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return nil
	}
	items := s.byTenant[tenantID]
	out := []Deal{}
	for i := len(items) - 1; i >= 0; i-- {
		d := items[i]
		hay := strings.ToLower(d.Title + "\n" + d.Notes)
		if strings.Contains(hay, q) {
			out = append(out, d)
		}
	}

	return out
}

// ListAll returns every deal of the tenant, newest first.
func (s *InMemoryStore) ListAll(tenantID string) []Deal {
	s.mu.Lock()
	defer s.mu.Unlock()

	items := s.byTenant[tenantID]
	out := make([]Deal, 0, len(items))
	for i := len(items) - 1; i >= 0; i-- {
		out = append(out, items[i])
	}

	return out
}

func find(items []Deal, id string) (Deal, error) {
	for _, deal := range items {
		if deal.ID == id {
			return deal, nil
		}
	}

	return Deal{}, ErrNotFound
}
