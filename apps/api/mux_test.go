package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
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
	"github.com/webdevshayan/entityflow/apps/api/internal/llm"
	"github.com/webdevshayan/entityflow/apps/api/leads"
	"github.com/webdevshayan/entityflow/apps/api/tasks"
	"github.com/webdevshayan/entityflow/apps/api/teams"
)

const wiringSecret = "wiring-test-secret"

func signHS256(t *testing.T, secret, subject string) string {
	t.Helper()

	claims := jwt.RegisteredClaims{
		Subject:   subject,
		ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour)),
	}
	signed, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte(secret))
	if err != nil {
		t.Fatalf("sign token: %v", err)
	}

	return signed
}

// stubProvider keeps the wiring test honest without any real LLM call: the
// protection cases below never reach the chat handler.
type stubProvider struct{}

func (stubProvider) Complete(_ context.Context, _ []llm.Message, _ string) (string, error) {
	return "ok", nil
}

// TestAuthMiddlewareRoutes: /api/health and /api/auth/* are public; every
// other /api route requires a valid JWT.
func TestAuthMiddlewareRoutes(t *testing.T) {
	store := auth.NewInMemoryUserStore()

	hash, err := bcrypt.GenerateFromPassword([]byte("correct horse battery"), 10)
	if err != nil {
		t.Fatalf("hash password: %v", err)
	}
	user, err := store.CreateUser("ada@example.com", string(hash))
	if err != nil {
		t.Fatalf("seed user: %v", err)
	}

	handler := NewMux(store, leads.NewInMemoryStore(), companies.NewInMemoryStore(), contacts.NewInMemoryStore(), deals.NewInMemoryStore(), tasks.NewInMemoryStore(), teams.NewInMemoryStore(), audit.NewInMemoryStore(), stubProvider{}, wiringSecret)

	tests := []struct {
		name   string
		method string
		target string
		token  string
		body   string
		want   int
	}{
		{
			name: "health is public", method: http.MethodGet, target: "/api/health",
			want: http.StatusOK,
		},
		{
			name: "register is public", method: http.MethodPost, target: "/api/auth/register",
			body: `{"email":"new@example.com","password":"correct horse battery"}`,
			want: http.StatusCreated,
		},
		{
			name: "login is public", method: http.MethodPost, target: "/api/auth/login",
			body: `{"email":"ada@example.com","password":"correct horse battery"}`,
			want: http.StatusOK,
		},
		{
			name: "protected route rejects missing token", method: http.MethodGet, target: "/api/leads",
			want: http.StatusUnauthorized,
		},
		{
			name: "protected route rejects garbage token", method: http.MethodGet, target: "/api/leads",
			token: "Bearer garbage", want: http.StatusUnauthorized,
		},
		{
			name: "protected route rejects wrong-secret token", method: http.MethodGet, target: "/api/leads",
			token: "Bearer " + signHS256(t, "another-secret", user.ID), want: http.StatusUnauthorized,
		},
		{
			name: "protected route accepts valid token", method: http.MethodGet, target: "/api/leads",
			token: "Bearer " + signHS256(t, wiringSecret, user.ID), want: http.StatusOK,
		},
		{
			name: "upload route rejects missing token", method: http.MethodPost, target: "/api/leads/upload",
			want: http.StatusUnauthorized,
		},
		{
			name: "resolve route rejects missing token", method: http.MethodPost, target: "/api/resolve",
			want: http.StatusUnauthorized,
		},
		{
			name: "chat rejects missing token", method: http.MethodPost, target: "/api/chat",
			body: `{"message":"hello"}`,
			want: http.StatusUnauthorized,
		},
		{
			name: "chat rejects garbage token", method: http.MethodPost, target: "/api/chat",
			body: `{"message":"hello"}`, token: "Bearer garbage",
			want: http.StatusUnauthorized,
		},
		{
			name: "companies route rejects missing token", method: http.MethodGet, target: "/api/companies",
			want: http.StatusUnauthorized,
		},
		{
			name: "contacts route rejects missing token", method: http.MethodGet, target: "/api/contacts",
			want: http.StatusUnauthorized,
		},
		{
			name: "deals route rejects missing token", method: http.MethodGet, target: "/api/deals",
			want: http.StatusUnauthorized,
		},
		{
			name: "deal stage move rejects missing token", method: http.MethodPatch, target: "/api/deals/some-id/stage",
			body: `{"stage":"won"}`,
			want: http.StatusUnauthorized,
		},
		{
			name: "tasks route rejects missing token", method: http.MethodGet, target: "/api/tasks",
			want: http.StatusUnauthorized,
		},
		{
			name: "search route rejects missing token", method: http.MethodGet, target: "/api/search?q=acme",
			want: http.StatusUnauthorized,
		},
		{
			name: "agent run rejects missing token", method: http.MethodPost, target: "/api/agent/run",
			body: `{"agent":"lead-score"}`,
			want: http.StatusUnauthorized,
		},
		{
			name: "agent runs log rejects missing token", method: http.MethodGet, target: "/api/agent/runs",
			want: http.StatusUnauthorized,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(tt.method, tt.target, strings.NewReader(tt.body))
			if tt.token != "" {
				req.Header.Set("Authorization", tt.token)
			}
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if rec.Code != tt.want {
				t.Errorf("status = %d, want %d", rec.Code, tt.want)
			}
		})
	}
}

