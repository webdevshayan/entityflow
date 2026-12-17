package tasks

import (
	"errors"
	"sort"
	"sync"
	"time"

	keyset "github.com/webdevshayan/entityflow/apps/api/internal/cursor"

	"github.com/webdevshayan/entityflow/apps/api/internal/crmhttp"
	"github.com/webdevshayan/entityflow/apps/api/internal/ids"
)

// EntityType is the kind of entity a task is filed against (the
// entity_type link value). "lead" keeps the activity feed wired to the
// original leads data model.
type EntityType string

// EntityType values a task can be filed against.
const (
	EntityLead    EntityType = "lead"
	EntityCompany EntityType = "company"
	EntityContact EntityType = "contact"
	EntityDeal    EntityType = "deal"
)

// ValidEntityType reports whether t names a linkable entity.
func ValidEntityType(t string) bool {
	switch EntityType(t) {
	case EntityLead, EntityCompany, EntityContact, EntityDeal:
		return true
	}

	return false
}

// TaskType is the activity type of a task, per the CRM contract: call,
// email, note.
type TaskType string

// TaskType (activity) values for tasks.
const (
	TaskCall  TaskType = "call"
	TaskEmail TaskType = "email"
	TaskNote  TaskType = "note"
)

// ValidTaskType reports whether t names an activity type.
func ValidTaskType(t string) bool {
	switch TaskType(t) {
	case TaskCall, TaskEmail, TaskNote:
		return true
	}

	return false
}

// Task lifecycle states. A task moves open <-> done.
const (
	TaskOpen = "open"
	TaskDone = "done"
)

