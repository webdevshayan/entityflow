package leads

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"log"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/webdevshayan/entityflow/apps/api/internal/db"
)

// newTestSQLStore builds a SQLStore over a fresh, migrated local file
// database — the same file: path local development uses.
func newTestSQLStore(t *testing.T) *SQLStore {
	t.Helper()

	dsn := "file:" + filepath.Join(t.TempDir(), "entityflow-leads.db")
	database, err := db.Open(db.Config{URL: dsn})
	if err != nil {
		t.Fatalf("db.Open() error = %v", err)
	}
	t.Cleanup(func() { _ = database.Close() })

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := db.Migrate(ctx, database); err != nil {
		t.Fatalf("db.Migrate() error = %v", err)
	}

	return NewSQLStore(database, log.New(io.Discard, "", 0))
}

// leadOf builds a Lead input for tenant/name pairs in tests.
func leadOf(tenant, name string) Lead {
	return Lead{TenantID: tenant, Name: name, Company: "", Email: "", Notes: ""}
}

// TestSQLStoreCreateAssignsIDAndTimestamps pins the field-filling contract
// the in-memory Create provided: id and both timestamps are minted server
// side and returned on the struct.
func TestSQLStoreCreateAssignsIDAndTimestamps(t *testing.T) {
	store := newTestSQLStore(t)

	before := time.Now().UTC().Add(-time.Second)
	lead, err := store.Create(leadOf("tenant-1", "Ada Lovelace"))
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	if lead.ID == "" {
		t.Fatal("Create() returned an empty id")
	}
	if lead.TenantID != "tenant-1" || lead.Name != "Ada Lovelace" {
		t.Fatalf("Create() mutated tenant/name: %+v", lead)
	}
	if lead.CreatedAt.Before(before) || lead.UpdatedAt.Before(before) {
		t.Fatalf("timestamps predate the call: %+v", lead)
	}
	if !lead.CreatedAt.Equal(lead.UpdatedAt) {
		t.Fatalf("on create both timestamps must match: %+v", lead)
	}
	if _, err := time.Parse(time.RFC3339Nano, lead.CreatedAt.Format(time.RFC3339Nano)); err != nil {
		t.Fatalf("CreatedAt not RFC3339 parseable: %v", err)
	}
}

// TestSQLStoreListNewestFirstAndTotal covers the dashboard contract:
// newest first, total across all pages returned alongside the page slice.
func TestSQLStoreListNewestFirstAndTotal(t *testing.T) {
	store := newTestSQLStore(t)

	for _, name := range []string{"first", "second", "third"} {
		if _, err := store.Create(leadOf("tenant-1", name)); err != nil {
			t.Fatalf("Create(%q) error = %v", name, err)
		}
	}

	items, total, err := store.List("tenant-1", 1, 10)
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	if total != 3 {
		t.Fatalf("total = %d, want 3", total)
	}
	if len(items) != 3 {
		t.Fatalf("len(items) = %d, want 3", len(items))
	}
	wantOrder := []string{"third", "second", "first"}
	for i, want := range wantOrder {
		if items[i].Name != want {
			t.Fatalf("items[%d].Name = %q, want %q (newest first)", i, items[i].Name, want)
		}
	}
}

// TestSQLStoreListPagination covers page slicing: page 2 with limit 2
// yields only the third (oldest) lead and the full total.
func TestSQLStoreListPagination(t *testing.T) {
	store := newTestSQLStore(t)

	for _, name := range []string{"first", "second", "third"} {
		if _, err := store.Create(leadOf("tenant-1", name)); err != nil {
			t.Fatalf("Create(%q) error = %v", name, err)
		}
	}

	items, total, err := store.List("tenant-1", 2, 2)
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	if total != 3 {
		t.Fatalf("total = %d, want 3", total)
	}
	if len(items) != 1 || items[0].Name != "first" {
		t.Fatalf("page 2 = %+v, want only the oldest lead", items)
	}
}

// TestSQLStoreListClampsHostileInput pins the store-level defensive clamps:
// attacker-controlled page and limit must never panic or mis-slice, and the
// behavior must match the in-memory store exactly — including the empty
// far-page case, where the clamped offset lands past the total.
func TestSQLStoreListClampsHostileInput(t *testing.T) {
	store := newTestSQLStore(t)

	for _, name := range []string{"first", "second", "third"} {
		if _, err := store.Create(leadOf("tenant-1", name)); err != nil {
			t.Fatalf("Create(%q) error = %v", name, err)
		}
	}

	for _, tc := range []struct {
		name      string
		page      int
		limit     int
		wantItems int
	}{
		{name: "huge page clamps to a far empty page", page: 500000000, limit: 500000000, wantItems: 0},
		{name: "zero page and limit clamps to the first lead", page: 0, limit: 0, wantItems: 1},
		{name: "negative page and limit clamps to the first lead", page: -5, limit: -5, wantItems: 1},
		{name: "huge limit clamps to everything the tenant has", page: 1, limit: 1 << 30, wantItems: 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			items, total, err := store.List("tenant-1", tc.page, tc.limit)
			if err != nil {
				t.Fatalf("List(page=%d, limit=%d) error = %v", tc.page, tc.limit, err)
			}
			if total != 3 {
				t.Fatalf("total = %d, want 3", total)
			}
			if len(items) != tc.wantItems {
				t.Fatalf("len(items) = %d, want %d (in-memory parity)", len(items), tc.wantItems)
			}
		})
	}
}

