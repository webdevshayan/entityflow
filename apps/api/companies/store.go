package companies

import (
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/webdevshayan/entityflow/apps/api/internal/ids"
)

// Package companies implements the tenant-scoped company CRM records the
// deals pipeline and the contacts directory hang off (Day-3 CRM flagship).
// Every route reads the verified JWT sub as the tenant id and filters
// storage by it — the same structural scoping the leads package uses.

// Company is the CRM account record. JSON uses snake_case for the API
// envelope, mirroring the leads wire contract.
type Company struct {
	ID        string    `json:"id"`
	TenantID  string    `json:"tenant_id"`
	Name      string    `json:"name"`
	Domain    string    `json:"domain"`
	Industry  string    `json:"industry"`
	Size      string    `json:"size"`
	Notes     string    `json:"notes"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// ErrNotFound is returned when no company matches the id for the given
// tenant. Unknown ids and other tenants' ids return the same error so ids
// stay non-enumerable.
var ErrNotFound = errors.New("company not found")

// ErrTenantFull is returned when a tenant hits maxCompaniesPerTenant.
var ErrTenantFull = errors.New("tenant company limit reached")

// maxCompaniesPerTenant bounds the in-memory footprint of any single tenant
// (security flaw #24, same rationale as the leads quota).
const maxCompaniesPerTenant = 500

// Patch is the update payload. A nil field means "leave untouched"; a
// non-nil one — including an empty string — is applied verbatim, so a PATCH
// can update and also clear optional fields.
type Patch struct {
	Name     *string `json:"name"`
	Domain   *string `json:"domain"`
	Industry *string `json:"industry"`
	Size     *string `json:"size"`
	Notes    *string `json:"notes"`
}

// Store persists companies scoped by tenant. The in-memory implementation
// backs tests and the current deployment; a SQL implementation lands with
// the persistence work behind the same interface.
type Store interface {
	Create(company Company) (Company, error)
	List(tenantID string, page, limit int) (items []Company, total int, err error)
	Get(tenantID, id string) (Company, error)
	Update(tenantID, id string, patch Patch) (Company, error)
	Delete(tenantID, id string) error
	// Search returns newest-first matches across name/domain/industry/notes.
	Search(tenantID, query string) []Company
}

// InMemoryStore is a process-local store guarded by a mutex, keyed by tenant
// with per-tenant insertion order giving a deterministic newest-first list.
type InMemoryStore struct {
	mu       sync.Mutex
	byTenant map[string][]Company
}

// NewInMemoryStore returns an empty, ready-to-use store.
func NewInMemoryStore() *InMemoryStore {
	return &InMemoryStore{byTenant: map[string][]Company{}}
}

// Create stores a new company with a fresh id and timestamps.
func (s *InMemoryStore) Create(company Company) (Company, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if len(s.byTenant[company.TenantID]) >= maxCompaniesPerTenant {
		return Company{}, ErrTenantFull
	}

	now := time.Now().UTC()
	company.ID = ids.New()
	company.CreatedAt = now
	company.UpdatedAt = now
	s.byTenant[company.TenantID] = append(s.byTenant[company.TenantID], company)

	return company, nil
}

// List returns one page of the tenant's companies, newest first, plus the
// total count across all pages. Clamps mirror the leads store so attacker-
// controlled page/limit integers can never slice out of bounds.
func (s *InMemoryStore) List(tenantID string, page, limit int) ([]Company, int, error) {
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

	out := make([]Company, 0, hi-lo)
	for i := total - 1 - lo; i >= total-hi; i-- {
		out = append(out, items[i])
	}

	return out, total, nil
}

// maxListLimit bounds the page size the store will ever slice; the handler
// clamps too, but the store must never trust its caller.
const maxListLimit = 1000

// Get returns the tenant's company with the given id, or ErrNotFound.
func (s *InMemoryStore) Get(tenantID, id string) (Company, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return find(s.byTenant[tenantID], id)
}

// Update applies exactly the present fields of patch — a present empty
// string clears that field — or returns ErrNotFound when no row matches.
func (s *InMemoryStore) Update(tenantID, id string, patch Patch) (Company, error) {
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
		if patch.Domain != nil {
			items[i].Domain = *patch.Domain
		}
		if patch.Industry != nil {
			items[i].Industry = *patch.Industry
		}
		if patch.Size != nil {
			items[i].Size = *patch.Size
		}
		if patch.Notes != nil {
			items[i].Notes = *patch.Notes
		}
		items[i].UpdatedAt = time.Now().UTC()

		return items[i], nil
	}

	return Company{}, ErrNotFound
}

// Delete removes the tenant's company with the given id, or ErrNotFound.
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

// Search returns the tenant's companies whose name, domain, industry or
// notes contain the query as a case-insensitive substring, newest first.
// An empty query matches nothing (the handler decides what an empty query
// means for its response).
func (s *InMemoryStore) Search(tenantID, query string) []Company {
	s.mu.Lock()
	defer s.mu.Unlock()

	return searchLocked(s.byTenant[tenantID], query)
}

func searchLocked(items []Company, query string) []Company {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return nil
	}
	out := []Company{}
	for i := len(items) - 1; i >= 0; i-- {
		c := items[i]
		hay := strings.ToLower(c.Name + "\n" + c.Domain + "\n" + c.Industry + "\n" + c.Notes)
		if strings.Contains(hay, q) {
			out = append(out, c)
		}
	}

	return out
}

func find(items []Company, id string) (Company, error) {
	for _, company := range items {
		if company.ID == id {
			return company, nil
		}
	}

	return Company{}, ErrNotFound
}
