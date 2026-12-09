package agents

import (
	"sync"
	"time"

	"github.com/webdevshayan/entityflow/apps/api/internal/ids"
)

// Package agents implements the deterministic (no-LLM, BYOK stays
// browser-only) agent layer of the CRM flagship: lead scoring,
// next-best-action, deal-risk, auto-task generation, and the stalled-deal
// automation rule. Every run is logged; every value is derived from stored
// CRM state, never invented.

// Agent kinds served by POST /api/agent/run.
const (
	KindLeadScoring    = "lead_scoring"
	KindNextBestAction = "next_best_action"
	KindDealRisk       = "deal_risk"
	KindAutoTask       = "auto_task"
	KindAutomationRule = "automation_rules"
)

// ValidKind reports whether k is one of the dispatcher's agent kinds.
func ValidKind(k string) bool {
	switch k {
	case KindLeadScoring, KindNextBestAction, KindDealRisk, KindAutoTask, KindAutomationRule:
		return true
	}

	return false
}

// AgentRun is one logged dispatch. Output carries the agent's structured
// result as JSON so the run log stays self-describing.
type AgentRun struct {
	ID           string    `json:"id"`
	TenantID     string    `json:"tenant_id"`
	Agent        string    `json:"agent"`
	InputSummary string    `json:"input_summary"`
	Output       string    `json:"output"`
	Confidence   float64   `json:"confidence"`
	CreatedAt    time.Time `json:"created_at"`
}

// maxRunsPerTenant bounds the run-log footprint (security flaw #24).
const maxRunsPerTenant = 1000

// RunStore persists agent runs scoped by tenant.
type RunStore interface {
	Record(run AgentRun) AgentRun
	List(tenantID string, page, limit int) (items []AgentRun, total int, err error)
}

// InMemoryRunStore is a process-local run log guarded by a mutex, newest
// first on list, drop-oldest at capacity (the log is observational).
type InMemoryRunStore struct {
	mu       sync.Mutex
	byTenant map[string][]AgentRun
}

// NewInMemoryRunStore returns an empty, ready-to-use run log.
func NewInMemoryRunStore() *InMemoryRunStore {
	return &InMemoryRunStore{byTenant: map[string][]AgentRun{}}
}

// Record appends one run with a fresh id and timestamp.
func (s *InMemoryRunStore) Record(run AgentRun) AgentRun {
	s.mu.Lock()
	defer s.mu.Unlock()

	run.ID = ids.New()
	run.CreatedAt = time.Now().UTC()

	tenant := s.byTenant[run.TenantID]
	if len(tenant) >= maxRunsPerTenant {
		copy(tenant, tenant[1:])
		tenant[len(tenant)-1] = run
		s.byTenant[run.TenantID] = tenant

		return run
	}

	s.byTenant[run.TenantID] = append(tenant, run)

	return run
}

// List returns one page of the tenant's runs, newest first, plus the total.
func (s *InMemoryRunStore) List(tenantID string, page, limit int) ([]AgentRun, int, error) {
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

	out := make([]AgentRun, 0, hi-lo)
	for i := total - 1 - lo; i >= total-hi; i-- {
		out = append(out, items[i])
	}

	return out, total, nil
}

const maxListLimit = 100
