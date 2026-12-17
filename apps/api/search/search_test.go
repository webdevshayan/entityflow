package search_test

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
	"github.com/webdevshayan/entityflow/apps/api/companies"
	"github.com/webdevshayan/entityflow/apps/api/contacts"
	"github.com/webdevshayan/entityflow/apps/api/deals"
	"github.com/webdevshayan/entityflow/apps/api/leads"
	"github.com/webdevshayan/entityflow/apps/api/search"
	"github.com/webdevshayan/entityflow/apps/api/tasks"
)

const testSecret = "test-signing-secret"

// mounted returns the search handler under test over fresh per-entity
// stores: the real auth middleware in front of the real handler, with the
// stores handed back so the tests can seed rows the way the CRM handlers
// would.
func mounted(t *testing.T) (http.Handler, search.Deps) {
	t.Helper()

	deps := search.Deps{
		Leads:     leads.NewInMemoryStore(),
		Companies: companies.NewInMemoryStore(),
		Contacts:  contacts.NewInMemoryStore(),
		Deals:     deals.NewInMemoryStore(),
		Tasks:     tasks.NewInMemoryStore(),
	}

	return auth.RequireAuth(testUsers, testSecret)(search.NewSearchHandler(deps)), deps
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

// TestSearchSpansCRMAndLeads: the global search hits companies, contacts,
// deals, tasks and the original leads in one envelope, and never leaks
// another tenant's rows. Rows are seeded through the per-entity stores —
// the same rows the CRM handlers would have written.
func TestSearchSpansCRMAndLeads(t *testing.T) {
	handler, deps := mounted(t)
	tokenA := signToken(t, "tenant-a")
	tokenB := signToken(t, "tenant-b")

	if _, err := deps.Companies.Create(companies.Company{TenantID: "tenant-a", Name: "Acme Corp", Domain: "acme.com"}); err != nil {
		t.Fatalf("seed company: %v", err)
	}
	if _, err := deps.Contacts.Create(contacts.Contact{TenantID: "tenant-a", Name: "Ada Lovelace", Email: "ada@acme.com"}); err != nil {
		t.Fatalf("seed contact: %v", err)
	}
	if _, err := deps.Deals.CreateDeal(deals.Deal{TenantID: "tenant-a", Name: "Acme renewal", Stage: deals.StageProposal}); err != nil {
		t.Fatalf("seed deal: %v", err)
	}
	if _, err := deps.Tasks.CreateTask(tasks.Task{TenantID: "tenant-a", Type: tasks.TaskCall, Subject: "Call Acme"}); err != nil {
		t.Fatalf("seed task: %v", err)
	}
	lead, err := deps.Leads.Create(leads.Lead{TenantID: "tenant-a", Name: "Acme Lead", Company: "Acme", Email: "billing@acme.com"})
	if err != nil {
		t.Fatalf("seed lead: %v", err)
	}
	// Another tenant's row must never surface.
	if _, err := deps.Companies.Create(companies.Company{TenantID: "tenant-b", Name: "Acme Rival"}); err != nil {
		t.Fatalf("seed rival company: %v", err)
	}

	rec := doJSON(t, handler, http.MethodGet, "/api/search?q=acme", tokenA, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("search status = %d, want 200", rec.Code)
	}
	var payload struct {
		Results struct {
			Leads     []map[string]any `json:"leads"`
			Companies []map[string]any `json:"companies"`
			Contacts  []map[string]any `json:"contacts"`
			Deals     []map[string]any `json:"deals"`
			Tasks     []map[string]any `json:"tasks"`
			Total     int              `json:"total"`
		} `json:"results"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode search: %v", err)
	}

	if len(payload.Results.Companies) != 1 || payload.Results.Companies[0]["name"] != "Acme Corp" {
		t.Errorf("companies = %v, want Acme Corp only", payload.Results.Companies)
	}
	if len(payload.Results.Contacts) != 1 || payload.Results.Contacts[0]["name"] != "Ada Lovelace" {
		t.Errorf("contacts = %v, want Ada Lovelace", payload.Results.Contacts)
	}
	if len(payload.Results.Deals) != 1 || len(payload.Results.Tasks) != 1 {
		t.Errorf("deals/tasks = %d/%d, want 1/1", len(payload.Results.Deals), len(payload.Results.Tasks))
	}
	if len(payload.Results.Leads) != 1 || payload.Results.Leads[0]["id"] != lead.ID {
		t.Errorf("leads = %v, want the seeded lead %s", payload.Results.Leads, lead.ID)
	}
	if payload.Results.Total != 5 {
		t.Errorf("total = %d, want 5", payload.Results.Total)
	}

	// Empty query: 200 with empty groups, never an error.
	rec = doJSON(t, handler, http.MethodGet, "/api/search?q=", tokenA, "")
	if rec.Code != http.StatusOK {
		t.Errorf("empty query status = %d, want 200", rec.Code)
	}

	// Tenant B sees only its own row.
	rec = doJSON(t, handler, http.MethodGet, "/api/search?q=acme", tokenB, "")
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode tenant-b search: %v", err)
	}
	if len(payload.Results.Companies) != 1 || payload.Results.Companies[0]["name"] != "Acme Rival" {
		t.Errorf("tenant-b companies = %v, want Acme Rival only", payload.Results.Companies)
	}
	if len(payload.Results.Leads) != 0 {
		t.Errorf("tenant-b leads = %v, want none", payload.Results.Leads)
	}
}
