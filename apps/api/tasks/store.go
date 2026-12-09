// Package tasks implements the tenant-scoped activities & tasks layer of the
// CRM: calls, emails, notes, and to-dos with due dates, attached to any CRM
// entity (lead, company, contact, deal) and consumable by the agent layer.
package tasks

import (
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/webdevshayan/entityflow/apps/api/internal/ids"
)

// Kind is the closed task-type list the UI and the API both validate.
type Kind string

// Task kind values.
const (
	KindCall  Kind = "call"
	KindEmail Kind = "email"
	KindNote  Kind = "note"
	KindTodo  Kind = "todo"
)

// ValidKind reports whether k is one of the closed task kinds.
func ValidKind(k string) bool {
	switch Kind(k) {
	case KindCall, KindEmail, KindNote, KindTodo:
		return true
	}

	return false
}

// Status is the closed status list: open (default) and done.
type Status string

// Task status values.
const (
	StatusOpen Status = "open"
	StatusDone Status = "done"
)

// ValidStatus reports whether s is one of the closed statuses.
func ValidStatus(s string) bool {
	switch Status(s) {
	case StatusOpen, StatusDone:
		return true
	}

	return false
}

// Task is one activity row. DueAt is nil for notes and untimed to-dos; the
// pointer separates "no due date" from "due at the zero time" on the wire.
type Task struct {
	ID          string     `json:"id"`
	TenantID    string     `json:"tenant_id"`
	Title       string     `json:"title"`
	Kind        string     `json:"kind"`
	Status      string     `json:"status"`
	DueAt       *time.Time `json:"due_at"`
	EntityType  string     `json:"entity_type"`
	EntityID    string     `json:"entity_id"`
	Notes       string     `json:"notes"`
	CreatedAt   time.Time  `json:"created_at"`
	UpdatedAt   time.Time  `json:"updated_at"`
	CompletedAt *time.Time `json:"completed_at"`
}

// ErrNotFound is returned when no task matches the id for the given tenant.
var ErrNotFound = errors.New("task not found")

// ErrTenantFull is returned when a tenant hits maxTasksPerTenant.
var ErrTenantFull = errors.New("tenant task limit reached")

// ErrInvalidField is returned for a kind/status value outside the closed
// lists — typos never silently create new states.
var ErrInvalidField = errors.New("invalid kind or status")

const (
	maxTasksPerTenant = 2000
	maxListLimit      = 1000
)

// Patch is the update payload; nil means untouched. Status transitions
// open->done stamp CompletedAt; done->open clears it.
type Patch struct {
	Title      *string     `json:"title"`
	Kind       *string     `json:"kind"`
	Status     *string     `json:"status"`
	DueAt      **time.Time `json:"due_at"`
	EntityType *string     `json:"entity_type"`
	EntityID   *string     `json:"entity_id"`
	Notes      *string     `json:"notes"`
}

// Store persists tasks scoped by tenant.
type Store interface {
	Create(task Task) (Task, error)
	List(tenantID string, page, limit int) (items []Task, total int, err error)
	Get(tenantID, id string) (Task, error)
	Update(tenantID, id string, patch Patch) (Task, error)
	Delete(tenantID, id string) error
	// Search returns newest-first matches across title/notes.
	Search(tenantID, query string) []Task
	// ListAll returns every task of the tenant, newest first — the agent
	// layer and the due-soon view both need the full set.
	ListAll(tenantID string) []Task
}

// InMemoryStore is a process-local store guarded by a mutex, keyed by tenant
// with per-tenant insertion order giving a deterministic newest-first list.
type InMemoryStore struct {
	mu       sync.Mutex
	byTenant map[string][]Task
}

// NewInMemoryStore returns an empty, ready-to-use store.
func NewInMemoryStore() *InMemoryStore {
	return &InMemoryStore{byTenant: map[string][]Task{}}
}

