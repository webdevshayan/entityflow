// Package activities implements the tenant-scoped activity feed: the merged
// timeline of stage changes, completed tasks, notes, and agent runs that the
// CRM detail pages render. Writers are the other packages through their
// wiring decorators; the HTTP surface is read-only (GET /api/activities).
package activities

import (
	"errors"
	"sync"
	"time"

	"github.com/webdevshayan/entityflow/apps/api/internal/ids"
)

// Kind is the closed activity-type list the feed renders.
type Kind string

// Activity kind values recorded in the feed.
const (
	KindStageChange Kind = "stage_change"
	KindTaskDone    Kind = "task_done"
	KindTaskCreated Kind = "task_created"
	KindNote        Kind = "note"
	KindAgentRun    Kind = "agent_run"
	KindCreated     Kind = "created"
)

// ValidKind reports whether k is one of the closed activity kinds.
func ValidKind(k string) bool {
	switch Kind(k) {
	case KindStageChange, KindTaskDone, KindTaskCreated, KindNote,
		KindAgentRun, KindCreated:
		return true
	}

	return false
}

// Activity is one feed row.
type Activity struct {
	ID         string    `json:"id"`
	TenantID   string    `json:"tenant_id"`
	Kind       string    `json:"kind"`
	Message    string    `json:"message"`
	EntityType string    `json:"entity_type"`
	EntityID   string    `json:"entity_id"`
	CreatedAt  time.Time `json:"created_at"`
}

// ErrNotFound is returned when no activity matches the id for the tenant.
var ErrNotFound = errors.New("activity not found")

// maxActivitiesPerTenant bounds the feed footprint (security flaw #24).
const maxActivitiesPerTenant = 5000

// maxListLimit bounds the page size the store will ever slice.
const maxListLimit = 200

// Store persists activities scoped by tenant.
type Store interface {
	// Record appends one activity; the store stamps id + createdAt and
	// drops the oldest row at capacity — the feed is observational and
	// must never break the business write that caused it.
	Record(activity Activity) Activity
	List(tenantID string, page, limit int) (items []Activity, total int, err error)
	// ListByEntity returns the newest-first feed for one entity.
	ListByEntity(tenantID, entityType, entityID string) []Activity
}

// InMemoryStore is a process-local store guarded by a mutex, keyed by tenant
// with per-tenant insertion order giving a deterministic newest-first list.
type InMemoryStore struct {
	mu       sync.Mutex
	byTenant map[string][]Activity
}

// NewInMemoryStore returns an empty, ready-to-use store.
func NewInMemoryStore() *InMemoryStore {
	return &InMemoryStore{byTenant: map[string][]Activity{}}
}

// Record appends one activity with a fresh id and timestamp. An invalid kind
// is normalized to "note" so a wiring bug upstream can never wedge the feed.
func (s *InMemoryStore) Record(activity Activity) Activity {
	s.mu.Lock()
	defer s.mu.Unlock()

	activity.ID = ids.New()
	activity.CreatedAt = time.Now().UTC()
	if !ValidKind(activity.Kind) {
		activity.Kind = string(KindNote)
	}

	tenant := s.byTenant[activity.TenantID]
	if len(tenant) >= maxActivitiesPerTenant {
		// Drop-oldest keeps recent history (what the UI renders) intact
		// without unbounded growth.
		copy(tenant, tenant[1:])
		tenant[len(tenant)-1] = activity
		s.byTenant[activity.TenantID] = tenant

		return activity
	}

	s.byTenant[activity.TenantID] = append(tenant, activity)

	return activity
}

// List returns one page of the tenant's activities, newest first, plus the
// total count across all pages.
func (s *InMemoryStore) List(tenantID string, page, limit int) ([]Activity, int, error) {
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

	out := make([]Activity, 0, hi-lo)
	for i := total - 1 - lo; i >= total-hi; i-- {
		out = append(out, items[i])
	}

	return out, total, nil
}

// ListByEntity returns the tenant's newest-first feed for one entity.
func (s *InMemoryStore) ListByEntity(tenantID, entityType, entityID string) []Activity {
	s.mu.Lock()
	defer s.mu.Unlock()

	items := s.byTenant[tenantID]
	out := []Activity{}
	for i := len(items) - 1; i >= 0; i-- {
		a := items[i]
		if a.EntityID == entityID && (entityType == "" || a.EntityType == entityType) {
			out = append(out, a)
		}
	}

	return out
}