// TestExpensiveRoutesRateLimited: the CSV upload endpoint and the LLM resolve
// endpoint are per-client rate limited — the issue #13 hardening must cover
// the expensive routes too, not just login. The budget comes from env so the
// test can pin it at one request per window.
func TestExpensiveRoutesRateLimited(t *testing.T) {
	t.Setenv("UPLOAD_RATE_LIMIT", "1")
	t.Setenv("UPLOAD_RATE_LIMIT_WINDOW", "1m")
	t.Setenv("RESOLVE_RATE_LIMIT", "1")
	t.Setenv("RESOLVE_RATE_LIMIT_WINDOW", "1m")

	store := auth.NewInMemoryUserStore()
	hash, err := bcrypt.GenerateFromPassword([]byte("correct horse battery"), 10)
	if err != nil {
		t.Fatalf("hash password: %v", err)
	}
	user, err := store.CreateUser("ada@example.com", string(hash))
	if err != nil {
		t.Fatalf("seed user: %v", err)
	}

	handler := NewMux(store, leads.NewInMemoryStore(), companies.NewInMemoryStore(), contacts.NewInMemoryStore(), deals.NewInMemoryStore(), tasks.NewInMemoryStore(), teams.NewInMemoryStore(), audit.NewInMemoryStore(), stubProvider{}, wiringSecret)
	token := "Bearer " + signHS256(t, wiringSecret, user.ID)

	for _, path := range []string{"/api/resolve", "/api/leads/upload"} {
		t.Run(path, func(t *testing.T) {
			doPost := func() *httptest.ResponseRecorder {
				req := httptest.NewRequest(http.MethodPost, path, strings.NewReader("{}"))
				req.Header.Set("Authorization", token)
				req.Header.Set("Content-Type", "application/json")
				req.Header.Set("X-Forwarded-For", "203.0.113.7")
				rec := httptest.NewRecorder()
				handler.ServeHTTP(rec, req)
				return rec
			}

			first := doPost()
			if first.Code == http.StatusTooManyRequests {
				t.Fatalf("first request to %s must be within budget, got 429", path)
			}

			second := doPost()
			if second.Code != http.StatusTooManyRequests {
				t.Fatalf("second request to %s must be 429 once the budget is exhausted, got %d", path, second.Code)
			}
			if second.Header().Get("Retry-After") == "" {
				t.Fatal("the 429 response must carry a Retry-After hint")
			}
		})
	}
}