// Create stores a new task with a fresh id and timestamps, defaulting status
// to open and kind to todo.
func (s *InMemoryStore) Create(task Task) (Task, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if len(s.byTenant[task.TenantID]) >= maxTasksPerTenant {
		return Task{}, ErrTenantFull
	}

	if task.Kind == "" {
		task.Kind = string(KindTodo)
	}
	if task.Status == "" {
		task.Status = string(StatusOpen)
	}
	if !ValidKind(task.Kind) || !ValidStatus(task.Status) {
		return Task{}, ErrInvalidField
	}

	now := time.Now().UTC()
	task.ID = ids.New()
	task.CreatedAt = now
	task.UpdatedAt = now
	if task.Status == string(StatusDone) && task.CompletedAt == nil {
		completed := now
		task.CompletedAt = &completed
	}
	s.byTenant[task.TenantID] = append(s.byTenant[task.TenantID], task)

	return task, nil
}

// List returns one page of the tenant's tasks, newest first, plus the total.
func (s *InMemoryStore) List(tenantID string, page, limit int) ([]Task, int, error) {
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

	out := make([]Task, 0, hi-lo)
	for i := total - 1 - lo; i >= total-hi; i-- {
		out = append(out, items[i])
	}

	return out, total, nil
}

// Get returns the tenant's task with the given id, or ErrNotFound.
func (s *InMemoryStore) Get(tenantID, id string) (Task, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return find(s.byTenant[tenantID], id)
}

// Update applies exactly the present fields of patch. Status transitions
// stamp/clear CompletedAt; closed-list violations are ErrInvalidField.
// DueAt uses a double pointer so a patch can (a) leave it absent, (b) set a
// time, or (c) clear it — the wire type is a nullable string handled by the
// handler.
func (s *InMemoryStore) Update(tenantID, id string, patch Patch) (Task, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if patch.Kind != nil && !ValidKind(*patch.Kind) {
		return Task{}, ErrInvalidField
	}
	if patch.Status != nil && !ValidStatus(*patch.Status) {
		return Task{}, ErrInvalidField
	}

	items := s.byTenant[tenantID]
	for i := range items {
		if items[i].ID != id {
			continue
		}
		if patch.Title != nil {
			items[i].Title = *patch.Title
		}
		if patch.Kind != nil {
			items[i].Kind = *patch.Kind
		}
		if patch.Notes != nil {
			items[i].Notes = *patch.Notes
		}
		if patch.EntityType != nil {
			items[i].EntityType = *patch.EntityType
		}
		if patch.EntityID != nil {
			items[i].EntityID = *patch.EntityID
		}
		if patch.DueAt != nil {
			items[i].DueAt = *patch.DueAt
		}
		if patch.Status != nil && *patch.Status != items[i].Status {
			items[i].Status = *patch.Status
			if *patch.Status == string(StatusDone) {
				completed := time.Now().UTC()
				items[i].CompletedAt = &completed
			} else {
				items[i].CompletedAt = nil
			}
		}
		items[i].UpdatedAt = time.Now().UTC()

		return items[i], nil
	}

	return Task{}, ErrNotFound
}

// Delete removes the tenant's task by id, or ErrNotFound.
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
func (s *InMemoryStore) Search(tenantID, query string) []Task {
	s.mu.Lock()
	defer s.mu.Unlock()

	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return nil
	}
	items := s.byTenant[tenantID]
	out := []Task{}
	for i := len(items) - 1; i >= 0; i-- {
		t := items[i]
		hay := strings.ToLower(t.Title + "\n" + t.Notes)
		if strings.Contains(hay, q) {
			out = append(out, t)
		}
	}

	return out
}

// ListAll returns every task of the tenant, newest first.
func (s *InMemoryStore) ListAll(tenantID string) []Task {
	s.mu.Lock()
	defer s.mu.Unlock()

	items := s.byTenant[tenantID]
	out := make([]Task, 0, len(items))
	for i := len(items) - 1; i >= 0; i-- {
		out = append(out, items[i])
	}

	return out
}

func find(items []Task, id string) (Task, error) {
	for _, task := range items {
		if task.ID == id {
			return task, nil
		}
	}

	return Task{}, ErrNotFound
}
