package contacts_test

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
)

const testSecret = "test-signing-secret"

// mounted returns the contacts handler under test: the real auth middleware
// in front of the real handler, sharing one store the tests can inspect.
func mounted(t *testing.T) (http.Handler, *contacts.InMemoryStore) {
	t.Helper()

	store := contacts.NewInMemoryStore()

	mux := http.NewServeMux()
	mux.Handle("/api/contacts", auth.RequireAuth(testUsers, testSecret)(contacts.NewContactsHandler(store, nil)))
	mux.Handle("/api/contacts/", auth.RequireAuth(testUsers, testSecret)(contacts.NewContactsHandler(store, nil)))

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

// TestContactsLinkToCompanies: a contact carrying company_id is returned by
// the ?company_id= filter — the company detail page's people list. The
// company id comes from the companies package's own in-memory store; the
// contacts link is an opaque id, so the filter matches by value.
func TestContactsLinkToCompanies(t *testing.T) {
	handler, _ := mounted(t)
	token := signToken(t, "tenant-a")

	companyStore := companies.NewInMemoryStore()
	company, err := companyStore.Create(companies.Company{TenantID: "tenant-a", Name: "Acme Corp"})
	if err != nil {
		t.Fatalf("seed company: %v", err)
	}
	companyID := company.ID

	contact := mustCreate(t, handler, token, http.MethodPost, "/api/contacts",
		`{"name":"Ada Lovelace","email":"ada@acme.com","title":"CTO","company_id":"`+companyID+`","lead_id":"lead-1"}`)
	if contact["company_id"] != companyID {
		t.Errorf("company_id = %v, want %s", contact["company_id"], companyID)
	}

	mustCreate(t, handler, token, http.MethodPost, "/api/contacts", `{"name":"Loose Person"}`)

	rec := doJSON(t, handler, http.MethodGet, "/api/contacts?company_id="+companyID, token, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("filtered list status = %d, want 200", rec.Code)
	}
	var page struct {
		Data []map[string]any `json:"data"`
		Meta map[string]int   `json:"meta"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	if len(page.Data) != 1 || page.Data[0]["name"] != "Ada Lovelace" {
		t.Fatalf("filtered contacts = %+v, want only Ada Lovelace", page.Data)
	}

	// A junk company_id is a 422, not a silent full listing.
	rec = doJSON(t, handler, http.MethodGet, "/api/contacts?company_id="+strings.Repeat("x", 100), token, "")
	if rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("junk company_id status = %d, want 422", rec.Code)
	}
}

// TestContactsRejectBlankName: names are required across the CRM.
func TestContactsRejectBlankName(t *testing.T) {
	handler, _ := mounted(t)
	token := signToken(t, "tenant-a")

	rec := doJSON(t, handler, http.MethodPost, "/api/contacts", token, `{"name":"  "}`)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("blank name status = %d, want 422", rec.Code)
	}
}