// TestCRMAndAgentRoutesWired: the CRM surface (companies, deals + stage
// move, tasks, search) and the agents dispatcher are reachable through the
// composed mux with a valid token — a wiring-level contract beyond the
// package tests, following the NewMux audit pattern.
func TestCRMAndAgentRoutesWired(t *testing.T) {
	store := auth.NewInMemoryUserStore()
	user := seedUserForWiring(t, store)
	handler := NewMux(store, leads.NewInMemoryStore(), companies.NewInMemoryStore(), contacts.NewInMemoryStore(), deals.NewInMemoryStore(), tasks.NewInMemoryStore(), teams.NewInMemoryStore(), audit.NewInMemoryStore(), stubProvider{}, wiringSecret)
	token := "Bearer " + signHS256(t, wiringSecret, user.ID)

	do := func(method, target, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, target, strings.NewReader(body))
		req.Header.Set("Authorization", token)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)

		return rec
	}

	rec := do(http.MethodPost, "/api/companies", `{"name":"Acme Corp","domain":"acme.com"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create company status = %d, want 201 (body: %s)", rec.Code, rec.Body.String())
	}
	var company struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &company); err != nil || company.ID == "" {
		t.Fatalf("created company has no id: %s", rec.Body.String())
	}

	rec = do(http.MethodPost, "/api/deals", `{"name":"Acme renewal","company_id":"`+company.ID+`","value_cents":120000,"close_date":"2026-06-30"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create deal status = %d, want 201", rec.Code)
	}
	var deal struct {
		ID    string `json:"id"`
		Stage string `json:"stage"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &deal); err != nil || deal.ID == "" {
		t.Fatalf("created deal has no id: %s", rec.Body.String())
	}
	if deal.Stage != "discovery" {
		t.Errorf("default stage = %q, want discovery", deal.Stage)
	}

	rec = do(http.MethodPatch, "/api/deals/"+deal.ID+"/stage", `{"stage":"qualified"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("stage move status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
	}

	rec = do(http.MethodPost, "/api/tasks", `{"type":"call","subject":"Discovery call","entity_type":"company","entity_id":"`+company.ID+`"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create task status = %d, want 201", rec.Code)
	}

	// The per-entity activity feed sees the task through the query filters.
	rec = do(http.MethodGet, "/api/tasks?entity_type=company&entity_id="+company.ID, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("activity feed status = %d, want 200", rec.Code)
	}
	var feed struct {
		Data []map[string]any `json:"data"`
		Meta map[string]int   `json:"meta"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &feed); err != nil || feed.Meta["total"] != 1 {
		t.Fatalf("activity feed = %+v, want exactly the seeded task", feed)
	}

	rec = do(http.MethodGet, "/api/search?q=acme", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("search status = %d, want 200", rec.Code)
	}
	var search struct {
		Results struct {
			Companies []map[string]any `json:"companies"`
		} `json:"results"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &search); err != nil || len(search.Results.Companies) != 1 {
		t.Fatalf("search companies = %+v, want the seeded company", search.Results.Companies)
	}

	rec = do(http.MethodPost, "/api/agent/run", `{"agent":"deal-risk"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("agent run status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
	}
	rec = do(http.MethodGet, "/api/agent/runs", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("agent runs list status = %d, want 200", rec.Code)
	}
	var runs struct {
		Meta map[string]int `json:"meta"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &runs); err != nil || runs.Meta["total"] != 1 {
		t.Fatalf("run log total = %+v, want 1", runs.Meta)
	}
}

// seedUserForWiring seeds one bcrypt user for the wiring test.
func seedUserForWiring(t *testing.T, store auth.UserStore) auth.User {
	t.Helper()

	hash, err := bcrypt.GenerateFromPassword([]byte("correct horse battery"), 10)
	if err != nil {
		t.Fatalf("hash password: %v", err)
	}
	user, err := store.CreateUser("wiring@example.com", string(hash))
	if err != nil {
		t.Fatalf("seed user: %v", err)
	}

	return user
}

// TestResolveSuggestionTransitionsRateLimited: merge and dismiss persist the
// review outcomes, so they sit behind the same per-tenant budget as the
// exact /api/resolve route (review round 2, minor #1). A fresh mux per
// subtest isolates the fixed-window budget.
func TestResolveSuggestionTransitionsRateLimited(t *testing.T) {
	t.Setenv("RESOLVE_RATE_LIMIT", "1")
	t.Setenv("RESOLVE_RATE_LIMIT_WINDOW", "1m")

	for _, path := range []string{
		"/api/resolve/suggestions/sug-1/merge",
		"/api/resolve/suggestions/sug-1/dismiss",
	} {
		t.Run(path, func(t *testing.T) {
			store := auth.NewInMemoryUserStore()
			hash, err := bcrypt.GenerateFromPassword([]byte("correct horse battery"), 10)
			if err != nil {
				t.Fatalf("hash password: %v", err)
			}
			user, err := store.CreateUser("ada@example.com", string(hash))
			if err != nil {
				t.Fatalf("seed user: %v", err)
			}

			handler := NewMux(store, leads.NewInMemoryStore(), companies.NewInMemoryStore(), contacts.NewInMemoryStore(), deals.NewInMemoryStore(), tasks.NewInMemoryStore(), teams.NewInMemoryStore(), audit.NewInMemoryStore(), stubProvider{}, wiringSecret)
			token := "Bearer " + signHS256(t, wiringSecret, user.ID)

			doPost := func() *httptest.ResponseRecorder {
				req := httptest.NewRequest(http.MethodPost, path, strings.NewReader("{}"))
				req.Header.Set("Authorization", token)
				req.Header.Set("Content-Type", "application/json")
				rec := httptest.NewRecorder()
				handler.ServeHTTP(rec, req)

				return rec
			}

			first := doPost()
			if first.Code == http.StatusTooManyRequests {
				t.Fatalf("first request to %s must be within budget, got 429", path)
			}

			second := doPost()
			if second.Code != http.StatusTooManyRequests {
				t.Fatalf("second request to %s must be 429 once the budget is exhausted, got %d", path, second.Code)
			}
			if second.Header().Get("Retry-After") == "" {
				t.Fatal("the 429 response must carry a Retry-After hint")
			}
		})
	}
}
