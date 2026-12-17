package companies_test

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
)

const testSecret = "test-signing-secret"

// mounted returns the companies handler under test: the real auth
// middleware in front of the real handler, sharing one store the tests can
// inspect.
func mounted(t *testing.T) (http.Handler, *companies.InMemoryStore) {
	t.Helper()

	store := companies.NewInMemoryStore()

	mux := http.NewServeMux()
	mux.Handle("/api/companies", auth.RequireAuth(testUsers, testSecret)(companies.NewCompaniesHandler(store, nil)))
	mux.Handle("/api/companies/", auth.RequireAuth(testUsers, testSecret)(companies.NewCompaniesHandler(store, nil)))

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

// TestCompaniesCRUDLifecycle: create echoes the posted fields, the stored
// row carries tenant_id from the JWT sub, list returns the record, PATCH
// applies present fields and clears absent-but-set ones, DELETE answers 204
// and the record disappears.
func TestCompaniesCRUDLifecycle(t *testing.T) {
	handler, store := mounted(t)
	tokenA := signToken(t, "tenant-a")

	company := mustCreate(t, handler, tokenA, http.MethodPost, "/api/companies",
		`{"name":"Acme Corp","domain":"acme.com","industry":"manufacturing","notes":"q1 renewal","lead_id":"lead-9"}`)
	id, _ := company["id"].(string)
	if id == "" {
		t.Fatal("created company has no id")
	}
	if company["tenant_id"] != "tenant-a" {
		t.Errorf("tenant_id = %v, want tenant-a (the JWT sub)", company["tenant_id"])
	}
	if company["lead_id"] != "lead-9" {
		t.Errorf("lead_id = %v, want lead-9 (the leads-data-model link)", company["lead_id"])
	}

	rec := doJSON(t, handler, http.MethodGet, "/api/companies/"+id, tokenA, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("get status = %d, want 200", rec.Code)
	}

	// List envelope matches the leads contract: {data, meta:{page,limit,total}}.
	rec = doJSON(t, handler, http.MethodGet, "/api/companies", tokenA, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("list status = %d, want 200", rec.Code)
	}
	var page struct {
		Data []map[string]any `json:"data"`
		Meta map[string]int   `json:"meta"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	if len(page.Data) != 1 || page.Meta["total"] != 1 {
		t.Fatalf("list = %+v, want one row with total 1", page)
	}

	// PATCH updates present fields and clears a set field with "".
	rec = doJSON(t, handler, http.MethodPatch, "/api/companies/"+id, tokenA,
		`{"industry":"robotics","notes":""}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("patch status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
	}
	var patched map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &patched); err != nil {
		t.Fatalf("decode patch: %v", err)
	}
	if patched["industry"] != "robotics" {
		t.Errorf("industry = %v, want robotics", patched["industry"])
	}
	if patched["notes"] != "" {
		t.Errorf("notes = %v, want cleared", patched["notes"])
	}
	if patched["domain"] != "acme.com" {
		t.Errorf("domain = %v, want untouched", patched["domain"])
	}

	// Blank name is a 422, mirroring the leads PATCH rule.
	rec = doJSON(t, handler, http.MethodPatch, "/api/companies/"+id, tokenA, `{"name":"   "}`)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("blank-name patch status = %d, want 422", rec.Code)
	}

	rec = doJSON(t, handler, http.MethodDelete, "/api/companies/"+id, tokenA, "")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("delete status = %d, want 204", rec.Code)
	}
	if _, _, err := store.List("tenant-a", 1, 25); err != nil {
		t.Fatalf("list after delete: %v", err)
	}
	if total := listCompanyCount(t, store, "tenant-a"); total != 0 {
		t.Errorf("companies after delete = %d, want 0", total)
	}
}

func listCompanyCount(t *testing.T, store *companies.InMemoryStore, tenant string) int {
	t.Helper()

	_, total, err := store.List(tenant, 1, 25)
	if err != nil {
		t.Fatalf("list companies: %v", err)
	}

	return total
}

// TestCompanyValidationRejectsBadInput: a blank name and an oversized name
// are 422s; the store never sees the record.
func TestCompanyValidationRejectsBadInput(t *testing.T) {
	handler, store := mounted(t)
	token := signToken(t, "tenant-a")

	rec := doJSON(t, handler, http.MethodPost, "/api/companies", token, `{"name":""}`)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("blank name status = %d, want 422", rec.Code)
	}
	rec = doJSON(t, handler, http.MethodPost, "/api/companies", token, `{"name":"`+strings.Repeat("x", 201)+`"}`)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("oversized name status = %d, want 422", rec.Code)
	}
	rec = doJSON(t, handler, http.MethodPost, "/api/companies", token, `not-json`)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("malformed body status = %d, want 422", rec.Code)
	}
	if total := listCompanyCount(t, store, "tenant-a"); total != 0 {
		t.Errorf("companies stored = %d, want 0", total)
	}
}
