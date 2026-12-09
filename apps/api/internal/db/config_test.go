package db

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

// TestConfigFromEnv pins the env-var contract: DATABASE_URL and
// DATABASE_AUTH_TOKEN are read verbatim, and a missing URL yields an empty
// config rather than junk.
func TestConfigFromEnv(t *testing.T) {
	t.Run("unset yields empty config", func(t *testing.T) {
		t.Setenv("DATABASE_URL", "")
		t.Setenv("DATABASE_AUTH_TOKEN", "")

		cfg := ConfigFromEnv()
		if cfg.URL != "" || cfg.AuthToken != "" {
			t.Fatalf("ConfigFromEnv() = %+v, want empty config", cfg)
		}
	})

	t.Run("set values pass through verbatim", func(t *testing.T) {
		t.Setenv("DATABASE_URL", "file:/tmp/entityflow-test.db")
		t.Setenv("DATABASE_AUTH_TOKEN", "token-for-env-reading-test")

		cfg := ConfigFromEnv()
		if cfg.URL != "file:/tmp/entityflow-test.db" {
			t.Fatalf("URL = %q, want the env value", cfg.URL)
		}
		if cfg.AuthToken != "token-for-env-reading-test" {
			t.Fatalf("AuthToken not read from environment")
		}
	})
}

// TestOpenRejectsUnconfigured covers the fallback contract in main: an empty
// DATABASE_URL must be detectable so the app can fall back to in-memory
// stores instead of half-open database handles.
func TestOpenRejectsUnconfigured(t *testing.T) {
	_, err := Open(Config{})
	if !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("Open(empty) error = %v, want ErrNotConfigured", err)
	}
}

// TestOpenRejectsUnsupportedScheme guards against pointing DATABASE_URL at a
// non-libSQL backend (the previous architecture documented Postgres) — that
// must fail loudly, never silently misroute to another driver.
func TestOpenRejectsUnsupportedScheme(t *testing.T) {
	for _, url := range []string{
		"postgresql://user:password@host:5432/entityflow",
		"mysql://user@host/db",
		"://not-a-url",
		"random-scheme://whatever",
	} {
		_, err := Open(Config{URL: url})
		if !errors.Is(err, ErrUnsupportedScheme) {
			t.Fatalf("Open(%q) error = %v, want ErrUnsupportedScheme", url, err)
		}
	}
}

// TestOpenRemoteRequiresToken pins the credential contract: every remote
// scheme needs DATABASE_AUTH_TOKEN, and the error must never echo the URL
// (the hostname is infrastructure detail, not something for logs).
func TestOpenRemoteRequiresToken(t *testing.T) {
	for _, url := range []string{
		"libsql://entityflow-example.turso.io",
		"https://entityflow-example.turso.io",
		"wss://entityflow-example.turso.io",
	} {
		_, err := Open(Config{URL: url})
		if !errors.Is(err, ErrAuthTokenRequired) {
			t.Fatalf("Open(%q) without token error = %v, want ErrAuthTokenRequired", url, err)
		}
		if strings.Contains(err.Error(), "turso") {
			t.Fatalf("error text must not echo the database URL, got %q", err.Error())
		}
	}
}

// TestOpenFileURL exercises the local development path end to end: a file:
// URL must open, ping, and write through the libsql connector delegating to
// the registered pure-Go sqlite driver.
func TestOpenFileURL(t *testing.T) {
	dsn := "file:" + filepath.Join(t.TempDir(), "entityflow-open.db")

	database, err := Open(Config{URL: dsn})
	if err != nil {
		t.Fatalf("Open(file DSN) error = %v", err)
	}
	defer func() { _ = database.Close() }()

	if err := database.Ping(); err != nil {
		t.Fatalf("Ping() error = %v", err)
	}
	if _, err := database.Exec("CREATE TABLE probe_open (id TEXT PRIMARY KEY)"); err != nil {
		t.Fatalf("Exec() error = %v", err)
	}
}
