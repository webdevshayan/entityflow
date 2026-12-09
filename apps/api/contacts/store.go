package contacts

import (
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/webdevshayan/entityflow/apps/api/internal/ids"
)

// Package contacts implements the tenant-scoped contact CRM records that
// link to companies and deals (Day-3 CRM flagship). Every route reads the
// verified JWT sub as the tenant id and filters storage by it.

// Contact is the person record inside a company account.
type Contact struct {
	ID        string    `json:"id"`
	TenantID  string    `json:"tenant_id"`
	Name      string    `json:"name"`
	Email     string    `json:"email"`
	Title     string    `json:"title"`
	CompanyID string    `json:"company_id"`
	Notes     string    `json:"notes"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// ErrNotFound is returned when no contact matches the id for the given
// tenant; unknown and foreign ids are indistinguishable by design.
var ErrNotFound = errors.New("contact not found")

// ErrTenantFull is returned when a tenant hits maxContactsPerTenant.
var ErrTenantFull = errors.New("tenant contact limit reached")

const (
	maxContactsPerTenant = 1000
	maxListLimit         = 1000
)

// Patch is the update payload; nil means untouched, non-nil applies verbatim.
type Patch struct {
	Name      *string `json:"name"`
	Email     *string `json:"email"`
	Title     *string `json:"title"`
	CompanyID *string `json:"company_id"`
	Notes     *string `json:"notes"`
}

// Store persists contacts scoped by tenant.
type Store interface {
	Create(contact Contact) (Contact, error)
	List(tenantID string, page, limit int) (items []Contact, total int, err error)
	Get(tenantID, id string) (Contact, error)
	Update(tenantID, id string, patch Patch) (Contact, error)
	Delete(tenantID, id string) error
	// Search returns newest-first matches across name/email/title/notes.
	Search(tenantID, query string) []Contact
	// ListByCompany returns the tenant's contacts attached to one company,
	// newest first. Empty query semantics do not apply here: an empty
	// company id returns nil.
	ListByCompany(tenantID, companyID string) []Contact
}

// InMemoryStore is a process-local store guarded by a mutex, keyed by tenant
// with per-tenant insertion order giving a deterministic newest-first list.
type InMemoryStore struct {
	mu       sync.Mutex
	byTenant map[string][]Contact
}

// NewInMemoryStore returns an empty, ready-to-use store.
func NewInMemoryStore() *InMemoryStore {
	return &InMemoryStore{byTenant: map[string][]Contact{}}
}

// Create stores a new contact with a fresh id and timestamps.
func (s *InMemoryStore) Create(contact Contact) (Contact, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if len(s.byTenant[contact.TenantID]) >= maxContactsPerTenant {
		return Contact{}, ErrTenantFull
	}

	now := time.Now().UTC()
	contact.ID = ids.New()
	contact.CreatedAt = now
	contact.UpdatedAt = now
	s.byTenant[contact.TenantID] = append(s.byTenant[contact.TenantID], contact)

	return contact, nil
}

// List returns one page of the tenant's contacts, newest first, plus the
// total count. Clamps mirror the leads/companies stores.
func (s *InMemoryStore) List(tenantID string, page, limit int) ([]Contact, int, error) {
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

	out := make([]Contact, 0, hi-lo)
	for i := total - 1 - lo; i >= total-hi; i-- {
		out = append(out, items[i])
	}

	return out, total, nil
}

// Get returns the tenant's contact with the given id, or ErrNotFound.
func (s *InMemoryStore) Get(tenantID, id string) (Contact, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return find(s.byTenant[tenantID], id)
}

// Update applies exactly the present fields of patch, or ErrNotFound.
func (s *InMemoryStore) Update(tenantID, id string, patch Patch) (Contact, error) {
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
		if patch.Email != nil {
			items[i].Email = *patch.Email
		}
		if patch.Title != nil {
			items[i].Title = *patch.Title
		}
		if patch.CompanyID != nil {
			items[i].CompanyID = *patch.CompanyID
		}
		if patch.Notes != nil {
			items[i].Notes = *patch.Notes
		}
		items[i].UpdatedAt = time.Now().UTC()

		return items[i], nil
	}

	return Contact{}, ErrNotFound
}

// Delete removes the tenant's contact by id, or ErrNotFound.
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

// Search returns newest-first matches across name/email/title/notes.
func (s *InMemoryStore) Search(tenantID, query string) []Contact {
	s.mu.Lock()
	defer s.mu.Unlock()

	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return nil
	}
	items := s.byTenant[tenantID]
	out := []Contact{}
	for i := len(items) - 1; i >= 0; i-- {
		c := items[i]
		hay := strings.ToLower(c.Name + "\n" + c.Email + "\n" + c.Title + "\n" + c.Notes)
		if strings.Contains(hay, q) {
			out = append(out, c)
		}
	}

	return out
}

// ListByCompany returns the tenant's contacts attached to one company.
func (s *InMemoryStore) ListByCompany(tenantID, companyID string) []Contact {
	s.mu.Lock()
	defer s.mu.Unlock()

	if companyID == "" {
		return nil
	}
	items := s.byTenant[tenantID]
	out := []Contact{}
	for i := len(items) - 1; i >= 0; i-- {
		if items[i].CompanyID == companyID {
			out = append(out, items[i])
		}
	}

	return out
}

func find(items []Contact, id string) (Contact, error) {
	for _, contact := range items {
		if contact.ID == id {
			return contact, nil
		}
	}

	return Contact{}, ErrNotFound
}
