// store.go holds the tenant-scoped persistence of agent runs: every
// dispatcher execution is logged with the agent name, an input summary, the
// output JSON, and a confidence so the /agents panel can show a run log
// without re-running anything. In-memory until the Postgres store lands,
// matching the leads and crm stores' durability contract.

package agents

import (
	"encoding/json"
	"errors"
	"sort"
	"sync"
	"time"

	"github.com/webdevshayan/entityflow/apps/api/internal/ids"
)

// AgentRun is one persisted dispatcher execution.
type AgentRun struct {
	ID           string          `json:"id"`
	TenantID     string          `json:"tenant_id"`
	Agent        string          `json:"agent"`
	InputSummary string          `json:"input_summary"`
	Output       json.RawMessage `json:"output"`
	Confidence   float64         `json:"confidence"`
	CreatedAt    time.Time       `json:"created_at"`
}

// maxRunsPerTenant bounds the in-memory log per tenant; appending beyond the
// cap retires the oldest run (a log, not a ledger — bounded memory #24).
const maxRunsPerTenant = 500

// ErrRunNotFound is returned when no run matches the id for the tenant.
var ErrRunNotFound = errors.New("agent run not found")

// RunStore persists agent runs per tenant.
type RunStore interface {
	Append(run AgentRun) (AgentRun, error)
	List(tenantID string, page, limit int) ([]AgentRun, int, error)
	Get(tenantID, id string) (AgentRun, error)
}

// InMemoryRunStore is a process-local run log guarded by a mutex, keyed by
// tenant so the tenant scope is structural.
type InMemoryRunStore struct {
	mu    sync.Mutex
	items map[string][]AgentRun
}

// NewInMemoryRunStore returns an empty, ready-to-use run log.
func NewInMemoryRunStore() *InMemoryRunStore {
	return &InMemoryRunStore{items: make(map[string][]AgentRun)}
}

// Append records one run, stamping its id and timestamp and evicting the
// oldest entry once the tenant's log is full.
func (s *InMemoryRunStore) Append(run AgentRun) (AgentRun, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	log := s.items[run.TenantID]
	if len(log) >= maxRunsPerTenant {
		log = log[1:]
	}
	run.ID = ids.New()
	run.CreatedAt = time.Now().UTC()
	s.items[run.TenantID] = append(log, run)

	return run, nil
}

// List returns one page of the tenant's runs, newest first, plus the total.
func (s *InMemoryRunStore) List(tenantID string, page, limit int) ([]AgentRun, int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	log := make([]AgentRun, len(s.items[tenantID]))
	copy(log, s.items[tenantID])
	sort.Slice(log, func(i, j int) bool {
		return log[i].CreatedAt.After(log[j].CreatedAt)
	})

	const maxLimit = 100
	if limit < 1 {
		limit = 1
	}
	if limit > maxLimit {
		limit = maxLimit
	}
	if page < 1 {
		page = 1
	}

	lo := (page - 1) * limit
	if lo > len(log) {
		lo = len(log)
	}
	hi := lo + limit
	if hi > len(log) {
		hi = len(log)
	}

	return log[lo:hi], len(log), nil
}

// Get returns one run; a foreign or unknown id is the same miss.
func (s *InMemoryRunStore) Get(tenantID, id string) (AgentRun, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	for _, run := range s.items[tenantID] {
		if run.ID == id {
			return run, nil
		}
	}

	return AgentRun{}, ErrRunNotFound
}
