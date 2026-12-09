package audit

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"time"

	"github.com/webdevshayan/entityflow/apps/api/internal/ids"
)

// SQLStore persists the audit ledger in the configured libSQL database
// (Turso in production, a local SQLite file through the same driver in
// development). Parameterized SQL only; inserts are the only writes — the
// ledger is append-only by construction.
type SQLStore struct {
	db     *sql.DB
	logger *log.Logger
}

// NewSQLStore returns a store ready to use against a migrated database.
func NewSQLStore(database *sql.DB, logger *log.Logger) *SQLStore {
	if logger == nil {
		logger = log.Default()
	}

	return &SQLStore{db: database, logger: logger}
}

// Append records one mutation. Nil snapshots normalize to {} — the TEXT
// column must never hold an empty string, which is invalid JSON and would
// break the listing's re-marshal.
func (s *SQLStore) Append(entry Entry) (Entry, error) {
	entry = normalizeSnapshots(entry)
	entry.ID = ids.New()
	entry.CreatedAt = time.Now().UTC()

	if _, err := s.db.Exec(
		"INSERT INTO audit_log (id, tenant_id, actor_id, action, entity_type, entity_id, before_json, after_json, created_at) "+
			"VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)",
		entry.ID, entry.TenantID, entry.ActorID, entry.Action, entry.EntityType, entry.EntityID,
		string(entry.Before), string(entry.After), entry.CreatedAt.UTC().Format(fixedTimeLayout),
	); err != nil {
		return Entry{}, fmt.Errorf("audit store: append failed: %w", err)
	}

	return entry, nil
}

// List returns the tenant's newest-first ledger page plus the total count.
// The ORDER BY key is created_at DESC, id DESC so pages stay stable while
// rows share a timestamp; limit is clamped to [1, maxListLimit].
func (s *SQLStore) List(tenantID string, limit int) ([]Entry, int, error) {
	if limit < 1 {
		limit = 1
	}
	if limit > maxListLimit {
		limit = maxListLimit
	}

	rows, err := s.db.Query(
		"SELECT id, actor_id, action, entity_type, entity_id, before_json, after_json, created_at "+
			"FROM audit_log WHERE tenant_id = ? ORDER BY created_at DESC, id DESC LIMIT ?",
		tenantID, limit,
	)
	if err != nil {
		return nil, 0, fmt.Errorf("audit store: list failed: %w", err)
	}
	defer func() { _ = rows.Close() }()

	out := []Entry{}
	for rows.Next() {
		var entry Entry
		var before, after, createdAt string
		if err := rows.Scan(&entry.ID, &entry.ActorID, &entry.Action, &entry.EntityType,
			&entry.EntityID, &before, &after, &createdAt); err != nil {
			return nil, 0, fmt.Errorf("audit store: scan failed: %w", err)
		}
		entry.TenantID = tenantID
		entry.Before, entry.After = json.RawMessage(before), json.RawMessage(after)
		if ts, err := time.Parse(time.RFC3339Nano, createdAt); err == nil {
			entry.CreatedAt = ts
		}
		out = append(out, entry)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("audit store: rows failed: %w", err)
	}

	var total int
	if err := s.db.QueryRow("SELECT COUNT(*) FROM audit_log WHERE tenant_id = ?", tenantID).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("audit store: count failed: %w", err)
	}

	return out, total, nil
}

// compile-time guard: SQLStore must satisfy Store alongside InMemoryStore.
var (
	_ Store = (*SQLStore)(nil)
	_ Store = (*InMemoryStore)(nil)
)

// fixedTimeLayout writes UTC timestamps with a fixed-width nanosecond
// fraction so lexicographic order equals chronological order — the property
// the ledger's ORDER BY created_at DESC, id DESC walk needs.
const fixedTimeLayout = "2006-01-02T15:04:05.000000000Z07:00"
