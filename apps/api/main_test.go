package main

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"golang.org/x/crypto/bcrypt"

	"github.com/webdevshayan/entityflow/apps/api/audit"
	"github.com/webdevshayan/entityflow/apps/api/auth"
	"github.com/webdevshayan/entityflow/apps/api/companies"
	"github.com/webdevshayan/entityflow/apps/api/contacts"
	"github.com/webdevshayan/entityflow/apps/api/deals"
	"github.com/webdevshayan/entityflow/apps/api/internal/db"
	"github.com/webdevshayan/entityflow/apps/api/internal/llm"
	"github.com/webdevshayan/entityflow/apps/api/leads"
	"github.com/webdevshayan/entityflow/apps/api/tasks"
	"github.com/webdevshayan/entityflow/apps/api/teams"
)

// crmTestSecret signs the tokens the CRM wiring tests use, matching the
// secret the former crm package tests signed with.
const crmTestSecret = "test-signing-secret"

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

	userStore, leadsStore, companiesStore, contactsStore, dealsStore, tasksStore, teamsStore, auditStore, closer, err := storesFromEnv(log.New(io.Discard, "", 0))
	if err != nil {
		t.Fatalf("storesFromEnv() error = %v", err)
	}
	if _, ok := userStore.(*auth.InMemoryUserStore); !ok {
		_ = companiesStore
		_ = contactsStore
		_ = dealsStore
		_ = tasksStore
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
	userStore, leadsStore, companiesStore, contactsStore, dealsStore, tasksStore, teamsStore, auditStore, closer, err := storesFromEnv(logger)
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
	if teamsStore == nil {
		t.Fatal("teams store is nil - team persistence must be wired")
	}
	if auditStore == nil {
		t.Fatal("audit store is nil - the mutation ledger must be wired")
	}
	if companiesStore == nil || contactsStore == nil || dealsStore == nil || tasksStore == nil {
		t.Fatal("CRM entity stores are nil - the CRM surface must be wired")
	}

	if _, err := userStore.CreateUser("persist@example.com", "hash-survives-restarts"); err != nil {
		t.Fatalf("CreateUser() error = %v", err)
	}
	if _, err := leadsStore.Create(leads.Lead{TenantID: "tenant-1", Name: "persisted"}); err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	// Restart simulation: rebuild the persistence layer over the same URL;
	// migrations must be a no-op and the data must still be there.
	userStore2, leadsStore2, _, _, _, _, _, _, closer2, err := storesFromEnv(logger)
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

	_, _, _, _, _, _, _, _, _, err := storesFromEnv(log.New(io.Discard, "", 0))
	if !errors.Is(err, db.ErrAuthTokenRequired) {
		t.Fatalf("storesFromEnv() error = %v, want db.ErrAuthTokenRequired", err)
	}
}

// --- CRM wiring contract (moved from the dissolved crm package) ---
//
// These tests rebuild the mux exactly the way the server runs it —
// storesFromEnv's in-memory stores handed to NewMux, which mounts each
// per-entity handler behind auth.RequireAuth on the same route paths — so
// they pin the composed wiring, not just the individual handlers.

// crmTestUsers backs RequireAuth for the CRM wiring tests: the middleware
// re-loads the identity per request, so every synthetic subject signs its
// token only after a matching user row exists.
var crmTestUsers = auth.NewInMemoryUserStore()

// crmSeededTestHash is generated at init — no credential literal lives in
// this file (gosec G101), and these seeded users never log in through it.
var crmSeededTestHash = func() string {
	h, _ := bcrypt.GenerateFromPassword([]byte("seed-only-password"), bcrypt.MinCost)
	return string(h)
}()

// crmEnsureTestUser seeds the user a test token names (lazy, idempotent).
func crmEnsureTestUser(t *testing.T, subject string) {
	t.Helper()

	if _, ok := crmTestUsers.UserByID(subject); ok {
		return
	}
	if err := crmTestUsers.AddUser(auth.User{
		ID: subject, Email: subject + "@test.local", PasswordHash: crmSeededTestHash, Role: auth.RoleMember,
	}); err != nil {
		t.Fatalf("seed test user %s: %v", subject, err)
	}
}

func crmSignToken(t *testing.T, subject string) string {
	t.Helper()
	crmEnsureTestUser(t, subject)

	claims := jwt.RegisteredClaims{
		Subject:   subject,
		ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour)),
	}
	signed, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte(crmTestSecret))
	if err != nil {
		t.Fatalf("sign token: %v", err)
	}

	return signed
}

// crmMounted mirrors the wiring storesFromEnv + NewMux perform for the CRM
// surface: four fresh per-entity stores, one shared user store/secret, the
// real auth middleware in front of the real handlers.
func crmMounted(t *testing.T) http.Handler {
	t.Helper()

	return NewMux(
		crmTestUsers,
		leads.NewInMemoryStore(),
		companies.NewInMemoryStore(),
		contacts.NewInMemoryStore(),
		deals.NewInMemoryStore(),
		tasks.NewInMemoryStore(),
		teams.NewInMemoryStore(),
		audit.NewInMemoryStore(),
		stubProvider{},
		crmTestSecret,
	)
}

