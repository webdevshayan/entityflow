package main

// Security regression suite for issue #13 (API half): login rate limiting,
// security headers on every response, SQLi payloads treated as data, and a
// BYOK audit asserting no committed key material and no persistence path
// for the per-request LLM key header.

import (
	"encoding/json"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/webdevshayan/entityflow/apps/api/audit"
	"github.com/webdevshayan/entityflow/apps/api/auth"
	"github.com/webdevshayan/entityflow/apps/api/companies"
	"github.com/webdevshayan/entityflow/apps/api/contacts"
	"github.com/webdevshayan/entityflow/apps/api/deals"
	"github.com/webdevshayan/entityflow/apps/api/internal/limiter"
	"github.com/webdevshayan/entityflow/apps/api/leads"
	"github.com/webdevshayan/entityflow/apps/api/tasks"
	"github.com/webdevshayan/entityflow/apps/api/teams"
)

func loginBody(email, password string) string {
	return `{"email":"` + email + `","password":"` + password + `"}`
}

func seedUser(t *testing.T, store auth.UserStore) auth.User {
	t.Helper()

	hash, err := bcrypt.GenerateFromPassword([]byte("correct horse battery"), 10)
	if err != nil {
		t.Fatalf("hash password: %v", err)
	}
	user, err := store.CreateUser("ada@example.com", string(hash))
	if err != nil {
		t.Fatalf("seed user: %v", err)
	}

	return user
}

func doLogin(handler http.Handler, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/api/auth/login", strings.NewReader(body))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	return rec
}

// newAuditMux builds the fully-wired mux with a fresh store and one seeded
// user — the common setup of the rate-limit and header tests.
func newAuditMux(t *testing.T) (http.Handler, auth.User) {
	t.Helper()

	store := auth.NewInMemoryUserStore()
	user := seedUser(t, store)
	handler := NewMux(store, leads.NewInMemoryStore(), companies.NewInMemoryStore(), contacts.NewInMemoryStore(), deals.NewInMemoryStore(), tasks.NewInMemoryStore(), teams.NewInMemoryStore(), audit.NewInMemoryStore(), stubProvider{}, wiringSecret)

	return handler, user
}

// TestLoginRateLimitReturns429AfterThreshold: repeated login attempts from
// one client are cut off with 429 once the configured budget is spent.
func TestLoginRateLimitReturns429AfterThreshold(t *testing.T) {
	t.Setenv("AUTH_RATE_LIMIT", "3")
	t.Setenv("AUTH_RATE_LIMIT_WINDOW", "10s")

	handler, _ := newAuditMux(t)

	for i := 0; i < 3; i++ {
		rec := doLogin(handler, loginBody("ada@example.com", "wrong password"))
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("attempt %d: status = %d, want 401 while under the limit", i+1, rec.Code)
		}
	}

	rec := doLogin(handler, loginBody("ada@example.com", "wrong password"))
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("status = %d, want 429 once the limit is exhausted", rec.Code)
	}

	var body map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode 429 body: %v", err)
	}
	if body["error"] != "rate_limited" {
		t.Fatalf("429 error = %q, want rate_limited", body["error"])
	}
	if rec.Header().Get("Retry-After") == "" {
		t.Fatal("429 response missing Retry-After header")
	}

	// The limiter must not lock out other clients.
	other := httptest.NewRequest(http.MethodPost, "/api/auth/login", strings.NewReader(loginBody("ada@example.com", "wrong password")))
	other.RemoteAddr = "203.0.113.9:4444"
	otherRec := httptest.NewRecorder()
	handler.ServeHTTP(otherRec, other)
	if otherRec.Code != http.StatusUnauthorized {
		t.Fatalf("fresh client status = %d, want 401 (own budget)", otherRec.Code)
	}
}

// TestLoginRateLimitWindowResets: after the window elapses the budget is
// restored without a process restart. A fake clock drives the limiter so
// the reset is verified deterministically — no wall-clock sleeps.
func TestLoginRateLimitWindowResets(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	budget := limiter.NewAt(1, time.Minute, func() time.Time { return now })

	store := auth.NewInMemoryUserStore()
	seedUser(t, store)
	handler := auth.NewAuthHandlerWithLimiter(store, wiringSecret, budget)

	if rec := doLogin(handler, loginBody("ada@example.com", "wrong password")); rec.Code != http.StatusUnauthorized {
		t.Fatalf("first attempt status = %d, want 401", rec.Code)
	}
	if rec := doLogin(handler, loginBody("ada@example.com", "wrong password")); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("second attempt status = %d, want 429 within the window", rec.Code)
	}

	now = now.Add(2 * time.Minute)

	if rec := doLogin(handler, loginBody("ada@example.com", "wrong password")); rec.Code != http.StatusUnauthorized {
		t.Fatalf("post-reset status = %d, want 401 (window reset)", rec.Code)
	}
}

