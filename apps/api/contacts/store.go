package contacts

import (
	"sync"
	"time"

	"github.com/webdevshayan/entityflow/apps/api/internal/crmhttp"
	"github.com/webdevshayan/entityflow/apps/api/internal/ids"
)

// Contact is a person record, optionally tied to a company and to the lead
// row it was promoted from.
type Contact struct {
	ID        string    `json:"id"`
	TenantID  string    `json:"tenant_id"`
	Name      string    `json:"name"`
	Email     string    `json:"email"`
	Phone     string    `json:"phone"`
	Title     string    `json:"title"`
	CompanyID string    `json:"company_id,omitempty"`
	LeadID    string    `json:"lead_id,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// ContactPatch is the update payload for contacts. A nil field means
// "leave untouched"; a non-nil one — including an empty string — is applied
// verbatim, so a PATCH can update and also clear optional fields.
type ContactPatch struct {
	Name      *string `json:"name"`
	Email     *string `json:"email"`
	Phone     *string `json:"phone"`
	Title     *string `json:"title"`
	CompanyID *string `json:"company_id"`
}

// Sentinel store errors, shared with the other CRM entity families through
// internal/crmhttp so unknown ids stay non-enumerable everywhere.
var (
	ErrNotFound   = crmhttp.ErrNotFound
	ErrTenantFull = crmhttp.ErrTenantFull
)

// maxContactsPerTenant bounds the in-memory footprint of any single
// tenant, mirroring maxLeadsPerTenant (security flaw #24).
const maxContactsPerTenant = 2000

// Store persists the tenant's contacts. Every method scopes by tenantID so
// the tenant scope is structural rather than a remembered WHERE clause. The
// Postgres implementation lands with the persistence work; tests and the
// current deployment use the in-memory one.
type Store interface {
	Create(contact Contact) (Contact, error)
	// List returns one page of the tenant's contacts, newest first,
	// optionally narrowed to one company. companyID filters by stored value
	// only — no cross-store existence check (the company may live in a
	// different write path or be deleted later; the link is an opaque id).
	List(tenantID string, page, limit int, companyID string) ([]Contact, int, error)
	Get(tenantID, id string) (Contact, error)
	Update(tenantID, id string, patch ContactPatch) (Contact, error)
	Delete(tenantID, id string) error
}

// InMemoryStore is a process-local store guarded by its own mutex, keyed by
// tenant so the tenant scope is structural. Insertion order per collection
// gives deterministic newest-first listings. Data is lost on restart —
// acceptable until the Postgres store lands.
type InMemoryStore struct {
	mu       sync.Mutex
	contacts map[string][]Contact
}

// NewInMemoryStore returns an empty, ready-to-use store.
func NewInMemoryStore() *InMemoryStore {
	return &InMemoryStore{
		contacts: map[string][]Contact{},
	}
}

// Create stores a new contact with a fresh id and timestamps. The
// per-tenant quota keeps the process memory bounded (#24).
func (s *InMemoryStore) Create(contact Contact) (Contact, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if len(s.contacts[contact.TenantID]) >= maxContactsPerTenant {
		return Contact{}, ErrTenantFull
	}

	now := time.Now().UTC()
	contact.ID = ids.New()
	contact.CreatedAt = now
	contact.UpdatedAt = now
	s.contacts[contact.TenantID] = append(s.contacts[contact.TenantID], contact)

	return contact, nil
}

// List returns one page of the tenant's contacts, newest first,
// optionally narrowed to one company (?company_id= filter).
func (s *InMemoryStore) List(tenantID string, page, limit int, companyID string) ([]Contact, int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	var scoped []Contact
	if companyID == "" {
		scoped = s.contacts[tenantID]
	} else {
		scoped = []Contact{}
		for _, contact := range s.contacts[tenantID] {
			if contact.CompanyID == companyID {
				scoped = append(scoped, contact)
			}
		}
	}

	items, total := crmhttp.Paginate(scoped, page, limit)
	out := make([]Contact, len(items))
	copy(out, items)

	return out, total, nil
}

// Get returns the tenant's contact with the given id, or ErrNotFound.
func (s *InMemoryStore) Get(tenantID, id string) (Contact, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return findContact(s.contacts[tenantID], id)
}

// Update applies exactly the present fields of patch.
func (s *InMemoryStore) Update(tenantID, id string, patch ContactPatch) (Contact, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	items := s.contacts[tenantID]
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
		if patch.Phone != nil {
			items[i].Phone = *patch.Phone
		}
		if patch.Title != nil {
			items[i].Title = *patch.Title
		}
		if patch.CompanyID != nil {
			items[i].CompanyID = *patch.CompanyID
		}
		items[i].UpdatedAt = time.Now().UTC()

		return items[i], nil
	}

	return Contact{}, ErrNotFound
}

// Delete removes the tenant's contact with the given id, or returns
// ErrNotFound.
func (s *InMemoryStore) Delete(tenantID, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	items := s.contacts[tenantID]
	for i := range items {
		if items[i].ID == id {
			s.contacts[tenantID] = append(items[:i], items[i+1:]...)

			return nil
		}
	}

	return ErrNotFound
}

// SearchScan visits the tenant's contacts in insertion order (oldest
// first) under the store lock and returns the first limit rows for which
// match reports true. The search package uses it to reproduce the exact
// group scan the pre-split shared SearchCRM performed — the Store
// interface's List returns newest-first pages, which cannot express that
// walk.
func (s *InMemoryStore) SearchScan(tenantID string, match func(Contact) bool, limit int) []Contact {
	s.mu.Lock()
	defer s.mu.Unlock()

	out := []Contact{}
	for _, contact := range s.contacts[tenantID] {
		if len(out) >= limit {
			break
		}
		if match(contact) {
			out = append(out, contact)
		}
	}

	return out
}

func findContact(items []Contact, id string) (Contact, error) {
	for _, item := range items {
		if item.ID == id {
			return item, nil
		}
	}

	return Contact{}, ErrNotFound
}