func crmDoJSON(t *testing.T, handler http.Handler, method, target, token, body string) *httptest.ResponseRecorder {
	t.Helper()

	req := httptest.NewRequest(method, target, strings.NewReader(body))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	return rec
}

// TestCRMRequireAuthOnAllRoutes: without a JWT, every CRM route answers 401
// invalid_token — no route may leak tenant data to an anonymous caller.
func TestCRMRequireAuthOnAllRoutes(t *testing.T) {
	handler := crmMounted(t)

	tests := []struct {
		name   string
		method string
		target string
	}{
		{name: "company create", method: http.MethodPost, target: "/api/companies"},
		{name: "company list", method: http.MethodGet, target: "/api/companies"},
		{name: "company get", method: http.MethodGet, target: "/api/companies/some-id"},
		{name: "company patch", method: http.MethodPatch, target: "/api/companies/some-id"},
		{name: "company delete", method: http.MethodDelete, target: "/api/companies/some-id"},
		{name: "contact create", method: http.MethodPost, target: "/api/contacts"},
		{name: "contact list", method: http.MethodGet, target: "/api/contacts"},
		{name: "contact get", method: http.MethodGet, target: "/api/contacts/some-id"},
		{name: "deal create", method: http.MethodPost, target: "/api/deals"},
		{name: "deal list", method: http.MethodGet, target: "/api/deals"},
		{name: "deal stage move", method: http.MethodPatch, target: "/api/deals/some-id/stage"},
		{name: "task create", method: http.MethodPost, target: "/api/tasks"},
		{name: "task list", method: http.MethodGet, target: "/api/tasks"},
		{name: "task get", method: http.MethodGet, target: "/api/tasks/some-id"},
		{name: "search", method: http.MethodGet, target: "/api/search?q=acme"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := crmDoJSON(t, handler, tt.method, tt.target, "", "{}")
			if rec.Code != http.StatusUnauthorized {
				t.Errorf("status = %d, want 401", rec.Code)
			}
			if got := strings.TrimSpace(rec.Body.String()); got != `{"error":"invalid_token"}` {
				t.Errorf("body = %q, want {\"error\":\"invalid_token\"}", got)
			}
		})
	}
}

// TestTenantIsolationAcrossResources: a foreign id 404s on get/patch/delete
// for every resource, so ids stay non-enumerable (ARCHITECTURE.md section 7).
func TestTenantIsolationAcrossResources(t *testing.T) {
	handler := crmMounted(t)
	tokenA := crmSignToken(t, "tenant-a")
	tokenB := crmSignToken(t, "tenant-b")

	company := crmMustCreate(t, handler, tokenA, http.MethodPost, "/api/companies", `{"name":"Acme"}`)
	contact := crmMustCreate(t, handler, tokenA, http.MethodPost, "/api/contacts", `{"name":"Ada"}`)
	deal := crmMustCreate(t, handler, tokenA, http.MethodPost, "/api/deals", `{"name":"Deal"}`)
	task := crmMustCreate(t, handler, tokenA, http.MethodPost, "/api/tasks", `{"type":"note","subject":"Note"}`)

	for _, tc := range []struct {
		name   string
		method string
		target string
		body   string
	}{
		{name: "company get", method: http.MethodGet, target: "/api/companies/" + company["id"].(string)},
		{name: "company patch", method: http.MethodPatch, target: "/api/companies/" + company["id"].(string)},
		{name: "company delete", method: http.MethodDelete, target: "/api/companies/" + company["id"].(string)},
		{name: "contact get", method: http.MethodGet, target: "/api/contacts/" + contact["id"].(string)},
		{name: "deal get", method: http.MethodGet, target: "/api/deals/" + deal["id"].(string)},
		{name: "deal stage move", method: http.MethodPatch, target: "/api/deals/" + deal["id"].(string) + "/stage", body: `{"stage":"won"}`},
		{name: "task get", method: http.MethodGet, target: "/api/tasks/" + task["id"].(string)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := tc.body
			if body == "" {
				body = "{}"
			}
			rec := crmDoJSON(t, handler, tc.method, tc.target, tokenB, body)
			if rec.Code != http.StatusNotFound {
				t.Errorf("foreign-id %s status = %d, want 404", tc.name, rec.Code)
			}
		})
	}
}

// crmMustCreate posts a valid record and fails the test on any non-created
// status, returning the decoded body.
func crmMustCreate(t *testing.T, handler http.Handler, token, method, target, body string) map[string]any {
	t.Helper()

	rec := crmDoJSON(t, handler, method, target, token, body)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create %s status = %d, want 201 (body: %s)", target, rec.Code, rec.Body.String())
	}

	var created map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatalf("created record is not a JSON object: %v", err)
	}

	return created
}
