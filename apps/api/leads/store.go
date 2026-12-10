// Package leads implements the tenant-scoped lead CRUD that CSV import (#6),
// entity resolution (#8), and the dashboard (#5) build on. Every route reads
// the verified JWT sub as the tenant id and filters storage by it.
package leads

import (
	"errors"
	"sort"
	"sync"
	"time"

	"github.com/webdevshayan/entityflow/apps/api/internal/cursor"
	"github.com/webdevshayan/entityflow/apps/api/internal/ids"
)

// Lead is the CRM record every later feature reads and writes. JSON uses
// snake_case for the API envelope.
type Lead struct {
	ID        string    `json:"id"`
	TenantID  string    `json:"tenant_id"`
	Name      string    `json:"name"`
	Company   string    `json:"company"`
	Email     string    `json:"email"`
	Notes     string    `json:"notes"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// ErrMixedTenantBatch is returned when a CreateBatch carries rows with
// different tenant ids: the atomic import contract is one tenant per batch.
var ErrMixedTenantBatch = errors.New("create batch spans multiple tenants")

// ErrNotFound is returned when no lead matches the id for the given tenant.
// Unknown ids and other tenants' ids return the same error so ids stay
// non-enumerable.
var ErrNotFound = errors.New("lead not found")

// ErrTenantFull is returned when a tenant hits maxLeadsPerTenant. The handler
// maps it to a 409 so the client can stop or clean up (security flaw #24).
var ErrTenantFull = errors.New("tenant lead limit reached")

// ErrInvalidCursor is returned by ListCursor for a malformed cursor token —
// the handler answers 422 instead of silently restarting the walk.
var ErrInvalidCursor = errors.New("invalid cursor")

// EncodeCursor serializes one anchor point (created_at, id) into the
// opaque wire token; see docs/api-pagination.md for the contract.
func EncodeCursor(createdAt time.Time, id string) string {
	return cursor.Encode(createdAt, id)
}

// DecodeCursor parses an opaque wire token back to its anchor point; a
// malformed token is an error so callers answer 422, never a silent
// restart of the walk.
func DecodeCursor(token string) (time.Time, string, error) {
	return cursor.Decode(token)
}

func cursorKeyLess(ts time.Time, id string, anchorTS time.Time, anchorID string) bool {
	return cursor.KeyLess(ts, id, anchorTS, anchorID)
}

// maxLeadsPerTenant bounds the in-memory footprint of any single tenant so
// one account cannot exhaust the shared process (security flaw #24).
const maxLeadsPerTenant = 1000

// maxListLimit bounds the page size List serves regardless of caller, so
// the (page-1)*limit offset product stays inside int range after the page
// clamp below.
const maxListLimit = 1000

// LeadPatch is the update payload. A nil field means "leave untouched"; a
// non-nil one — including an empty string — is applied verbatim, so a PATCH
// can update and also clear optional fields. The pointer-per-field shape is
// what separates "absent" from "empty" on the wire.
type LeadPatch struct {
	Name    *string `json:"name"`
	Company *string `json:"company"`
	Email   *string `json:"email"`
	Notes   *string `json:"notes"`
}

// Store persists leads. Every method scopes by tenantID through the one
// lookup path its implementation shares. The libSQL implementation is
// SQLStore in sqlstore.go (parameterized `WHERE tenant_id = ?` only);
// tests and token-less local development use the in-memory one.
type Store interface {
	Create(lead Lead) (Lead, error)
	// CreateBatch persists every lead atomically: either all rows land or
	// none do (issue #39 fold-in). The CSV import uses it so a store-level
	// failure mid-import can never leave a partial import behind. Ids and
	// timestamps are minted server side like Create; the returned slice
	// mirrors the input order. Every row must carry the same tenant id (the
	// import is one tenant per request); a batch that would break the
	// per-tenant quota fails with ErrTenantFull and writes nothing.
	CreateBatch(batch []Lead) ([]Lead, error)
	List(tenantID string, page, limit int) (items []Lead, total int, err error)

	// ListCursor is the keyset (created_at DESC, id DESC) variant the
	// search lead-scan walks: unlike the offset page it stays correct when
	// rows are inserted mid-walk (issue #64). Returns the page, the opaque
	// next cursor ("" when done) and the tenant's total.
	ListCursor(tenantID, cursor string, limit int) (items []Lead, next string, total int, err error)
	Get(tenantID, id string) (Lead, error)
	Update(tenantID, id string, patch LeadPatch) (Lead, error)
	Delete(tenantID, id string) error
}

// InMemoryStore is a process-local store guarded by a mutex, keyed by tenant
// so the tenant scope is structural rather than a remembered WHERE clause.
// Per-tenant insertion order gives a deterministic newest-first listing.
// Data is lost on restart — acceptable until the Postgres store lands.
type InMemoryStore struct {
	mu       sync.Mutex
	byTenant map[string][]Lead
}

// NewInMemoryStore returns an empty, ready-to-use store.
func NewInMemoryStore() *InMemoryStore {
	return &InMemoryStore{byTenant: map[string][]Lead{}}
}

// Create stores a new lead with a fresh id and timestamps. The per-tenant
// quota keeps the process memory bounded (#24).
func (s *InMemoryStore) Create(lead Lead) (Lead, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if len(s.byTenant[lead.TenantID]) >= maxLeadsPerTenant {
		return Lead{}, ErrTenantFull
	}

	now := time.Now().UTC()
	lead.ID = ids.New()
	lead.CreatedAt = now
	lead.UpdatedAt = now
	s.byTenant[lead.TenantID] = append(s.byTenant[lead.TenantID], lead)

	return lead, nil
}

// CreateBatch persists every lead atomically (issue #39 fold-in): the quota
// check covers the whole batch up front and the append happens under one
// mutex hold, so a batch that overflows the tenant quota fails with
// ErrTenantFull and leaves the store untouched. Ids and timestamps are
// minted like Create; the returned slice mirrors the input order.
func (s *InMemoryStore) CreateBatch(batch []Lead) ([]Lead, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if len(batch) == 0 {
		return []Lead{}, nil
	}

	tenant := batch[0].TenantID
	for _, lead := range batch {
		if lead.TenantID != tenant {
			return nil, ErrMixedTenantBatch
		}
	}
	if len(s.byTenant[tenant])+len(batch) > maxLeadsPerTenant {
		return nil, ErrTenantFull
	}

	now := time.Now().UTC()
	persisted := make([]Lead, 0, len(batch))
	for _, lead := range batch {
		lead.ID = ids.New()
		lead.CreatedAt = now
		lead.UpdatedAt = now
		s.byTenant[tenant] = append(s.byTenant[tenant], lead)
		persisted = append(persisted, lead)
	}

	return persisted, nil
}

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

// sortedNewestFirst returns the tenant's leads in (created_at DESC, id DESC)
// total order - the keyset walk's ordering.
func (s *InMemoryStore) sortedNewestFirst(tenantID string) []Lead {
	out := make([]Lead, len(s.byTenant[tenantID]))
	copy(out, s.byTenant[tenantID])
	sort.Slice(out, func(i, j int) bool {
		if out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].ID > out[j].ID
		}

		return out[i].CreatedAt.After(out[j].CreatedAt)
	})

	return out
}

// ListCursor serves one keyset page of the tenant's leads, newest first.
// cursor "" starts the walk; a malformed cursor is ErrInvalidCursor.
func (s *InMemoryStore) ListCursor(tenantID, cursor string, limit int) ([]Lead, string, int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	limit = clampCursorLimit(limit)

	var anchorTS time.Time
	var anchorID string
	if cursor != "" {
		ts, id, err := DecodeCursor(cursor)
		if err != nil {
			return nil, "", 0, ErrInvalidCursor
		}
		anchorTS, anchorID = ts, id
	}

	all := s.sortedNewestFirst(tenantID)
	total := len(all) // the walk's full row count, stable on every page
	items := []Lead{}
	for _, lead := range all {
		if cursor != "" && !cursorKeyLess(lead.CreatedAt, lead.ID, anchorTS, anchorID) {
			continue
		}
		items = append(items, lead)
	}
	if len(items) > limit {
		items = items[:limit]
	}

	next := ""
	if len(items) == limit {
		last := items[len(items)-1]
		next = EncodeCursor(last.CreatedAt, last.ID)
	}

	return items, next, total, nil
}

// List returns one page of the tenant's leads, newest first, plus the total
// count across all pages. Only the requested page is materialized — walking
// the whole collection per request would be O(total) memory (#24).
// cursorMaxLimit bounds one keyset page.
func (s *InMemoryStore) List(tenantID string, page, limit int) ([]Lead, int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	tenantLeads := s.byTenant[tenantID]
	total := len(tenantLeads)

	// Defensive clamps: handlers clamp too, but the store must never slice
	// out of bounds no matter who calls it. page and limit are attacker-
	// controlled integers; without caps their product overflows int and
	// wraps negative, which sent the newest-first loop indexing far past
	// the slice (a handler panic on GET /api/leads?page=500000000000000000).
	if limit < 1 {
		limit = 1
	}
	if limit > maxListLimit {
		limit = maxListLimit
	}
	if page < 1 {
		page = 1
	}
	// Any page beyond what total/limit can index is equivalent to "past
	// the end"; clamping there also keeps the offset product inside int
	// range no matter how large page and limit arrive.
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

	// Newest first: source indices run from total-1-lo down to total-hi.
	items := make([]Lead, 0, hi-lo)
	for i := total - 1 - lo; i >= total-hi; i-- {
		items = append(items, tenantLeads[i])
	}

	return items, total, nil
}

// Get returns the tenant's lead with the given id, or ErrNotFound.
func (s *InMemoryStore) Get(tenantID, id string) (Lead, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return findLead(s.byTenant[tenantID], id)
}

// Update applies exactly the present fields of patch to the tenant's lead
// with the given id — a present empty string clears that field — or returns
// ErrNotFound when no row matches (foreign ids are invisible by the same
// tenant scoping as every other method).
func (s *InMemoryStore) Update(tenantID, id string, patch LeadPatch) (Lead, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	items := s.byTenant[tenantID]
	for i := range items {
		if items[i].ID != id {
			continue
		}
		if patch.Name != nil {
			items[i].Name = *patch.Name
		}
		if patch.Company != nil {
			items[i].Company = *patch.Company
		}
		if patch.Email != nil {
			items[i].Email = *patch.Email
		}
		if patch.Notes != nil {
			items[i].Notes = *patch.Notes
		}
		items[i].UpdatedAt = time.Now().UTC()

		return items[i], nil
	}

	return Lead{}, ErrNotFound
}

// Delete removes the tenant's lead with the given id, or returns ErrNotFound.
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

// findLead is the shared repository helper every single-row query goes
// through, so a tenant-scoped lookup can never forget the id match.
func findLead(items []Lead, id string) (Lead, error) {
	for _, lead := range items {
		if lead.ID == id {
			return lead, nil
		}
	}

	return Lead{}, ErrNotFound
}
