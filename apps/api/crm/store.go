// Package crm implements the tenant-scoped CRM core that sits beside the
// existing leads data: companies, contacts, deals (with pipeline stages)
// and tasks/activities. Companies and contacts can carry provenance links
// to the original lead rows (lead_id), deals link to companies and
// contacts, and tasks link to any entity (lead | company | contact | deal)
// through entity_type + entity_id, which is what powers the per-entity
// activity feed. Every route reads the verified JWT sub as the tenant id
// and filters storage by it, exactly like the leads package.
package crm

import (
	"errors"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/webdevshayan/entityflow/apps/api/internal/ids"
)

// DealStage enumerates the pipeline stages a deal moves through. The stage
// move API (PATCH /api/deals/{id}/stage) validates against this set.
type DealStage string

// Deal pipeline stage values, discovery through closed; Stages below is
// their canonical order.
const (
	StageDiscovery   DealStage = "discovery"
	StageQualified   DealStage = "qualified"
	StageProposal    DealStage = "proposal"
	StageNegotiation DealStage = "negotiation"
	StageWon         DealStage = "won"
	StageLost        DealStage = "lost"
)

// Stages is the canonical pipeline order used by the board UI and the
// stage-move validation (won/lost are terminal).
var Stages = []DealStage{StageDiscovery, StageQualified, StageProposal, StageNegotiation, StageWon, StageLost}

// ValidStage reports whether s names a pipeline stage.
func ValidStage(s string) bool {
	for _, stage := range Stages {
		if string(stage) == s {
			return true
		}
	}

	return false
}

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

