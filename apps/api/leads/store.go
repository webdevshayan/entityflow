// Package leads implements the tenant-scoped lead CRUD that CSV import (#6),
// entity resolution (#8), and the dashboard (#5) build on. Every route reads
// the verified JWT sub as the tenant id and filters storage by it.
package leads

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"sync"
	"time"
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

// ErrNotFound is returned when no lead matches the id for the given tenant.
// Unknown ids and other tenants' ids return the same error so ids stay
// non-enumerable.
var ErrNotFound = errors.New("lead not found")

// Store persists leads. Every method scopes by tenantID through the one
// lookup path its implementation shares. The Postgres implementation
// (parameterized `WHERE tenant_id = $1` only) lands with the persistence
// work; tests and the current deployment use the in-memory one.
type Store interface {
	Create(lead Lead) (Lead, error)
	List(tenantID string, page, limit int) (items []Lead, total int, err error)
	Get(tenantID, id string) (Lead, error)
	Update(tenantID, id string, changes Lead) (Lead, error)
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

// Create stores a new lead with a fresh id and timestamps.
func (s *InMemoryStore) Create(lead Lead) (Lead, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	now := time.Now().UTC()
	lead.ID = newID()
	lead.CreatedAt = now
	lead.UpdatedAt = now
	s.byTenant[lead.TenantID] = append(s.byTenant[lead.TenantID], lead)

	return lead, nil
}

// List returns one page of the tenant's leads, newest first, plus the total
// count across all pages.
func (s *InMemoryStore) List(tenantID string, page, limit int) ([]Lead, int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	tenantLeads := s.byTenant[tenantID]
	total := len(tenantLeads)

	newestFirst := make([]Lead, 0, total)
	for i := total - 1; i >= 0; i-- {
		newestFirst = append(newestFirst, tenantLeads[i])
	}

	lo := (page - 1) * limit
	if lo > total {
		lo = total
	}
	hi := lo + limit
	if hi > total {
		hi = total
	}

	return newestFirst[lo:hi], total, nil
}

// Get returns the tenant's lead with the given id, or ErrNotFound.
func (s *InMemoryStore) Get(tenantID, id string) (Lead, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return findLead(s.byTenant[tenantID], id)
}

// Update merges the non-empty fields of changes into the tenant's lead with
// the given id, or returns ErrNotFound.
func (s *InMemoryStore) Update(tenantID, id string, changes Lead) (Lead, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	items := s.byTenant[tenantID]
	for i := range items {
		if items[i].ID != id {
			continue
		}
		applyChanges(&items[i], changes)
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

// applyChanges merges only the fields the caller set (non-empty strings);
// unmentioned fields stay untouched.
func applyChanges(lead *Lead, changes Lead) {
	if changes.Name != "" {
		lead.Name = changes.Name
	}
	if changes.Company != "" {
		lead.Company = changes.Company
	}
	if changes.Email != "" {
		lead.Email = changes.Email
	}
	if changes.Notes != "" {
		lead.Notes = changes.Notes
	}
}

// newID returns a random 128-bit hex id (no UUID dependency needed).
func newID() string {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		panic(err) // crypto/rand failure is unrecoverable for identity
	}

	return hex.EncodeToString(buf)
}