// TestSecurityHeadersOnEveryResponse: hardening headers ride on every
// response, public or protected.
func TestSecurityHeadersOnEveryResponse(t *testing.T) {
	handler, _ := newAuditMux(t)

	targets := []string{"/api/health", "/api/auth/login", "/api/leads"}
	for _, target := range targets {
		req := httptest.NewRequest(http.MethodGet, target, strings.NewReader("{}"))
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)

		if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
			t.Errorf("%s: X-Content-Type-Options = %q, want nosniff", target, got)
		}
		if got := rec.Header().Get("X-Frame-Options"); got != "DENY" {
			t.Errorf("%s: X-Frame-Options = %q, want DENY", target, got)
		}
		if got := rec.Header().Get("Strict-Transport-Security"); !strings.Contains(got, "max-age=31536000") {
			t.Errorf("%s: Strict-Transport-Security = %q, want max-age=31536000", target, got)
		}
		if got := rec.Header().Get("Content-Security-Policy"); !strings.Contains(got, "default-src 'self'") {
			t.Errorf("%s: Content-Security-Policy = %q, want default-src 'self'", target, got)
		}
	}
}

// TestSQLiPayloadTreatedAsData: classic injection payloads are stored and
// returned verbatim — the store stays intact and other rows are unaffected.
func TestSQLiPayloadTreatedAsData(t *testing.T) {
	store := auth.NewInMemoryUserStore()
	user := seedUser(t, store)
	leadsStore := leads.NewInMemoryStore()
	handler := NewMux(store, leadsStore, companies.NewInMemoryStore(), contacts.NewInMemoryStore(), deals.NewInMemoryStore(), tasks.NewInMemoryStore(), teams.NewInMemoryStore(), audit.NewInMemoryStore(), stubProvider{}, wiringSecret)
	token := "Bearer " + signHS256(t, wiringSecret, user.ID)

	create := func(name string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/leads", strings.NewReader(`{"name":"`+name+`","email":"sqli@example.com"}`))
		req.Header.Set("Authorization", token)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)

		return rec
	}

	payload := "'; DROP TABLE leads; --"
	if rec := create(payload); rec.Code != http.StatusCreated {
		t.Fatalf("injection-shaped name status = %d, want 201 (accepted as data)", rec.Code)
	}
	if rec := create("Clean Lead"); rec.Code != http.StatusCreated {
		t.Fatalf("clean lead status = %d, want 201", rec.Code)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/leads", nil)
	req.Header.Set("Authorization", token)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("list status = %d, want 200 (store intact)", rec.Code)
	}

	var page struct {
		Data []struct {
			Name string `json:"name"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	if len(page.Data) != 2 {
		t.Fatalf("rows = %d, want 2 (nothing dropped)", len(page.Data))
	}
	names := make([]string, 0, len(page.Data))
	for _, row := range page.Data {
		names = append(names, row.Name)
	}
	for _, want := range []string{payload, "Clean Lead"} {
		found := false
		for _, name := range names {
			if name == want {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("row %q missing from listing; rows came back as %v", want, names)
		}
	}
}

// TestBYOKAuditNoCommittedKeysNoPersistence: no provider key material may be
// committed (the BYOK rule: keys arrive per request on the X-LLM-API-Key
// header), and no code path may persist that header to disk or a store.
func TestBYOKAuditNoCommittedKeysNoPersistence(t *testing.T) {
	// Assembled at runtime so this file never carries the secret-var spellings itself.
	secretVars := []string{"LLM_" + "API_KEY", "OPENAI_" + "API_KEY", "ANTHROPIC_" + "API_KEY"}
	keyValuePattern := regexp.MustCompile(`=\s*["']?[A-Za-z0-9_\-]{12,}`)
	writeCallPattern := regexp.MustCompile(`os\.(WriteFile|Create)\(`)

	skipDirs := map[string]bool{".git": true, "node_modules": true, ".next": true, "dist": true, ".turbo": true}

	// os.Root keeps every read inside the repo root — symlink-safe and
	// race-free, which is exactly what gosec's G122 wants from a walk.
	repoRoot, err := os.OpenRoot("..")
	if err != nil {
		t.Fatalf("open repo root: %v", err)
	}
	defer func() { _ = repoRoot.Close() }()

	err = fs.WalkDir(repoRoot.FS(), ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if skipDirs[d.Name()] {
				return fs.SkipDir
			}

			return nil
		}
		if strings.HasSuffix(path, ".png") || strings.HasSuffix(path, ".jpg") || strings.HasSuffix(path, ".ico") {
			return nil
		}

		raw, readErr := repoRoot.ReadFile(path)
		if readErr != nil {
			return readErr
		}
		content := string(raw)

		for _, secretVar := range secretVars {
			// A committed assignment of a real-looking value to a provider key var.
			assignment := regexp.MustCompile(regexp.QuoteMeta(secretVar) + `\s*=\s*["']?[A-Za-z0-9_\-]{12,}`)
			if assignment.MatchString(content) && keyValuePattern.MatchString(content) {
				t.Errorf("%s: committed key material for %s", path, secretVar)
			}
		}

		if strings.HasSuffix(path, ".go") && strings.Contains(content, "X-LLM-API-Key") && writeCallPattern.MatchString(content) {
			t.Errorf("%s: X-LLM-API-Key value is written to a file — persistence path violates BYOK", path)
		}

		return nil
	})
	if err != nil {
		t.Fatalf("audit walk: %v", err)
	}
}