// TestSQLStoreGetTenantIsolation is the authorization invariant: another
// tenant's id answers ErrNotFound (not a permission error) so ids stay
// non-enumerable, exactly like the in-memory store.
func TestSQLStoreGetTenantIsolation(t *testing.T) {
	store := newTestSQLStore(t)

	created, err := store.Create(leadOf("tenant-A", "secret lead"))
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	if _, err := store.Get("tenant-B", created.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Get(other tenant) error = %v, want ErrNotFound", err)
	}
	if _, err := store.Get("tenant-A", created.ID); err != nil {
		t.Fatalf("Get(own tenant) error = %v", err)
	}
	if _, err := store.Get("tenant-A", "missing-id"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Get(unknown id) error = %v, want ErrNotFound", err)
	}
}

// TestSQLStoreListTenantIsolation extends isolation to listings.
func TestSQLStoreListTenantIsolation(t *testing.T) {
	store := newTestSQLStore(t)

	if _, err := store.Create(leadOf("tenant-A", "A lead")); err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	items, total, err := store.List("tenant-B", 1, 10)
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	if total != 0 || len(items) != 0 {
		t.Fatalf("tenant-B saw tenant-A data: total=%d items=%+v", total, items)
	}
}

// TestSQLStoreUpdatePartialPatch pins PATCH semantics: only present fields
// change, an empty string clears the field, absent fields stay untouched,
// and UpdatedAt moves forward while CreatedAt stays fixed.
func TestSQLStoreUpdatePartialPatch(t *testing.T) {
	store := newTestSQLStore(t)

	created, err := store.Create(Lead{TenantID: "tenant-1", Name: "Original", Company: "ACME", Email: "ada@example.com", Notes: "v1"})
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	newName := "Updated"
	empty := ""
	patch := LeadPatch{Name: &newName, Email: &empty}
	updated, err := store.Update("tenant-1", created.ID, patch)
	if err != nil {
		t.Fatalf("Update() error = %v", err)
	}

	if updated.Name != "Updated" {
		t.Fatalf("Name = %q, want the patched value", updated.Name)
	}
	if updated.Email != "" {
		t.Fatalf("Email = %q, want cleared by empty-string patch", updated.Email)
	}
	if updated.Company != "ACME" || updated.Notes != "v1" {
		t.Fatalf("absent fields must stay untouched: %+v", updated)
	}
	if !updated.UpdatedAt.After(created.UpdatedAt) && !updated.UpdatedAt.Equal(created.UpdatedAt) {
		t.Fatalf("UpdatedAt must not go backwards: %v -> %v", created.UpdatedAt, updated.UpdatedAt)
	}
	if !updated.CreatedAt.Equal(created.CreatedAt) {
		t.Fatal("CreatedAt must never change on update")
	}

	// Re-read through Get to prove persistence, not just struct mutation.
	reread, err := store.Get("tenant-1", created.ID)
	if err != nil {
		t.Fatalf("Get() after update error = %v", err)
	}
	if reread.Name != "Updated" || reread.Email != "" {
		t.Fatalf("update did not persist: %+v", reread)
	}
}

// TestSQLStoreUpdateUnknownLead covers the 404 path for foreign/unknown ids.
func TestSQLStoreUpdateUnknownLead(t *testing.T) {
	store := newTestSQLStore(t)

	name := "nope"
	if _, err := store.Update("tenant-1", "missing-id", LeadPatch{Name: &name}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Update(unknown) error = %v, want ErrNotFound", err)
	}

	// Cross-tenant update must be invisible the same way.
	created, err := store.Create(leadOf("tenant-A", "A lead"))
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	if _, err := store.Update("tenant-B", created.ID, LeadPatch{Name: &name}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Update(other tenant) error = %v, want ErrNotFound", err)
	}
}

// TestSQLStoreDeleteRoundtrip covers delete, subsequent invisibility, and
// the ErrNotFound contract for unknown or foreign deletes.
func TestSQLStoreDeleteRoundtrip(t *testing.T) {
	store := newTestSQLStore(t)

	created, err := store.Create(leadOf("tenant-1", "to delete"))
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	if err := store.Delete("tenant-1", created.ID); err != nil {
		t.Fatalf("Delete() error = %v", err)
	}
	if _, err := store.Get("tenant-1", created.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Get() after delete error = %v, want ErrNotFound", err)
	}
	if err := store.Delete("tenant-1", created.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("double Delete() error = %v, want ErrNotFound", err)
	}
}

// TestSQLStoreTenantQuota pins the per-tenant bound (#24): the 1001st lead
// for one tenant answers ErrTenantFull while other tenants stay unaffected.
func TestSQLStoreTenantQuota(t *testing.T) {
	store := newTestSQLStore(t)

	var sb strings.Builder
	sb.WriteString("INSERT INTO leads (id, tenant_id, name, company, email, notes, created_at, updated_at) VALUES ")
	for i := 0; i < maxLeadsPerTenant; i++ {
		if i > 0 {
			sb.WriteByte(',')
		}
		n := strconv.Itoa(i)
		sb.WriteString("('id" + n + "', 'tenant-full', 'lead " + n +
			"', '', '', '', '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')")
	}
	if _, err := store.db.Exec(sb.String()); err != nil {
		t.Fatalf("bulk fixture insert error = %v", err)
	}

	if _, err := store.Create(leadOf("tenant-full", "one too many")); !errors.Is(err, ErrTenantFull) {
		t.Fatalf("Create() at quota error = %v, want ErrTenantFull", err)
	}
	if _, err := store.Create(leadOf("tenant-other", "fine")); err != nil {
		t.Fatalf("Create() for another tenant error = %v, want success", err)
	}
}

// The unused-parameter guard keeps database/sql referenced if helpers
// evolve; production paths own all real usage.
var _ = sql.ErrNoRows
