package tasks_test

import (
	"golang.org/x/crypto/bcrypt"

	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/webdevshayan/entityflow/apps/api/auth"
	"github.com/webdevshayan/entityflow/apps/api/tasks"
)

const testSecret = "test-signing-secret"

// mounted returns the tasks handler under test: the real auth middleware in
// front of the real handler, sharing one store the tests can inspect.
func mounted(t *testing.T) (http.Handler, *tasks.InMemoryStore) {
	t.Helper()

	store := tasks.NewInMemoryStore()

	mux := http.NewServeMux()
	mux.Handle("/api/tasks", auth.RequireAuth(testUsers, testSecret)(tasks.NewTasksHandler(store, nil)))
	mux.Handle("/api/tasks/", auth.RequireAuth(testUsers, testSecret)(tasks.NewTasksHandler(store, nil)))

	return mux, store
}

// testUsers backs RequireAuth in this package's tests: the middleware
// re-loads the identity per request, so every synthetic subject signs its
// token only after a matching user row exists.
var testUsers = auth.NewInMemoryUserStore()

// seededTestHash is generated at init — no credential literal lives in
// this file (gosec G101), and these seeded users never log in through it.
var seededTestHash = func() string {
	h, _ := bcrypt.GenerateFromPassword([]byte("seed-only-password"), bcrypt.MinCost)
	return string(h)
}()

// ensureTestUser seeds the user a test token names (lazy, idempotent).
func ensureTestUser(t *testing.T, subject string) {
	t.Helper()

	if _, ok := testUsers.UserByID(subject); ok {
		return
	}
	if err := testUsers.AddUser(auth.User{
		ID: subject, Email: subject + "@test.local", PasswordHash: seededTestHash, Role: auth.RoleMember,
	}); err != nil {
		t.Fatalf("seed test user %s: %v", subject, err)
	}
}

func signToken(t *testing.T, subject string) string {
	t.Helper()
	ensureTestUser(t, subject)

	claims := jwt.RegisteredClaims{
		Subject:   subject,
		ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour)),
	}
	signed, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte(testSecret))
	if err != nil {
		t.Fatalf("sign token: %v", err)
	}

	return signed
}

func doJSON(t *testing.T, handler http.Handler, method, target, token, body string) *httptest.ResponseRecorder {
	t.Helper()

	req := httptest.NewRequest(method, target, strings.NewReader(body))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	return rec
}

// mustCreate posts a valid record and fails the test on any non-created
// status, returning the decoded body.
func mustCreate(t *testing.T, handler http.Handler, token, method, target, body string) map[string]any {
	t.Helper()

	rec := doJSON(t, handler, method, target, token, body)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create %s status = %d, want 201 (body: %s)", target, rec.Code, rec.Body.String())
	}

	var created map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatalf("created record is not a JSON object: %v", err)
	}

	return created
}

// TestTasksActivityFeed: tasks file against any entity via entity_type +
// entity_id; the list filters by the pair (the per-entity activity feed),
// by type, and by status.
func TestTasksActivityFeed(t *testing.T) {
	handler, _ := mounted(t)
	token := signToken(t, "tenant-a")

	call := mustCreate(t, handler, token, http.MethodPost, "/api/tasks",
		`{"type":"call","subject":"Intro call with Acme","due_date":"2026-03-15","assigned_to":"ada","entity_type":"lead","entity_id":"lead-1"}`)
	note := mustCreate(t, handler, token, http.MethodPost, "/api/tasks",
		`{"type":"note","subject":"Discovery notes","entity_type":"lead","entity_id":"lead-1"}`)
	other := mustCreate(t, handler, token, http.MethodPost, "/api/tasks",
		`{"type":"email","subject":"Proposal sent","entity_type":"deal","entity_id":"deal-1"}`)

	if call["status"] != "open" {
		t.Errorf("default status = %v, want open", call["status"])
	}

	// The lead-1 activity feed: only the two lead-filed tasks.
	rec := doJSON(t, handler, http.MethodGet, "/api/tasks?entity_type=lead&entity_id=lead-1", token, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("feed status = %d, want 200", rec.Code)
	}
	var page struct {
		Data []map[string]any `json:"data"`
		Meta map[string]int   `json:"meta"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
		t.Fatalf("decode feed: %v", err)
	}
	if len(page.Data) != 2 || page.Meta["total"] != 2 {
		t.Fatalf("feed rows = %d (total %d), want 2", len(page.Data), page.Meta["total"])
	}
	for _, row := range page.Data {
		if row["entity_id"] != "lead-1" {
			t.Errorf("feed row entity_id = %v, want lead-1", row["entity_id"])
		}
	}

	// Status filter + a complete transition.
	taskID, _ := note["id"].(string)
	rec = doJSON(t, handler, http.MethodPatch, "/api/tasks/"+taskID, token, `{"status":"done"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("complete task status = %d, want 200", rec.Code)
	}
	rec = doJSON(t, handler, http.MethodGet, "/api/tasks?status=open", token, "")
	if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
		t.Fatalf("decode open list: %v", err)
	}
	if len(page.Data) != 2 {
		t.Fatalf("open tasks = %d, want 2 (call + email)", len(page.Data))
	}

	// Junk filters are 422s.
	for _, target := range []string{
		"/api/tasks?type=fax",
		"/api/tasks?status=archived",
		"/api/tasks?entity_type=spaceship",
	} {
		rec := doJSON(t, handler, http.MethodGet, target, token, "")
		if rec.Code != http.StatusUnprocessableEntity {
			t.Errorf("%s status = %d, want 422", target, rec.Code)
		}
	}

	_ = other
}

// TestTaskValidation: junk type, blank subject, and bad due dates are 422s.
func TestTaskValidation(t *testing.T) {
	handler, _ := mounted(t)
	token := signToken(t, "tenant-a")

	for _, tc := range []struct {
		name string
		body string
	}{
		{name: "junk type", body: `{"type":"smoke-signal","subject":"Hi"}`},
		{name: "blank subject", body: `{"type":"call","subject":"   "}`},
		{name: "bad due date", body: `{"type":"call","subject":"Hi","due_date":"15/03/2026"}`},
		{name: "oversized subject", body: `{"type":"call","subject":"` + strings.Repeat("x", 201) + `"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := doJSON(t, handler, http.MethodPost, "/api/tasks", token, tc.body)
			if rec.Code != http.StatusUnprocessableEntity {
				t.Errorf("status = %d, want 422", rec.Code)
			}
		})
	}
}
