package auth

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

// newTestSQLUserStore builds a SQLUserStore over a fresh, migrated local
// file database (the same file: path production-free local dev uses).
func newTestSQLUserStore(t *testing.T) *SQLUserStore {
	t.Helper()

	dsn := "file:" + filepath.Join(t.TempDir(), "entityflow-auth.db")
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

	return NewSQLUserStore(database, log.New(io.Discard, "", 0))
}

// TestSQLUserStoreCreateAndLookup covers the happy path: the stored record
// keeps the exact email, the verbatim bcrypt hash (never re-hashed, never
// logged), and a non-empty minted id.
func TestSQLUserStoreCreateAndLookup(t *testing.T) {
	store := newTestSQLUserStore(t)

	const hash = "$2a$10$hashhashhashhashhashhashhashhashhashhashhashhash"
	user, err := store.CreateUser("ada@example.com", hash)
	if err != nil {
		t.Fatalf("CreateUser() error = %v", err)
	}
	if user.ID == "" {
		t.Fatal("CreateUser() returned an empty id")
	}
	if user.Email != "ada@example.com" {
		t.Fatalf("Email = %q, want the stored value", user.Email)
	}

	found, ok := store.UserByEmail("ada@example.com")
	if !ok {
		t.Fatal("UserByEmail() missed a just-created user")
	}
	if found.ID != user.ID {
		t.Fatalf("id round-trip mismatch: %q vs %q", found.ID, user.ID)
	}
	if found.PasswordHash != hash {
		t.Fatal("PasswordHash must round-trip verbatim (bcrypt only)")
	}
}

// TestSQLUserStoreDuplicateEmail pins ErrEmailTaken on the second insert.
func TestSQLUserStoreDuplicateEmail(t *testing.T) {
	store := newTestSQLUserStore(t)

	if _, err := store.CreateUser("ada@example.com", "hash-one"); err != nil {
		t.Fatalf("first CreateUser() error = %v", err)
	}

	_, err := store.CreateUser("ada@example.com", "hash-two")
	if !errors.Is(err, ErrEmailTaken) {
		t.Fatalf("second CreateUser() error = %v, want ErrEmailTaken", err)
	}
}

// TestSQLUserStoreUnknownEmail covers the login path for unknown users.
func TestSQLUserStoreUnknownEmail(t *testing.T) {
	store := newTestSQLUserStore(t)

	if _, ok := store.UserByEmail("nobody@example.com"); ok {
		t.Fatal("UserByEmail() reported a user that was never created")
	}
}

// TestSQLUserStoreEmailCaseSensitivity documents the exact-match semantics:
// the in-memory store keyed a map by the raw email string, so SQL keeps
// BINARY collation — differently-cased addresses stay distinct records.
func TestSQLUserStoreEmailCaseSensitivity(t *testing.T) {
	store := newTestSQLUserStore(t)

	if _, err := store.CreateUser("Ada@Example.com", "hash-upper"); err != nil {
		t.Fatalf("CreateUser(upper) error = %v", err)
	}
	if _, err := store.CreateUser("ada@example.com", "hash-lower"); err != nil {
		t.Fatalf("CreateUser(lower) error = %v, want a distinct record (BINARY collation)", err)
	}
}

// TestSQLUserStoreFull pins the unauthenticated-registration bound: the
// store must refuse to grow past maxUsers with ErrUserStoreFull, so
// registration can never grow storage without a ceiling. The fixture fills
// the cap with one bulk statement of static literals (test-only; production
// code composes SQL exclusively from parameters).
func TestSQLUserStoreFull(t *testing.T) {
	store := newTestSQLUserStore(t)

	var sb strings.Builder
	sb.WriteString("INSERT INTO users (id, email, password_hash, created_at) VALUES ")
	for i := 0; i < maxUsers; i++ {
		if i > 0 {
			sb.WriteByte(',')
		}
		n := strconv.Itoa(i)
		sb.WriteString("('id" + n + "', 'filler" + n + "@example.com', 'hash', '2026-01-01T00:00:00Z')")
	}
	if _, err := store.db.Exec(sb.String()); err != nil {
		t.Fatalf("bulk fixture insert error = %v", err)
	}

	_, err := store.CreateUser("onemore@example.com", "hash")
	if !errors.Is(err, ErrUserStoreFull) {
		t.Fatalf("CreateUser() at cap error = %v, want ErrUserStoreFull", err)
	}
}

// The unused-parameter guard keeps database/sql referenced if helpers
// evolve; production paths own all real usage.
var _ = sql.ErrNoRows
