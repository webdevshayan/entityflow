package leads

import (
	"database/sql"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/webdevshayan/entityflow/apps/api/internal/ids"
)

// SQLStore persists leads in the configured libSQL database (Turso in
// production, a local SQLite file through the same driver in development).
// It implements Store with parameterized SQL only, and every query filters
// by tenant_id — the structural tenant scoping the in-memory store got from
// its per-tenant map, kept literal here so tenant isolation is enforced in
// every statement, never remembered between calls.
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

// leadColumns is the canonical projection every lead query shares, so a
// column can never drift between read paths.
const leadColumns = "id, tenant_id, name, company, email, notes, created_at, updated_at"

// scanner is satisfied by both *sql.Row and *sql.Rows.
type scanner interface {
	Scan(dest ...any) error
}

// scanLead reads one row in the canonical column order, parsing the two
// RFC3339Nano timestamps the store writes.
func scanLead(row scanner) (Lead, error) {
	var lead Lead
	var createdAt, updatedAt string
	if err := row.Scan(&lead.ID, &lead.TenantID, &lead.Name, &lead.Company,
		&lead.Email, &lead.Notes, &createdAt, &updatedAt); err != nil {
		return Lead{}, err
	}

	createdAtTime, err := parseTime(createdAt)
	if err != nil {
		return Lead{}, fmt.Errorf("parse created_at: %w", err)
	}
	updatedAtTime, err := parseTime(updatedAt)
	if err != nil {
		return Lead{}, fmt.Errorf("parse updated_at: %w", err)
	}
	lead.CreatedAt = createdAtTime
	lead.UpdatedAt = updatedAtTime

	return lead, nil
}

// Create stores a new lead with a fresh id and timestamps, or returns
// ErrTenantFull when the tenant is at maxLeadsPerTenant. The quota check
// is a count plus an insert, not one atomic step: two concurrent creates
// for a tenant at the boundary can overshoot by one, the same residual
// window any count-based quota has, bounded and harmless for a memory
// protection bound.
func (s *SQLStore) Create(lead Lead) (Lead, error) {
	var count int
	if err := s.db.QueryRow(
		"SELECT COUNT(*) FROM leads WHERE tenant_id = ?", lead.TenantID,
	).Scan(&count); err != nil {
		return Lead{}, s.wrap("count tenant leads", err)
	}
	if count >= maxLeadsPerTenant {
		return Lead{}, ErrTenantFull
	}

	now := time.Now().UTC()
	lead.ID = ids.New()
	lead.CreatedAt = now
	lead.UpdatedAt = now

	if _, err := s.db.Exec(
		"INSERT INTO leads (id, tenant_id, name, company, email, notes, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)",
		lead.ID, lead.TenantID, lead.Name, lead.Company, lead.Email, lead.Notes,
		formatTime(now), formatTime(now),
	); err != nil {
		return Lead{}, s.wrap("insert lead", err)
	}

	return lead, nil
}

// CreateBatch persists every lead atomically (issue #39 fold-in): one
// transaction covers the quota re-check and every insert, so a failure
// anywhere in the batch rolls back to zero rows. Every row must carry the
// same tenant id; ids and timestamps are minted like Create and the
// returned slice mirrors the input order.
func (s *SQLStore) CreateBatch(batch []Lead) ([]Lead, error) {
	if len(batch) == 0 {
		return []Lead{}, nil
	}

	tenant := batch[0].TenantID
	for _, lead := range batch {
		if lead.TenantID != tenant {
			return nil, ErrMixedTenantBatch
		}
	}

	tx, err := s.db.Begin()
	if err != nil {
		return nil, s.wrap("begin batch transaction", err)
	}
	defer func() {
		if tx != nil {
			_ = tx.Rollback()
		}
	}()

	var count int
	if err := tx.QueryRow(
		"SELECT COUNT(*) FROM leads WHERE tenant_id = ?", tenant,
	).Scan(&count); err != nil {
		return nil, s.wrap("count tenant leads", err)
	}
	if count+len(batch) > maxLeadsPerTenant {
		return nil, ErrTenantFull
	}

	now := time.Now().UTC()
	persisted := make([]Lead, 0, len(batch))
	stmt, err := tx.Prepare(
		"INSERT INTO leads (id, tenant_id, name, company, email, notes, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)",
	)
	if err != nil {
		return nil, s.wrap("prepare batch insert", err)
	}
	defer func() { _ = stmt.Close() }()

	for _, lead := range batch {
		lead.ID = ids.New()
		lead.CreatedAt = now
		lead.UpdatedAt = now
		if _, err := stmt.Exec(
			lead.ID, lead.TenantID, lead.Name, lead.Company, lead.Email, lead.Notes,
			formatTime(now), formatTime(now),
		); err != nil {
			return nil, s.wrap("insert lead", err)
		}
		persisted = append(persisted, lead)
	}

	if err := tx.Commit(); err != nil {
		return nil, s.wrap("commit batch", err)
	}
	tx = nil

	return persisted, nil
}

