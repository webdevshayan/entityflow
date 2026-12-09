// Package audit is the append-only mutation ledger for CRM and agent
// changes (issue #64): every mutation records who (actor), what (action +
// entity), when (created_at) and the before/after snapshots. Rows are
// tenant-scoped like every other table; nothing ever deletes or updates a
// row — it is a ledger, not a state store.
package audit

import (
	"encoding/json"
	"errors"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/webdevshayan/entityflow/apps/api/internal/ids"
)

// Entry is one recorded mutation.
type Entry struct {
	ID         string          `json:"id"`
	TenantID   string          `json:"tenant_id"`
	ActorID    string          `json:"actor_id"`
	Action     string          `json:"action"`
	EntityType string          `json:"entity_type"`
	EntityID   string          `json:"entity_id"`
	Before     json.RawMessage `json:"before"`
	After      json.RawMessage `json:"after"`
	CreatedAt  time.Time       `json:"created_at"`
}

// Store persists audit entries. Implementations: InMemoryStore (tests,
// token-less local dev) and SQLStore (libSQL/Turso — the durable ledger).
type Store interface {
	Append(entry Entry) (Entry, error)
	List(tenantID string, limit int) ([]Entry, int, error)
}

// maxEntriesPerTenant bounds the in-memory ledger per tenant; appending
// beyond the cap retires the oldest rows first.
const maxEntriesPerTenant = 1000

// maxListLimit bounds one listing page.
const maxListLimit = 100

// ErrNotFound is reserved for future single-row reads; List never misses.
var ErrNotFound = errors.New("audit entry not found")

// InMemoryStore is a process-local ledger guarded by a mutex, keyed by
// tenant so the tenant scope is structural.
type InMemoryStore struct {
	mu    sync.Mutex
	items map[string][]Entry
}

// NewInMemoryStore returns an empty, ready-to-use ledger.
func NewInMemoryStore() *InMemoryStore {
	return &InMemoryStore{items: make(map[string][]Entry)}
}

// Append records one mutation, stamping id and timestamp. Nil snapshots
// normalize to {} so every stored row is valid JSON on the way back out
// (json.RawMessage(nil) marshals fine but round-trips through the SQL
// TEXT column as an empty string, which is invalid JSON).
func (s *InMemoryStore) Append(entry Entry) (Entry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	entry = normalizeSnapshots(entry)

	log := s.items[entry.TenantID]
	if len(log) >= maxEntriesPerTenant {
		log = log[1:]
	}
	entry.ID = ids.New()
	entry.CreatedAt = time.Now().UTC()
	s.items[entry.TenantID] = append(log, entry)

	return entry, nil
}

// normalizeSnapshots replaces nil snapshot payloads with empty JSON objects.
func normalizeSnapshots(entry Entry) Entry {
	if len(entry.Before) == 0 {
		entry.Before = json.RawMessage("{}")
	}
	if len(entry.After) == 0 {
		entry.After = json.RawMessage("{}")
	}

	return entry
}

// List returns the tenant's newest-first ledger page plus the total count.
// limit is clamped to [1, maxListLimit].
func (s *InMemoryStore) List(tenantID string, limit int) ([]Entry, int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	log := make([]Entry, len(s.items[tenantID]))
	copy(log, s.items[tenantID])
	sort.Slice(log, func(i, j int) bool {
		return log[i].CreatedAt.After(log[j].CreatedAt)
	})

	if limit < 1 {
		limit = 1
	}
	if limit > maxListLimit {
		limit = maxListLimit
	}
	if len(log) > limit {
		log = log[:limit]
	}

	return log, len(s.items[tenantID]), nil
}

// Recorder is the nil-safe record seam the HTTP handlers use. A nil store
// (or a nil *Recorder) makes Record a no-op so token-less local runs and
// focused package tests keep working without a ledger.
type Recorder struct {
	store Store

	// appendFailures counts ledger appends that failed since process
	// start. Record is advisory by design — failures never break the
	// mutation path — but they must stay measurable so ledger gaps
	// cannot hide (review round 2, minor #2).
	appendFailures atomic.Int64
}

// NewRecorder wires a recorder over the store.
func NewRecorder(store Store) *Recorder {
	return &Recorder{store: store}
}

// Record writes one entry. Append failures never bubble into the mutation
// path — the ledger is advisory, not transactional — and every failure is
// counted in AppendFailures.
func (r *Recorder) Record(entry Entry) {
	if r == nil || r.store == nil {
		return
	}

	if _, err := r.store.Append(entry); err != nil {
		r.appendFailures.Add(1)
	}
}

// AppendFailures reports how many ledger appends have failed since process
// start. A nil recorder is a no-op seam, so it reports zero.
func (r *Recorder) AppendFailures() int64 {
	if r == nil {
		return 0
	}

	return r.appendFailures.Load()
}

// compile-time guard: *Recorder satisfies the crm.Auditor shape by virtue
// of Record being a method on the pointer type.
var _ interface{ Record(Entry) } = (*Recorder)(nil)
