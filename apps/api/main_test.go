package main

import (
	"errors"
	"io"
	"log"
	"path/filepath"
	"testing"
	"time"

	"github.com/webdevshayan/entityflow/apps/api/auth"
	"github.com/webdevshayan/entityflow/apps/api/internal/db"
	"github.com/webdevshayan/entityflow/apps/api/internal/llm"
	"github.com/webdevshayan/entityflow/apps/api/leads"
	"github.com/webdevshayan/entityflow/apps/api/teams"
)

// TestPortFromEnv is table-driven: one row per PORT parsing behavior.
func TestPortFromEnv(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want int
	}{
		{name: "empty falls back to 8080", raw: "", want: 8080},
		{name: "valid port passes through", raw: "3000", want: 3000},
		{name: "junk falls back to 8080", raw: "8080; rm -rf /", want: 8080},
		{name: "out of range falls back to 8080", raw: "99999", want: 8080},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := portFromEnv(tt.raw); got != tt.want {
				t.Errorf("portFromEnv(%q) = %d, want %d", tt.raw, got, tt.want)
			}
		})
	}
}

// TestServerTimeoutBudget pins the deadline invariant that keeps
// slow-but-successful chat replies deliverable: the server's write deadline
// must cover a full body read plus one provider call plus slack — otherwise
// http.Server kills valid responses mid-write — while idle connections are
// still reaped on their own schedule.
func TestServerTimeoutBudget(t *testing.T) {
	worstCase := readTimeout + llm.DefaultTimeout
	if writeTimeout <= worstCase {
		t.Fatalf("writeTimeout %s must strictly exceed the worst case (readTimeout %s + provider timeout %s) or valid chat responses are killed mid-write", writeTimeout, readTimeout, llm.DefaultTimeout)
	}
	if writeTimeout > worstCase+30*time.Second {
		t.Fatalf("writeTimeout %s far exceeds the worst case (%s) — shrink the slack so dead connections are not held open", writeTimeout, worstCase)
	}
	if idleTimeout <= writeTimeout {
		t.Fatalf("idleTimeout %s must exceed writeTimeout %s so an in-flight response is never reaped as idle", idleTimeout, writeTimeout)
	}
	if readHeaderTimeout >= readTimeout {
		t.Fatalf("readHeaderTimeout %s should stay below readTimeout %s so slowloris header dribble dies first", readHeaderTimeout, readTimeout)
	}
}

// TestStoresFromEnvInMemoryFallback pins the dev fallback contract: no
// DATABASE_URL → in-memory stores, no error, and a closer that is safe to
// call so both persistence modes share one shutdown path.
func TestStoresFromEnvInMemoryFallback(t *testing.T) {
	t.Setenv("DATABASE_URL", "")
	t.Setenv("DATABASE_AUTH_TOKEN", "")

	userStore, leadsStore, crmStore, teamsStore, auditStore, closer, err := storesFromEnv(log.New(io.Discard, "", 0))
	if err != nil {
		t.Fatalf("storesFromEnv() error = %v", err)
	}
	if _, ok := userStore.(*auth.InMemoryUserStore); !ok {
		_ = crmStore
		_ = teamsStore
		_ = auditStore
		_ = crmStore
		_ = teamsStore
		_ = auditStore
		t.Fatalf("user store type = %T, want *auth.InMemoryUserStore", userStore)
	}
	if _, ok := leadsStore.(*leads.InMemoryStore); !ok {
		t.Fatalf("leads store type = %T, want *leads.InMemoryStore", leadsStore)
	}
	if err := closer.Close(); err != nil {
		t.Fatalf("closer.Close() error = %v", err)
	}
}

// TestStoresFromEnvLibSQL exercises the persistence path with a local file:
// URL — SQL stores over a migrated database, and user + lead data that
// survive a full store rebuild (restart simulation).
func TestStoresFromEnvLibSQL(t *testing.T) {
	t.Setenv("DATABASE_URL", "file:"+filepath.Join(t.TempDir(), "entityflow-env.db"))
	t.Setenv("DATABASE_AUTH_TOKEN", "")

	logger := log.New(io.Discard, "", 0)
	userStore, leadsStore, crmStore, teamsStore, auditStore, closer, err := storesFromEnv(logger)
	if err != nil {
		t.Fatalf("storesFromEnv() error = %v", err)
	}
	t.Cleanup(func() { _ = closer.Close() })

	if _, ok := userStore.(*auth.SQLUserStore); !ok {
		t.Fatalf("user store type = %T, want *auth.SQLUserStore", userStore)
	}
	if _, ok := leadsStore.(*leads.SQLStore); !ok {
		t.Fatalf("leads store type = %T, want *leads.SQLStore", leadsStore)
	}
	if _, ok := teamsStore.(teams.Store); !ok || teamsStore == nil {
		t.Fatalf("teams store = %T, want a teams.Store implementation", teamsStore)
	}
	if auditStore == nil {
		t.Fatal("audit store is nil - the mutation ledger must be wired")
	}
	_ = crmStore

	if _, err := userStore.CreateUser("persist@example.com", "hash-survives-restarts"); err != nil {
		t.Fatalf("CreateUser() error = %v", err)
	}
	if _, err := leadsStore.Create(leads.Lead{TenantID: "tenant-1", Name: "persisted"}); err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	// Restart simulation: rebuild the persistence layer over the same URL;
	// migrations must be a no-op and the data must still be there.
	userStore2, leadsStore2, _, _, _, closer2, err := storesFromEnv(logger)
	if err != nil {
		t.Fatalf("storesFromEnv() after restart error = %v", err)
	}
	defer func() { _ = closer2.Close() }()

	if _, ok := userStore2.UserByEmail("persist@example.com"); !ok {
		t.Fatal("user did not survive the restart — persistence broken")
	}
	items, total, err := leadsStore2.List("tenant-1", 1, 10)
	if err != nil {
		t.Fatalf("List() after restart error = %v", err)
	}
	if total != 1 || len(items) != 1 || items[0].Name != "persisted" {
		t.Fatalf("lead did not survive the restart: total=%d items=%+v", total, items)
	}
}

// TestStoresFromEnvRemoteURLRequiresToken pins the fail-fast boot contract:
// a remote libsql:// URL without DATABASE_AUTH_TOKEN must refuse to boot
// with the credential-safe error, never a half-configured server.
func TestStoresFromEnvRemoteURLRequiresToken(t *testing.T) {
	t.Setenv("DATABASE_URL", "libsql://entityflow-example.turso.io")
	t.Setenv("DATABASE_AUTH_TOKEN", "")

	_, _, _, _, _, _, err := storesFromEnv(log.New(io.Discard, "", 0))
	if !errors.Is(err, db.ErrAuthTokenRequired) {
		t.Fatalf("storesFromEnv() error = %v, want db.ErrAuthTokenRequired", err)
	}
}