// Task is one activity (call | email | note) with a due date and an
// assignee, linkable to any CRM entity. EntityType + EntityID form the
// activity feed query (GET /api/tasks?entity_type=lead&entity_id=...).
type Task struct {
	ID         string     `json:"id"`
	TenantID   string     `json:"tenant_id"`
	Type       TaskType   `json:"type"`
	Subject    string     `json:"subject"`
	Notes      string     `json:"notes"`
	DueDate    string     `json:"due_date,omitempty"`
	AssignedTo string     `json:"assigned_to,omitempty"`
	Status     string     `json:"status"`
	EntityType EntityType `json:"entity_type,omitempty"`
	EntityID   string     `json:"entity_id,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
	UpdatedAt  time.Time  `json:"updated_at"`
}

// TaskPatch is the update payload for tasks.
type TaskPatch struct {
	Type       *string `json:"type"`
	Subject    *string `json:"subject"`
	Notes      *string `json:"notes"`
	DueDate    *string `json:"due_date"`
	AssignedTo *string `json:"assigned_to"`
	Status     *string `json:"status"`
}

// TaskFilter narrows a task listing. Empty fields match everything; the
// entity pair selects one entity's activity feed.
type TaskFilter struct {
	Type       string
	Status     string
	EntityType string
	EntityID   string
}

// Task-specific validation errors; the shared sentinels (not-found,
// tenant-full, invalid date, invalid cursor) come from internal/crmhttp.
var (
	ErrInvalidTaskType = errors.New("invalid task type")
	ErrInvalidStatus   = errors.New("invalid task status")
)

// Sentinel store errors, shared with the other CRM entity families through
// internal/crmhttp so unknown ids stay non-enumerable everywhere.
var (
	ErrNotFound      = crmhttp.ErrNotFound
	ErrTenantFull    = crmhttp.ErrTenantFull
	ErrInvalidDate   = crmhttp.ErrInvalidDate
	ErrInvalidCursor = crmhttp.ErrInvalidCursor
)

// maxTasksPerTenant bounds the in-memory footprint of any single tenant,
// mirroring maxLeadsPerTenant (security flaw #24).
const maxTasksPerTenant = 5000

// Store persists the tenant's tasks. Every method scopes by tenantID so the
// tenant scope is structural rather than a remembered WHERE clause. The
// Postgres implementation lands with the persistence work; tests and the
// current deployment use the in-memory one.
type Store interface {
	CreateTask(task Task) (Task, error)
	ListTasks(tenantID string, filter TaskFilter) ([]Task, int, error)

	// Cursor (keyset) variant - issue #64: offset pagination serves
	// duplicates or skips rows when inserts land between pages; this
	// anchors each page on the last row's (created_at, id) pair instead.
	// It returns the page, the opaque next cursor ("" when the walk is
	// done), and the filtered total, in (created_at DESC, id DESC) order.
	ListTasksCursor(tenantID string, filter TaskFilter, cursor string, limit int) ([]Task, string, int, error)
	GetTask(tenantID, id string) (Task, error)
	UpdateTask(tenantID, id string, patch TaskPatch) (Task, error)
	DeleteTask(tenantID, id string) error
}

// InMemoryStore is a process-local store guarded by its own mutex, keyed by
// tenant so the tenant scope is structural. Insertion order per collection
// gives deterministic newest-first listings. Data is lost on restart —
// acceptable until the Postgres store lands.
type InMemoryStore struct {
	mu    sync.Mutex
	tasks map[string][]Task
}

// NewInMemoryStore returns an empty, ready-to-use store.
func NewInMemoryStore() *InMemoryStore {
	return &InMemoryStore{
		tasks: map[string][]Task{},
	}
}

// CreateTask stores a new activity. Status defaults to open.
func (s *InMemoryStore) CreateTask(task Task) (Task, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if len(s.tasks[task.TenantID]) >= maxTasksPerTenant {
		return Task{}, ErrTenantFull
	}

	now := time.Now().UTC()
	task.ID = ids.New()
	if task.Status == "" {
		task.Status = TaskOpen
	}
	task.CreatedAt = now
	task.UpdatedAt = now
	s.tasks[task.TenantID] = append(s.tasks[task.TenantID], task)

	return task, nil
}

// ListTasks returns the tenant's tasks matching the filter, newest first,
// plus the total count. The activity feed reads the entity pair.
func (s *InMemoryStore) ListTasks(tenantID string, filter TaskFilter) ([]Task, int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	matched := []Task{}
	for _, task := range s.tasks[tenantID] {
		if filter.Type != "" && string(task.Type) != filter.Type {
			continue
		}
		if filter.Status != "" && task.Status != filter.Status {
			continue
		}
		if filter.EntityType != "" && string(task.EntityType) != filter.EntityType {
			continue
		}
		if filter.EntityID != "" && task.EntityID != filter.EntityID {
			continue
		}
		matched = append(matched, task)
	}

	// Newest first for a stable feed.
	sort.Slice(matched, func(i, j int) bool {
		return matched[i].CreatedAt.After(matched[j].CreatedAt)
	})

	out := make([]Task, len(matched))
	copy(out, matched)

	return out, len(out), nil
}

// GetTask returns the tenant's task with the given id, or ErrNotFound.
func (s *InMemoryStore) GetTask(tenantID, id string) (Task, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return findTask(s.tasks[tenantID], id)
}

// UpdateTask applies exactly the present fields of patch. Moving status to
// done is allowed both ways (an assignee can un-complete); an unknown
// status is a validation error.
func (s *InMemoryStore) UpdateTask(tenantID, id string, patch TaskPatch) (Task, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	items := s.tasks[tenantID]
	for i := range items {
		if items[i].ID != id {
			continue
		}
		if patch.Type != nil {
			if !ValidTaskType(*patch.Type) {
				return Task{}, ErrInvalidTaskType
			}
			items[i].Type = TaskType(*patch.Type)
		}
		if patch.Subject != nil {
			items[i].Subject = *patch.Subject
		}
		if patch.Notes != nil {
			items[i].Notes = *patch.Notes
		}
		if patch.DueDate != nil {
			if !crmhttp.ValidDate(*patch.DueDate) {
				return Task{}, ErrInvalidDate
			}
			items[i].DueDate = *patch.DueDate
		}
		if patch.AssignedTo != nil {
			items[i].AssignedTo = *patch.AssignedTo
		}
		if patch.Status != nil {
			if *patch.Status != TaskOpen && *patch.Status != TaskDone {
				return Task{}, ErrInvalidStatus
			}
			items[i].Status = *patch.Status
		}
		items[i].UpdatedAt = time.Now().UTC()

		return items[i], nil
	}

	return Task{}, ErrNotFound
}

// DeleteTask removes the tenant's task with the given id, or returns
// ErrNotFound.
func (s *InMemoryStore) DeleteTask(tenantID, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	items := s.tasks[tenantID]
	for i := range items {
		if items[i].ID == id {
			s.tasks[tenantID] = append(items[:i], items[i+1:]...)

			return nil
		}
	}

	return ErrNotFound
}

// SearchScan visits the tenant's tasks in insertion order (oldest first)
// under the store lock and returns the first limit rows for which match
// reports true. The search package uses it to reproduce the exact group
// scan the pre-split shared SearchCRM performed — ListTasks sorts by
// created_at (ties in arbitrary relative order), which cannot express that
// walk.
func (s *InMemoryStore) SearchScan(tenantID string, match func(Task) bool, limit int) []Task {
	s.mu.Lock()
	defer s.mu.Unlock()

	out := []Task{}
	for _, task := range s.tasks[tenantID] {
		if len(out) >= limit {
			break
		}
		if match(task) {
			out = append(out, task)
		}
	}

	return out
}

// sortedTasks returns the tenant's tasks in (created_at DESC, id DESC).
func (s *InMemoryStore) sortedTasks(tenantID string) []Task {
	out := make([]Task, len(s.tasks[tenantID]))
	copy(out, s.tasks[tenantID])
	sort.Slice(out, func(i, j int) bool {
		if out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].ID > out[j].ID
		}

		return out[i].CreatedAt.After(out[j].CreatedAt)
	})

	return out
}

// ListTasksCursor serves one keyset page of the tenant's tasks/activities
// under the given filter - the activity feed's insert-safe listing.
func (s *InMemoryStore) ListTasksCursor(tenantID string, filter TaskFilter, cursor string, limit int) ([]Task, string, int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	limit = clampCursorLimit(limit)

	var anchorTS time.Time
	var anchorID string
	if cursor != "" {
		ts, id, err := keyset.Decode(cursor)
		if err != nil {
			return nil, "", 0, ErrInvalidCursor
		}
		anchorTS, anchorID = ts, id
	}

	all := s.sortedTasks(tenantID)
	matching := 0
	for _, task := range all {
		if filter.Type != "" && string(task.Type) != filter.Type {
			continue
		}
		if filter.Status != "" && task.Status != filter.Status {
			continue
		}
		if filter.EntityType != "" && string(task.EntityType) != filter.EntityType {
			continue
		}
		if filter.EntityID != "" && task.EntityID != filter.EntityID {
			continue
		}
		matching++
	}
	items := []Task{}
	for _, task := range all {
		if filter.Type != "" && string(task.Type) != filter.Type {
			continue
		}
		if filter.Status != "" && task.Status != filter.Status {
			continue
		}
		if filter.EntityType != "" && string(task.EntityType) != filter.EntityType {
			continue
		}
		if filter.EntityID != "" && task.EntityID != filter.EntityID {
			continue
		}
		if cursor != "" && !keyset.KeyLess(task.CreatedAt, task.ID, anchorTS, anchorID) {
			continue
		}
		items = append(items, task)
	}
	total := matching
	if len(items) > limit {
		items = items[:limit]
	}

	next := ""
	if len(items) == limit {
		last := items[len(items)-1]
		next = keyset.Encode(last.CreatedAt, last.ID)
	}

	return items, next, total, nil
}

// cursorMaxLimit is the page-size ceiling for the cursor listing; the
// legacy page/limit endpoints keep their own clamp.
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

func findTask(items []Task, id string) (Task, error) {
	for _, item := range items {
		if item.ID == id {
			return item, nil
		}
	}

	return Task{}, ErrNotFound
}
