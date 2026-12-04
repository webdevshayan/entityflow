package resolve

// store.go holds the tenant-scoped persistence of resolve outcomes (issue
// #39): the pipeline's suggestions survive the request, list as pending,
// and retire through merge/dismiss. In-memory until the Postgres store
// lands, matching the leads store's durability contract.

import (
	"errors"
	"sort"
	"sync"
	"time"
)

// SuggestionLead is the suggestion's projection of one clustered lead for the review UI.
type SuggestionLead struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Suggestion is one persisted resolve outcome awaiting review. Tenant and
// Status are scope/state, never serialized.
type Suggestion struct {
	ID         string
	Tenant     string
	Name       string
	Confidence float64
	Leads      []SuggestionLead
	Status     string
	CreatedAt  time.Time
}

// suggestionPayload is the review UI's view of one suggestion (issue #39):
// the shape lib/resolve.ts consumes. The mapping lives beside the type so
// the HTTP handler stays transport-only.
type suggestionPayload struct {
	ID         string           `json:"id"`
	Name       string           `json:"name"`
	Confidence float64          `json:"confidence"`
	Leads      []SuggestionLead `json:"leads"`
}

// payload projects the suggestion into its client-facing shape.
func (s Suggestion) payload() suggestionPayload {
	return suggestionPayload{
		ID:         s.ID,
		Name:       s.Name,
		Confidence: s.Confidence,
		Leads:      s.Leads,
	}
}

// Suggestion states: pending suggestions are listed; merged and dismissed
// are retired.
const (
	statusPending   = "pending"
	statusMerged    = "merged"
	statusDismissed = "dismissed"
)

var (
	errSuggestionNotFound = errors.New("suggestion not found")
	errSuggestionReviewed = errors.New("suggestion already reviewed")
)

// SuggestionsStore persists resolve outcomes per tenant.
type SuggestionsStore interface {
	Save(tenant string, suggestions []Suggestion)
	ListPending(tenant string) []Suggestion
	Get(tenant, id string) (Suggestion, error)
	SetStatus(tenant, id, status string) error
}

// InMemorySuggestionsStore is a process-local store guarded by a mutex,
// keyed by tenant so the tenant scope is structural rather than a
// remembered WHERE clause.
type InMemorySuggestionsStore struct {
	mu    sync.Mutex
	items map[string]map[string]Suggestion // tenant -> id -> suggestion
}

// NewInMemorySuggestionsStore builds an empty store.
func NewInMemorySuggestionsStore() *InMemorySuggestionsStore {
	return &InMemorySuggestionsStore{items: make(map[string]map[string]Suggestion)}
}

// Save records resolve outcomes as pending suggestions. Idempotent: an id
// that already exists (the pipeline's cluster ids are content-derived) is
// never duplicated and never resurrects a merged or dismissed suggestion.
func (s *InMemorySuggestionsStore) Save(tenant string, suggestions []Suggestion) {
	s.mu.Lock()
	defer s.mu.Unlock()

	byTenant := s.items[tenant]
	if byTenant == nil {
		byTenant = make(map[string]Suggestion)
		s.items[tenant] = byTenant
	}
	for _, sug := range suggestions {
		if _, exists := byTenant[sug.ID]; exists {
			continue
		}
		sug.Tenant = tenant
		sug.Status = statusPending
		sug.CreatedAt = time.Now()
		byTenant[sug.ID] = sug
	}
}

// ListPending returns the tenant's pending suggestions, oldest first, for
// deterministic listings.
func (s *InMemorySuggestionsStore) ListPending(tenant string) []Suggestion {
	s.mu.Lock()
	defer s.mu.Unlock()

	pending := make([]Suggestion, 0)
	for _, sug := range s.items[tenant] {
		if sug.Status == statusPending {
			pending = append(pending, sug)
		}
	}
	sort.Slice(pending, func(i, j int) bool {
		return pending[i].CreatedAt.Before(pending[j].CreatedAt)
	})

	return pending
}

// Get returns one suggestion; a foreign or unknown id is the same miss.
func (s *InMemorySuggestionsStore) Get(tenant, id string) (Suggestion, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	sug, ok := s.items[tenant][id]
	if !ok {
		return Suggestion{}, errSuggestionNotFound
	}

	return sug, nil
}

// SetStatus retires a pending suggestion. A missing id is not-found; a
// non-pending one is already-reviewed, so double clicks are 409s and the
// state machine can never loop back.
func (s *InMemorySuggestionsStore) SetStatus(tenant, id, status string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	sug, ok := s.items[tenant][id]
	if !ok {
		return errSuggestionNotFound
	}
	if sug.Status != statusPending {
		return errSuggestionReviewed
	}
	sug.Status = status
	s.items[tenant][id] = sug

	return nil
}
