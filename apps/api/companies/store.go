package companies

import (
	"sync"
	"time"

	"github.com/webdevshayan/entityflow/apps/api/internal/crmhttp"
	"github.com/webdevshayan/entityflow/apps/api/internal/ids"
)

// Company is a CRM account record. LeadID, when set, records the lead the
// company was promoted from, keeping the CRM linked to the leads data model.
type Company struct {
	ID        string    `json:"id"`
	TenantID  string    `json:"tenant_id"`
	Name      string    `json:"name"`
	Domain    string    `json:"domain"`
	Industry  string    `json:"industry"`
	Notes     string    `json:"notes"`
	LeadID    string    `json:"lead_id,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// CompanyPatch is the update payload for companies. A nil field means
// "leave untouched"; a non-nil one — including an empty string — is applied
// verbatim, so a PATCH can update and also clear optional fields.
type CompanyPatch struct {
	Name     *string `json:"name"`
	Domain   *string `json:"domain"`
	Industry *string `json:"industry"`
	Notes    *string `json:"notes"`
}

// Sentinel store errors, shared with the other CRM entity families through
// internal/crmhttp so unknown ids stay non-enumerable everywhere.
var (
	ErrNotFound   = crmhttp.ErrNotFound
	ErrTenantFull = crmhttp.ErrTenantFull
)

// maxCompaniesPerTenant bounds the in-memory footprint of any single
// tenant, mirroring maxLeadsPerTenant (security flaw #24).
const maxCompaniesPerTenant = 1000

// Store persists the tenant's companies. Every method scopes by tenantID so
// the tenant scope is structural rather than a remembered WHERE clause. The
// Postgres implementation lands with the persistence work; tests and the
// current deployment use the in-memory one.
type Store interface {
	Create(company Company) (Company, error)
	List(tenantID string, page, limit int) ([]Company, int, error)
	Get(tenantID, id string) (Company, error)
	Update(tenantID, id string, patch CompanyPatch) (Company, error)
	Delete(tenantID, id string) error
}

// InMemoryStore is a process-local store guarded by its own mutex, keyed by
// tenant so the tenant scope is structural. Insertion order per collection
// gives deterministic newest-first listings. Data is lost on restart —
// acceptable until the Postgres store lands.
type InMemoryStore struct {
	mu        sync.Mutex
	companies map[string][]Company
}

// NewInMemoryStore returns an empty, ready-to-use store.
func NewInMemoryStore() *InMemoryStore {
	return &InMemoryStore{
		companies: map[string][]Company{},
	}
}

// Create stores a new company with a fresh id and timestamps. The
// per-tenant quota keeps the process memory bounded (#24).
func (s *InMemoryStore) Create(company Company) (Company, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if len(s.companies[company.TenantID]) >= maxCompaniesPerTenant {
		return Company{}, ErrTenantFull
	}

	now := time.Now().UTC()
	company.ID = ids.New()
	company.CreatedAt = now
	company.UpdatedAt = now
	s.companies[company.TenantID] = append(s.companies[company.TenantID], company)

	return company, nil
}

// List returns one page of the tenant's companies, newest first, plus the
// total count across all pages.
func (s *InMemoryStore) List(tenantID string, page, limit int) ([]Company, int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	items, total := crmhttp.Paginate(s.companies[tenantID], page, limit)
	out := make([]Company, len(items))
	copy(out, items)

	return out, total, nil
}

// Get returns the tenant's company with the given id, or ErrNotFound.
func (s *InMemoryStore) Get(tenantID, id string) (Company, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return findCompany(s.companies[tenantID], id)
}

// Update applies exactly the present fields of patch.
func (s *InMemoryStore) Update(tenantID, id string, patch CompanyPatch) (Company, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	items := s.companies[tenantID]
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
		if patch.Notes != nil {
			items[i].Notes = *patch.Notes
		}
		items[i].UpdatedAt = time.Now().UTC()

		return items[i], nil
	}

	return Company{}, ErrNotFound
}

// Delete removes the tenant's company with the given id, or returns
// ErrNotFound.
func (s *InMemoryStore) Delete(tenantID, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	items := s.companies[tenantID]
	for i := range items {
		if items[i].ID == id {
			s.companies[tenantID] = append(items[:i], items[i+1:]...)

			return nil
		}
	}

	return ErrNotFound
}

// SearchScan visits the tenant's companies in insertion order (oldest
// first) under the store lock and returns the first limit rows for which
// match reports true. The search package uses it to reproduce the exact
// group scan the pre-split shared SearchCRM performed — the Store
// interface's List returns newest-first pages, which cannot express that
// walk.
func (s *InMemoryStore) SearchScan(tenantID string, match func(Company) bool, limit int) []Company {
	s.mu.Lock()
	defer s.mu.Unlock()

	out := []Company{}
	for _, company := range s.companies[tenantID] {
		if len(out) >= limit {
			break
		}
		if match(company) {
			out = append(out, company)
		}
	}

	return out
}

func findCompany(items []Company, id string) (Company, error) {
	for _, item := range items {
		if item.ID == id {
			return item, nil
		}
	}

	return Company{}, ErrNotFound
}