// Deal is a pipeline opportunity. Stage is one of the DealStage values;
// StageEnteredAt records when the deal last moved, which the deal-risk
// agent and the automation rules read to detect stalled deals. ValueCents
// is the deal value in minor units (cents) so money never crosses the API
// as a float. CloseDate is a plain YYYY-MM-DD calendar date.
type Deal struct {
	ID             string    `json:"id"`
	TenantID       string    `json:"tenant_id"`
	Name           string    `json:"name"`
	CompanyID      string    `json:"company_id,omitempty"`
	ContactID      string    `json:"contact_id,omitempty"`
	ValueCents     int64     `json:"value_cents"`
	Stage          DealStage `json:"stage"`
	CloseDate      string    `json:"close_date,omitempty"`
	StageEnteredAt time.Time `json:"stage_entered_at"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
}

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

// Errors shared by the store. Unknown ids and other tenants' ids return the
// same error so ids stay non-enumerable.
var (
	ErrNotFound        = errors.New("record not found")
	ErrTenantFull      = errors.New("tenant record limit reached")
	ErrInvalidStage    = errors.New("invalid stage")
	ErrInvalidValue    = errors.New("invalid deal value")
	ErrInvalidTaskType = errors.New("invalid task type")
	ErrInvalidStatus   = errors.New("invalid task status")
	ErrInvalidDate     = errors.New("invalid date")
	ErrInvalidCursor   = errors.New("invalid cursor")
)

// Per-tenant record caps bound the in-memory footprint of any single
// tenant, mirroring maxLeadsPerTenant (security flaw #24).
const (
	maxCompaniesPerTenant = 1000
	maxContactsPerTenant  = 2000
	maxDealsPerTenant     = 1000
	maxTasksPerTenant     = 5000
)

// dateLayout is the strict calendar-date format accepted for close_date
// and due_date fields.
const dateLayout = "2006-01-02"

// ValidDate reports whether s is a YYYY-MM-DD calendar date (or empty, for
// optional date fields).
func ValidDate(s string) bool {
	if s == "" {
		return true
	}
	_, err := time.Parse(dateLayout, s)

	return err == nil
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

// ContactPatch is the update payload for contacts.
type ContactPatch struct {
	Name      *string `json:"name"`
	Email     *string `json:"email"`
	Phone     *string `json:"phone"`
	Title     *string `json:"title"`
	CompanyID *string `json:"company_id"`
}

// DealPatch is the update payload for deals. A present Stage applies through
// the generic PATCH too and re-stamps StageEnteredAt, so the stalled-stage
// timers stay truthful no matter which endpoint moved the deal.
type DealPatch struct {
	Name       *string `json:"name"`
	CompanyID  *string `json:"company_id"`
	ContactID  *string `json:"contact_id"`
	ValueCents *int64  `json:"value_cents"`
	Stage      *string `json:"stage"`
	CloseDate  *string `json:"close_date"`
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

// Store persists the CRM records for one process. Every method scopes by
// tenantID so the tenant scope is structural rather than a remembered WHERE
// clause. The Postgres implementation lands with the persistence work;
// tests and the current deployment use the in-memory one.
type Store interface {
	CreateCompany(company Company) (Company, error)
	ListCompanies(tenantID string, page, limit int) ([]Company, int, error)
	GetCompany(tenantID, id string) (Company, error)
	UpdateCompany(tenantID, id string, patch CompanyPatch) (Company, error)
	DeleteCompany(tenantID, id string) error

	CreateContact(contact Contact) (Contact, error)
	ListContacts(tenantID string, page, limit int, companyID string) ([]Contact, int, error)
	GetContact(tenantID, id string) (Contact, error)
	UpdateContact(tenantID, id string, patch ContactPatch) (Contact, error)
	DeleteContact(tenantID, id string) error

	CreateDeal(deal Deal) (Deal, error)
	ListDeals(tenantID string, page, limit int, stage string) ([]Deal, int, error)

	// Cursor (keyset) variants - issue #64: offset pagination serves
	// duplicates or skips rows when inserts land between pages; these
	// anchor each page on the last row's (created_at, id) pair instead.
	// They return the page, the opaque next cursor ("" when the walk is
	// done), and the filtered total, in (created_at DESC, id DESC) order.
	ListDealsCursor(tenantID, stage, cursor string, limit int) ([]Deal, string, int, error)
	GetDeal(tenantID, id string) (Deal, error)
	UpdateDeal(tenantID, id string, patch DealPatch) (Deal, error)
	MoveDealStage(tenantID, id string, stage DealStage) (Deal, error)
	DeleteDeal(tenantID, id string) error

	CreateTask(task Task) (Task, error)
	ListTasks(tenantID string, filter TaskFilter) ([]Task, int, error)
	ListTasksCursor(tenantID string, filter TaskFilter, cursor string, limit int) ([]Task, string, int, error)
	GetTask(tenantID, id string) (Task, error)
	UpdateTask(tenantID, id string, patch TaskPatch) (Task, error)
	DeleteTask(tenantID, id string) error

	SearchCRM(tenantID, query string) SearchResults
}

// SearchHit is one search result row: a lightweight projection ({id, name,
// subtitle}) so the results page can link through to the owning entity.
type SearchHit struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Subtitle string `json:"subtitle"`
	Href     string `json:"href"`
}

// SearchResults is the grouped search payload over the CRM collections.
// Each group carries at most maxSearchPerGroup hits so one broad query
// cannot balloon the response. Lead hits are merged in by the handler, which
// owns the leads-store composition (crm stays dependency-light).
type SearchResults struct {
	Leads     []SearchHit `json:"leads"`
	Companies []SearchHit `json:"companies"`
	Contacts  []SearchHit `json:"contacts"`
	Deals     []SearchHit `json:"deals"`
	Tasks     []SearchHit `json:"tasks"`
	Total     int         `json:"total"`
}

// maxSearchPerGroup caps hits per group.
const maxSearchPerGroup = 5

// InMemoryStore is a process-local store guarded by a mutex, keyed by
// tenant so the tenant scope is structural. Insertion order per collection
// gives deterministic newest-first listings. Data is lost on restart —
// acceptable until the Postgres store lands.
type InMemoryStore struct {
	mu        sync.Mutex
	companies map[string][]Company
	contacts  map[string][]Contact
	deals     map[string][]Deal
	tasks     map[string][]Task
}

// NewInMemoryStore returns an empty, ready-to-use store.
func NewInMemoryStore() *InMemoryStore {
	return &InMemoryStore{
		companies: map[string][]Company{},
		contacts:  map[string][]Contact{},
		deals:     map[string][]Deal{},
		tasks:     map[string][]Task{},
	}
}

// --- Companies ---

// CreateCompany stores a new company with a fresh id and timestamps. The
// per-tenant quota keeps the process memory bounded (#24).
func (s *InMemoryStore) CreateCompany(company Company) (Company, error) {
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

// ListCompanies returns one page of the tenant's companies, newest first,
// plus the total count across all pages.
func (s *InMemoryStore) ListCompanies(tenantID string, page, limit int) ([]Company, int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	items, total := paginate(s.companies[tenantID], page, limit)
	out := make([]Company, len(items))
	copy(out, items)

	return out, total, nil
}

// GetCompany returns the tenant's company with the given id, or ErrNotFound.
func (s *InMemoryStore) GetCompany(tenantID, id string) (Company, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return findCompany(s.companies[tenantID], id)
}

// UpdateCompany applies exactly the present fields of patch.
func (s *InMemoryStore) UpdateCompany(tenantID, id string, patch CompanyPatch) (Company, error) {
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

// DeleteCompany removes the tenant's company with the given id, or returns
// ErrNotFound.
func (s *InMemoryStore) DeleteCompany(tenantID, id string) error {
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

// --- Contacts ---

// CreateContact stores a new contact with a fresh id and timestamps.
func (s *InMemoryStore) CreateContact(contact Contact) (Contact, error) {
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

// ListContacts returns one page of the tenant's contacts, newest first,
// optionally narrowed to one company (?company_id= filter).
func (s *InMemoryStore) ListContacts(tenantID string, page, limit int, companyID string) ([]Contact, int, error) {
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

	items, total := paginate(scoped, page, limit)
	out := make([]Contact, len(items))
	copy(out, items)

	return out, total, nil
}

// GetContact returns the tenant's contact with the given id, or ErrNotFound.
func (s *InMemoryStore) GetContact(tenantID, id string) (Contact, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return findContact(s.contacts[tenantID], id)
}

// UpdateContact applies exactly the present fields of patch.
func (s *InMemoryStore) UpdateContact(tenantID, id string, patch ContactPatch) (Contact, error) {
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

// DeleteContact removes the tenant's contact with the given id, or returns
// ErrNotFound.
func (s *InMemoryStore) DeleteContact(tenantID, id string) error {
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

// --- Deals ---

// ErrDealClosed is returned by MoveDealStage when a terminal deal (won or
// lost) is asked to move again — the state machine never loops back.
var ErrDealClosed = errors.New("deal already closed")

// CreateDeal stores a new deal. An empty stage defaults to discovery and
// StageEnteredAt is stamped now — a deal never exists outside the pipeline.
func (s *InMemoryStore) CreateDeal(deal Deal) (Deal, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if len(s.deals[deal.TenantID]) >= maxDealsPerTenant {
		return Deal{}, ErrTenantFull
	}

	if deal.Stage == "" {
		deal.Stage = StageDiscovery
	}
	if !ValidStage(string(deal.Stage)) {
		return Deal{}, ErrInvalidStage
	}

	now := time.Now().UTC()
	deal.ID = ids.New()
	deal.StageEnteredAt = now
	deal.CreatedAt = now
	deal.UpdatedAt = now
	s.deals[deal.TenantID] = append(s.deals[deal.TenantID], deal)

	return deal, nil
}

// ListDeals returns one page of the tenant's deals, newest first,
// optionally narrowed to one stage (the kanban board fetches per stage).
func (s *InMemoryStore) ListDeals(tenantID string, page, limit int, stage string) ([]Deal, int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	var scoped []Deal
	if stage == "" {
		scoped = s.deals[tenantID]
	} else {
		scoped = []Deal{}
		for _, deal := range s.deals[tenantID] {
			if string(deal.Stage) == stage {
				scoped = append(scoped, deal)
			}
		}
	}

	items, total := paginate(scoped, page, limit)
	out := make([]Deal, len(items))
	copy(out, items)

	return out, total, nil
}

// GetDeal returns the tenant's deal with the given id, or ErrNotFound.
func (s *InMemoryStore) GetDeal(tenantID, id string) (Deal, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return findDeal(s.deals[tenantID], id)
}

// UpdateDeal applies exactly the present fields of patch. A stage change
// re-stamps StageEnteredAt so the stalled-stage timers stay truthful no
// matter which endpoint moved the deal.
func (s *InMemoryStore) UpdateDeal(tenantID, id string, patch DealPatch) (Deal, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	items := s.deals[tenantID]
	for i := range items {
		if items[i].ID != id {
			continue
		}
		if patch.Name != nil {
			items[i].Name = *patch.Name
		}
		if patch.CompanyID != nil {
			items[i].CompanyID = *patch.CompanyID
		}
		if patch.ContactID != nil {
			items[i].ContactID = *patch.ContactID
		}
		if patch.ValueCents != nil {
			if *patch.ValueCents < 0 {
				return Deal{}, ErrInvalidValue
			}
			items[i].ValueCents = *patch.ValueCents
		}
		if patch.CloseDate != nil {
			if !ValidDate(*patch.CloseDate) {
				return Deal{}, ErrInvalidDate
			}
			items[i].CloseDate = *patch.CloseDate
		}
		if patch.Stage != nil {
			if !ValidStage(*patch.Stage) {
				return Deal{}, ErrInvalidStage
			}
			if DealStage(*patch.Stage) != items[i].Stage {
				items[i].Stage = DealStage(*patch.Stage)
				items[i].StageEnteredAt = time.Now().UTC()
			}
		}
		items[i].UpdatedAt = time.Now().UTC()

		return items[i], nil
	}

	return Deal{}, ErrNotFound
}

// MoveDealStage is the stage-move endpoint's store path: it validates the
// stage, refuses to reopen terminal deals, and stamps StageEnteredAt so the
// deal-risk agent's stalled-stage timers measure from the last move.
func (s *InMemoryStore) MoveDealStage(tenantID, id string, stage DealStage) (Deal, error) {
	if !ValidStage(string(stage)) {
		return Deal{}, ErrInvalidStage
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	items := s.deals[tenantID]
	for i := range items {
		if items[i].ID != id {
			continue
		}
		if items[i].Stage == StageWon || items[i].Stage == StageLost {
			return Deal{}, ErrDealClosed
		}
		if items[i].Stage != stage {
			items[i].Stage = stage
			items[i].StageEnteredAt = time.Now().UTC()
		}
		items[i].UpdatedAt = time.Now().UTC()

		return items[i], nil
	}

	return Deal{}, ErrNotFound
}

// DeleteDeal removes the tenant's deal with the given id, or returns
// ErrNotFound.
func (s *InMemoryStore) DeleteDeal(tenantID, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	items := s.deals[tenantID]
	for i := range items {
		if items[i].ID == id {
			s.deals[tenantID] = append(items[:i], items[i+1:]...)

			return nil
		}
	}

	return ErrNotFound
}

// --- Tasks ---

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
			if !ValidDate(*patch.DueDate) {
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

// --- Global search ---

// SearchCRM runs a case-insensitive substring query across the tenant's
// companies, contacts, deals and tasks. Each group is capped at
// maxSearchPerGroup hits; the handler merges the lead group in from the
// leads store.
func (s *InMemoryStore) SearchCRM(tenantID, query string) SearchResults {
	needle := strings.ToLower(strings.TrimSpace(query))
	results := SearchResults{
		Leads:     []SearchHit{},
		Companies: []SearchHit{},
		Contacts:  []SearchHit{},
		Deals:     []SearchHit{},
		Tasks:     []SearchHit{},
	}
	if needle == "" {
		return results
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	for _, company := range s.companies[tenantID] {
		if len(results.Companies) >= maxSearchPerGroup {
			break
		}
		if containsAny(needle, company.Name, company.Domain, company.Industry) {
			results.Companies = append(results.Companies, SearchHit{
				ID: company.ID, Name: company.Name, Subtitle: company.Domain, Href: "/companies/" + company.ID,
			})
		}
	}
	for _, contact := range s.contacts[tenantID] {
		if len(results.Contacts) >= maxSearchPerGroup {
			break
		}
		if containsAny(needle, contact.Name, contact.Email, contact.Title) {
			results.Contacts = append(results.Contacts, SearchHit{
				ID: contact.ID, Name: contact.Name, Subtitle: contact.Email, Href: "/contacts/" + contact.ID,
			})
		}
	}
	for _, deal := range s.deals[tenantID] {
		if len(results.Deals) >= maxSearchPerGroup {
			break
		}
		if containsAny(needle, deal.Name, string(deal.Stage)) {
			results.Deals = append(results.Deals, SearchHit{
				ID: deal.ID, Name: deal.Name, Subtitle: string(deal.Stage), Href: "/deals?deal=" + deal.ID,
			})
		}
	}
	for _, task := range s.tasks[tenantID] {
		if len(results.Tasks) >= maxSearchPerGroup {
			break
		}
		if containsAny(needle, task.Subject, task.Notes, task.AssignedTo) {
			results.Tasks = append(results.Tasks, SearchHit{
				ID: task.ID, Name: task.Subject, Subtitle: string(task.Type), Href: "/tasks",
			})
		}
	}

	results.Total = len(results.Leads) + len(results.Companies) + len(results.Contacts) + len(results.Deals) + len(results.Tasks)

	return results
}

// --- shared helpers ---

// paginate clamps page/limit and returns the newest-first page plus total,
// sharing the leads store's arithmetic invariants (defensive clamps so
// attacker-controlled integers can never slice out of bounds).
func paginate[T any](items []T, page, limit int) ([]T, int) {
	const maxLimit = 1000

	total := len(items)
	if limit < 1 {
		limit = 1
	}
	if limit > maxLimit {
		limit = maxLimit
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

	out := make([]T, 0, hi-lo)
	for i := total - 1 - lo; i >= total-hi; i-- {
		out = append(out, items[i])
	}

	return out, total
}

func findCompany(items []Company, id string) (Company, error) {
	for _, item := range items {
		if item.ID == id {
			return item, nil
		}
	}

	return Company{}, ErrNotFound
}

func findContact(items []Contact, id string) (Contact, error) {
	for _, item := range items {
		if item.ID == id {
			return item, nil
		}
	}

	return Contact{}, ErrNotFound
}

func findDeal(items []Deal, id string) (Deal, error) {
	for _, item := range items {
		if item.ID == id {
			return item, nil
		}
	}

	return Deal{}, ErrNotFound
}

func findTask(items []Task, id string) (Task, error) {
	for _, item := range items {
		if item.ID == id {
			return item, nil
		}
	}

	return Task{}, ErrNotFound
}

// cursorMaxLimit is the page-size ceiling for the cursor listings; the
// legacy page/limit endpoints keep their own paginate clamp.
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

// sortedDeals returns the tenant's deals in (created_at DESC, id DESC) -
// the total order the keyset walk needs; the legacy reverse-walk listing
// only orders by insertion time.
func (s *InMemoryStore) sortedDeals(tenantID string) []Deal {
	out := make([]Deal, len(s.deals[tenantID]))
	copy(out, s.deals[tenantID])
	sort.Slice(out, func(i, j int) bool {
		if out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].ID > out[j].ID
		}

		return out[i].CreatedAt.After(out[j].CreatedAt)
	})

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

// ListDealsCursor serves one keyset page of the tenant's deals, optionally
// filtered by pipeline stage. cursor "" starts the walk; a malformed cursor
// is ErrInvalidCursor so the handler can 422 instead of silently restarting
// the walk.
func (s *InMemoryStore) ListDealsCursor(tenantID, stage, cursor string, limit int) ([]Deal, string, int, error) {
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

	all := s.sortedDeals(tenantID)
	// The total is the stage-filtered row count across the whole walk —
	// stable on every page — while the keyset filter only positions the
	// page inside it.
	matching := 0
	for _, deal := range all {
		if stage != "" && deal.Stage != DealStage(stage) {
			continue
		}
		matching++
	}
	items := []Deal{}
	for _, deal := range all {
		if stage != "" {
			if !ValidStage(stage) {
				return nil, "", 0, ErrInvalidStage
			}
			if deal.Stage != DealStage(stage) {
				continue
			}
		}
		if cursor != "" && !cursorKeyLess(deal.CreatedAt, deal.ID, anchorTS, anchorID) {
			continue
		}
		items = append(items, deal)
	}
	total := matching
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

// ListTasksCursor serves one keyset page of the tenant's tasks/activities
// under the given filter - the activity feed's insert-safe listing.
func (s *InMemoryStore) ListTasksCursor(tenantID string, filter TaskFilter, cursor string, limit int) ([]Task, string, int, error) {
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
		if cursor != "" && !cursorKeyLess(task.CreatedAt, task.ID, anchorTS, anchorID) {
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
		next = EncodeCursor(last.CreatedAt, last.ID)
	}

	return items, next, total, nil
}

// containsAny reports whether any candidate contains the lowercased needle.
func containsAny(needle string, candidates ...string) bool {
	for _, candidate := range candidates {
		if strings.Contains(strings.ToLower(candidate), needle) {
			return true
		}
	}

	return false
}
