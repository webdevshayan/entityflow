package db

import (
	"context"
	"database/sql"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// TestSplitStatements is table-driven over the SQL text shapes migration
// files contain: plain statements, semicolons inside string literals,
// ” escapes, line comments, and block comments. A wrong split silently
// corrupts a migration, so every shape is pinned.
func TestSplitStatements(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want []string
	}{
		{
			name: "single statement without trailing semicolon",
			in:   "CREATE TABLE a (id TEXT)",
			want: []string{"CREATE TABLE a (id TEXT)"},
		},
		{
			name: "two simple statements",
			in:   "CREATE TABLE a (id TEXT); CREATE TABLE b (id TEXT);",
			want: []string{"CREATE TABLE a (id TEXT)", "CREATE TABLE b (id TEXT)"},
		},
		{
			name: "semicolon inside string literal stays",
			in:   "INSERT INTO a VALUES ('x;y'); INSERT INTO a VALUES ('z');",
			want: []string{"INSERT INTO a VALUES ('x;y')", "INSERT INTO a VALUES ('z')"},
		},
		{
			name: "escaped quote inside string literal stays",
			in:   "INSERT INTO a VALUES ('it''s; fine');",
			want: []string{"INSERT INTO a VALUES ('it''s; fine')"},
		},
		{
			name: "line comments are dropped",
			in:   "-- create users\nCREATE TABLE users (id TEXT);\n-- done",
			want: []string{"CREATE TABLE users (id TEXT)"},
		},
		{
			name: "block comments are dropped",
			in:   "/* header;\nspanning lines */ CREATE TABLE a (id TEXT);",
			want: []string{"CREATE TABLE a (id TEXT)"},
		},
		{
			name: "semicolon inside block comment ignored",
			in:   "/* a;b;c */ CREATE TABLE a (id TEXT);",
			want: []string{"CREATE TABLE a (id TEXT)"},
		},
		{
			name: "empty and whitespace-only input",
			in:   "  \n\t ",
			want: nil,
		},
		{
			name: "comment-only input",
			in:   "-- nothing here\n/* nor here */",
			want: nil,
		},
		{
			name: "double-quoted identifier with semicolon stays",
			in:   `CREATE TABLE "weird;name" (id TEXT);`,
			want: []string{`CREATE TABLE "weird;name" (id TEXT)`},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := splitStatements(tt.in)
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("splitStatements() = %#v, want %#v", got, tt.want)
			}
		})
	}
}

// newTestDatabase opens a fresh local file database for one test.
func newTestDatabase(t *testing.T) *sql.DB {
	t.Helper()

	dsn := "file:" + filepath.Join(t.TempDir(), "entityflow-migrate.db")
	database, err := Open(Config{URL: dsn})
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	t.Cleanup(func() { _ = database.Close() })

	return database
}

// tableExists reports whether the named table exists in the database.
func tableExists(t *testing.T, database *sql.DB, name string) bool {
	t.Helper()

	var count int
	err := database.QueryRow(
		"SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = ?", name).Scan(&count)
	if err != nil {
		t.Fatalf("table lookup for %q error = %v", name, err)
	}

	return count == 1
}

// TestMigrateCreatesSchemaAndIsIdempotent is the core migration contract:
// one run creates every documented table, a second run is a clean no-op,
// and schema_migrations records exactly the applied versions.
func TestMigrateCreatesSchemaAndIsIdempotent(t *testing.T) {
	database := newTestDatabase(t)

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	if err := Migrate(ctx, database); err != nil {
		t.Fatalf("first Migrate() error = %v", err)
	}

	for _, table := range []string{
		"users", "leads", "upload_batches",
		"entity_suggestions", "merged_entities", "schema_migrations",
	} {
		if !tableExists(t, database, table) {
			t.Fatalf("table %q missing after first migration", table)
		}
	}

	// Second run must be a no-op: no error, no duplicate rows.
	if err := Migrate(ctx, database); err != nil {
		t.Fatalf("second Migrate() error = %v (idempotency broken)", err)
	}

	var applied int
	if err := database.QueryRowContext(ctx, "SELECT COUNT(*) FROM schema_migrations").Scan(&applied); err != nil {
		t.Fatalf("count schema_migrations error = %v", err)
	}
	// One row per embedded migration file, and not one more: the second
	// Migrate call must be a no-op. The count is derived from the embedded
	// files so adding migrations never breaks the idempotence assertion.
	names, err := migrationNames()
	if err != nil {
		t.Fatalf("migrationNames() error = %v", err)
	}
	if applied != len(names) {
		t.Fatalf("schema_migrations rows = %d, want %d (migration re-applied on second run)", applied, len(names))
	}
}

// TestMigrateRecordsTimestamp pins observability: each applied migration
// records its version and a parseable UTC timestamp.
func TestMigrateRecordsTimestamp(t *testing.T) {
	database := newTestDatabase(t)

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	if err := Migrate(ctx, database); err != nil {
		t.Fatalf("Migrate() error = %v", err)
	}

	var version, appliedAt string
	err := database.QueryRowContext(ctx,
		"SELECT version, applied_at FROM schema_migrations LIMIT 1").Scan(&version, &appliedAt)
	if err != nil {
		t.Fatalf("read schema_migrations error = %v", err)
	}
	if !strings.HasPrefix(version, "0001") {
		t.Fatalf("version = %q, want the 0001 prefix", version)
	}
	if _, err := time.Parse(time.RFC3339, appliedAt); err != nil {
		t.Fatalf("applied_at %q is not RFC3339: %v", appliedAt, err)
	}
}

// TestMigratedSchemaAcceptsWrites proves the created schema is usable with
// the application's access pattern: a tenant-scoped lead insert and read.
func TestMigratedSchemaAcceptsWrites(t *testing.T) {
	database := newTestDatabase(t)

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	if err := Migrate(ctx, database); err != nil {
		t.Fatalf("Migrate() error = %v", err)
	}

	now := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err := database.ExecContext(ctx,
		"INSERT INTO leads (id, tenant_id, name, company, email, notes, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)",
		"lead-1", "tenant-1", "Ada", "Analytical Engines", "ada@example.com", "", now, now); err != nil {
		t.Fatalf("insert lead error = %v", err)
	}

	var name string
	if err := database.QueryRowContext(ctx,
		"SELECT name FROM leads WHERE tenant_id = ? AND id = ?", "tenant-1", "lead-1").Scan(&name); err != nil {
		t.Fatalf("read lead error = %v", err)
	}
	if name != "Ada" {
		t.Fatalf("name = %q, want Ada", name)
	}
}