// List returns one page of the tenant's leads, newest first, plus the total
// count across all pages. The clamps are identical to the in-memory store's
// so hostile page and limit values behave the same on both implementations.
func (s *SQLStore) List(tenantID string, page, limit int) ([]Lead, int, error) {
	var total int
	if err := s.db.QueryRow(
		"SELECT COUNT(*) FROM leads WHERE tenant_id = ?", tenantID,
	).Scan(&total); err != nil {
		return nil, 0, s.wrap("count tenant leads", err)
	}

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

	offset := (page - 1) * limit
	if offset > total {
		offset = total
	}

	rows, err := s.db.Query(
		"SELECT "+leadColumns+" FROM leads WHERE tenant_id = ? ORDER BY rowid DESC LIMIT ? OFFSET ?",
		tenantID, limit, offset,
	)
	if err != nil {
		return nil, 0, s.wrap("list leads", err)
	}
	defer func() { _ = rows.Close() }()

	items := make([]Lead, 0, limit)
	for rows.Next() {
		lead, err := scanLead(rows)
		if err != nil {
			return nil, 0, s.wrap("scan lead", err)
		}
		items = append(items, lead)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, s.wrap("iterate leads", err)
	}

	return items, total, nil
}

// Get returns the tenant's lead with the given id, or ErrNotFound. Other
// tenants' ids answer ErrNotFound too — 404, never 403 — so ids stay
// non-enumerable.
func (s *SQLStore) Get(tenantID, id string) (Lead, error) {
	lead, err := scanLead(s.db.QueryRow(
		"SELECT "+leadColumns+" FROM leads WHERE tenant_id = ? AND id = ?",
		tenantID, id,
	))
	if errors.Is(err, sql.ErrNoRows) {
		return Lead{}, ErrNotFound
	}
	if err != nil {
		return Lead{}, s.wrap("get lead", err)
	}

	return lead, nil
}

// Update applies exactly the present fields of patch to the tenant's lead
// — a present empty string clears that field — or returns ErrNotFound. The
// read-modify-write mirrors the in-memory semantics; the final UPDATE is
// tenant-scoped and reports zero rows when the lead vanished mid-flight.
func (s *SQLStore) Update(tenantID, id string, patch LeadPatch) (Lead, error) {
	lead, err := s.Get(tenantID, id)
	if err != nil {
		return Lead{}, err
	}

	if patch.Name != nil {
		lead.Name = *patch.Name
	}
	if patch.Company != nil {
		lead.Company = *patch.Company
	}
	if patch.Email != nil {
		lead.Email = *patch.Email
	}
	if patch.Notes != nil {
		lead.Notes = *patch.Notes
	}
	lead.UpdatedAt = time.Now().UTC()

	res, err := s.db.Exec(
		"UPDATE leads SET name = ?, company = ?, email = ?, notes = ?, updated_at = ? WHERE tenant_id = ? AND id = ?",
		lead.Name, lead.Company, lead.Email, lead.Notes, formatTime(lead.UpdatedAt), tenantID, id,
	)
	if err != nil {
		return Lead{}, s.wrap("update lead", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return Lead{}, ErrNotFound
	}

	return lead, nil
}

// Delete removes the tenant's lead with the given id, or returns
// ErrNotFound for unknown and foreign ids alike.
func (s *SQLStore) Delete(tenantID, id string) error {
	res, err := s.db.Exec("DELETE FROM leads WHERE tenant_id = ? AND id = ?", tenantID, id)
	if err != nil {
		return s.wrap("delete lead", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}

	return nil
}

// formatTime is the one serialization the store writes; timestamps are UTC
// with a fixed-width nanosecond fraction so lexicographic order equals
// chronological order — the property the keyset walk (ListCursor) needs.
// Historical rows written with the trimmed RFC3339Nano format still parse
// everywhere; within-one-second mis-ordering against those legacy rows is
// documented in docs/turso-migration-dry-run.md (production starts from a
// fresh Turso database, so no legacy rows exist there).
func formatTime(t time.Time) string {
	return t.UTC().Format("2006-01-02T15:04:05.000000000Z07:00")
}

// parseTime is the matching read side of formatTime.
func parseTime(raw string) (time.Time, error) {
	return time.Parse(time.RFC3339Nano, raw)
}

// wrap prefixes storage errors without including tenant or lead values.
func (s *SQLStore) wrap(op string, err error) error {
	return fmt.Errorf("leads store: %s failed: %w", op, err)
}

// ListCursor serves one keyset page of the tenant's leads, newest first,
// anchored on (created_at DESC, id DESC). cursor "" starts the walk; a
// malformed cursor is ErrInvalidCursor. The anchor rides the query as a
// string in the store's fixed-width format, so the comparison stays
// index-friendly text ordering rather than per-row date parsing.
func (s *SQLStore) ListCursor(tenantID, cursor string, limit int) ([]Lead, string, int, error) {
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

	var total int
	if err := s.db.QueryRow("SELECT COUNT(*) FROM leads WHERE tenant_id = ?", tenantID).Scan(&total); err != nil {
		return nil, "", 0, s.wrap("count tenant leads", err)
	}

	anchor := formatTime(anchorTS)

	rows, err := s.db.Query(
		"SELECT "+leadColumns+" FROM leads WHERE tenant_id = ? AND "+
			"(created_at < ? OR (created_at = ? AND id < ?)) "+
			"ORDER BY created_at DESC, id DESC LIMIT ?",
		tenantID, anchor, anchor, anchorID, limit,
	)
	if err != nil {
		return nil, "", 0, s.wrap("list leads cursor", err)
	}
	defer func() { _ = rows.Close() }()

	items := make([]Lead, 0, limit)
	for rows.Next() {
		lead, err := scanLead(rows)
		if err != nil {
			return nil, "", 0, s.wrap("scan lead", err)
		}
		items = append(items, lead)
	}
	if err := rows.Err(); err != nil {
		return nil, "", 0, s.wrap("iterate leads", err)
	}

	next := ""
	if len(items) == limit {
		last := items[len(items)-1]
		next = EncodeCursor(last.CreatedAt, last.ID)
	}

	return items, next, total, nil
}
