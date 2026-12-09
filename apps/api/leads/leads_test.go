package leads_test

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
	"github.com/webdevshayan/entityflow/apps/api/leads"
)

const testSecret = "test-signing-secret"

// mounted returns the handler under test: the real auth middleware in front
// of the real leads handler, sharing one store the tests can inspect.
func mounted(t *testing.T) (http.Handler, *leads.InMemoryStore) {
	t.Helper()

	store := leads.NewInMemoryStore()

	return auth.RequireAuth(testUsers, testSecret)(leads.NewLeadsHandler(store, nil)), store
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

func createLead(t *testing.T, handler http.Handler, token, body string) (map[string]any, *httptest.ResponseRecorder) {
	t.Helper()

	rec := doJSON(t, handler, http.MethodPost, "/api/leads", token, body)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create status = %d, want 201 (body: %s)", rec.Code, rec.Body.String())
	}
	var lead map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &lead); err != nil {
		t.Fatalf("created lead is not a JSON object: %v", err)
	}

	return lead, rec
}

// TestLeadsRequireAuthOnAllRoutes: without a JWT, every leads route answers
// 401 invalid_token and the store is never touched.
func TestLeadsRequireAuthOnAllRoutes(t *testing.T) {
	handler, _ := mounted(t)

	tests := []struct {
		name   string
		method string
		target string
	}{
		{name: "create", method: http.MethodPost, target: "/api/leads"},
		{name: "list", method: http.MethodGet, target: "/api/leads"},
		{name: "get", method: http.MethodGet, target: "/api/leads/some-id"},
		{name: "patch", method: http.MethodPatch, target: "/api/leads/some-id"},
		{name: "delete", method: http.MethodDelete, target: "/api/leads/some-id"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := doJSON(t, handler, tt.method, tt.target, "", "{}")
			if rec.Code != http.StatusUnauthorized {
				t.Errorf("status = %d, want 401", rec.Code)
			}
			if got := strings.TrimSpace(rec.Body.String()); got != `{"error":"invalid_token"}` {
				t.Errorf("body = %q, want {\"error\":\"invalid_token\"}", got)
			}
		})
	}
}

// TestLeadsCreateEchoesFieldsAndScopesTenant: 201, the response echoes the
// posted fields, and the stored row carries tenant_id from the JWT sub —
// invisible to another tenant.
func TestLeadsCreateEchoesFieldsAndScopesTenant(t *testing.T) {
	handler, store := mounted(t)
	tokenA := signToken(t, "tenant-a")

	lead, _ := createLead(t, handler, tokenA,
		`{"name":"Acme Corp","company":"Acme","email":"billing@acme.com","notes":"q1 renewal"}`)

	if lead["id"] == "" {
		t.Error("created lead has no id")
	}
	if lead["tenant_id"] != "tenant-a" {
		t.Errorf("tenant_id = %v, want tenant-a (the JWT sub)", lead["tenant_id"])
	}
	if lead["name"] != "Acme Corp" {
		t.Errorf("name = %v, want Acme Corp", lead["name"])
	}
	if lead["company"] != "Acme" {
		t.Errorf("company = %v, want Acme", lead["company"])
	}
	if lead["email"] != "billing@acme.com" {
		t.Errorf("email = %v, want billing@acme.com", lead["email"])
	}
	if lead["notes"] != "q1 renewal" {
		t.Errorf("notes = %v, want q1 renewal", lead["notes"])
	}

	id, _ := lead["id"].(string)
	stored, err := store.Get("tenant-a", id)
	if err != nil {
		t.Fatalf("stored lead not found for owning tenant: %v", err)
	}
	if stored.TenantID != "tenant-a" {
		t.Errorf("stored TenantID = %q, want tenant-a", stored.TenantID)
	}
	if _, err := store.Get("tenant-b", id); err != leads.ErrNotFound {
		t.Errorf("other tenant sees the row: err = %v, want ErrNotFound", err)
	}
}

// TestLeadsListPaginatedNewestFirst: 200 with {"data":[...],"meta":{page,
// limit,total}}, newest first, sane defaults, and correct slicing.
func TestLeadsListPaginatedNewestFirst(t *testing.T) {
	handler, _ := mounted(t)
	token := signToken(t, "tenant-a")

	for _, name := range []string{"lead-1", "lead-2", "lead-3"} {
		createLead(t, handler, token, `{"name":"`+name+`"}`)
	}

	// Defaults: no query means page 1, limit 25.
	rec := doJSON(t, handler, http.MethodGet, "/api/leads", token, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("list status = %d, want 200", rec.Code)
	}
	var page struct {
		Data []map[string]any `json:"data"`
		Meta struct {
			Page  int `json:"page"`
			Limit int `json:"limit"`
			Total int `json:"total"`
		} `json:"meta"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
		t.Fatalf("list body is not the expected envelope: %v", err)
	}
	if page.Meta.Page != 1 || page.Meta.Limit != 25 || page.Meta.Total != 3 {
		t.Errorf("default meta = %+v, want page 1 limit 25 total 3", page.Meta)
	}
	if len(page.Data) != 3 {
		t.Fatalf("default page returned %d leads, want 3", len(page.Data))
	}
	if page.Data[0]["name"] != "lead-3" || page.Data[2]["name"] != "lead-1" {
		t.Errorf("list is not newest first: %v, %v, %v", page.Data[0]["name"], page.Data[1]["name"], page.Data[2]["name"])
	}

	// Explicit pagination: page 2 with limit 2 holds only the oldest lead.
	rec = doJSON(t, handler, http.MethodGet, "/api/leads?page=2&limit=2", token, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("list status = %d, want 200", rec.Code)
	}
	var second struct {
		Data []map[string]any `json:"data"`
		Meta struct {
			Page  int `json:"page"`
			Limit int `json:"limit"`
			Total int `json:"total"`
		} `json:"meta"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &second); err != nil {
		t.Fatalf("list body is not the expected envelope: %v", err)
	}
	if second.Meta.Page != 2 || second.Meta.Limit != 2 || second.Meta.Total != 3 {
		t.Errorf("page-2 meta = %+v, want page 2 limit 2 total 3", second.Meta)
	}
	if len(second.Data) != 1 || second.Data[0]["name"] != "lead-1" {
		t.Errorf("page 2 = %v, want only lead-1", second.Data)
	}
}

// TestLeadsListIsTenantScoped: each tenant's list only contains its own rows.
func TestLeadsListIsTenantScoped(t *testing.T) {
	handler, _ := mounted(t)
	tokenA := signToken(t, "tenant-a")
	tokenB := signToken(t, "tenant-b")

	createLead(t, handler, tokenA, `{"name":"A Corp"}`)
	createLead(t, handler, tokenB, `{"name":"B Corp"}`)

	recA := doJSON(t, handler, http.MethodGet, "/api/leads", tokenA, "")
	recB := doJSON(t, handler, http.MethodGet, "/api/leads", tokenB, "")

	var listA, listB struct {
		Data []map[string]any `json:"data"`
		Meta struct {
			Total int `json:"total"`
		} `json:"meta"`
	}
	if err := json.Unmarshal(recA.Body.Bytes(), &listA); err != nil {
		t.Fatalf("list body is not the expected envelope: %v", err)
	}
	if err := json.Unmarshal(recB.Body.Bytes(), &listB); err != nil {
		t.Fatalf("list body is not the expected envelope: %v", err)
	}
	if listA.Meta.Total != 1 || listA.Data[0]["name"] != "A Corp" {
		t.Errorf("tenant-a list = %+v, want only A Corp", listA)
	}
	if listB.Meta.Total != 1 || listB.Data[0]["name"] != "B Corp" {
		t.Errorf("tenant-b list = %+v, want only B Corp", listB)
	}
}

// TestLeadsGetByID: 200 for your own lead; unknown id and another tenant's id
// both give 404 — not 403, so ids stay non-enumerable.
func TestLeadsGetByID(t *testing.T) {
	handler, _ := mounted(t)
	tokenA := signToken(t, "tenant-a")
	tokenB := signToken(t, "tenant-b")

	lead, _ := createLead(t, handler, tokenA, `{"name":"Acme Corp"}`)
	id, _ := lead["id"].(string)

	recOwn := doJSON(t, handler, http.MethodGet, "/api/leads/"+id, tokenA, "")
	if recOwn.Code != http.StatusOK {
		t.Fatalf("get own lead status = %d, want 200", recOwn.Code)
	}
	var got map[string]any
	if err := json.Unmarshal(recOwn.Body.Bytes(), &got); err != nil {
		t.Fatalf("lead body is not a JSON object: %v", err)
	}
	if got["name"] != "Acme Corp" {
		t.Errorf("name = %v, want Acme Corp", got["name"])
	}

	recUnknown := doJSON(t, handler, http.MethodGet, "/api/leads/does-not-exist", tokenA, "")
	if recUnknown.Code != http.StatusNotFound {
		t.Errorf("unknown id status = %d, want 404", recUnknown.Code)
	}

	recForeign := doJSON(t, handler, http.MethodGet, "/api/leads/"+id, tokenB, "")
	if recForeign.Code != http.StatusNotFound {
		t.Errorf("cross-tenant id status = %d, want 404 (not 403)", recForeign.Code)
	}
	if recUnknown.Body.String() != recForeign.Body.String() {
		t.Error("cross-tenant 404 body differs from unknown-id 404 body — id enumeration leak")
	}
}

// TestLeadsPatchUpdatesFields: 200, provided fields persist, unmentioned
// fields stay, unknown ids 404.
func TestLeadsPatchUpdatesFields(t *testing.T) {
	handler, store := mounted(t)
	token := signToken(t, "tenant-a")

	lead, _ := createLead(t, handler, token, `{"name":"Acme Corp","company":"Acme","notes":"old notes"}`)
	id, _ := lead["id"].(string)

	rec := doJSON(t, handler, http.MethodPatch, "/api/leads/"+id, token,
		`{"company":"Acme Holdings","email":"billing@acme.com"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("patch status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
	}
	var patched map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &patched); err != nil {
		t.Fatalf("patched lead is not a JSON object: %v", err)
	}
	if patched["company"] != "Acme Holdings" {
		t.Errorf("company = %v, want Acme Holdings", patched["company"])
	}
	if patched["email"] != "billing@acme.com" {
		t.Errorf("email = %v, want billing@acme.com", patched["email"])
	}
	if patched["name"] != "Acme Corp" {
		t.Errorf("name = %v, want unchanged Acme Corp", patched["name"])
	}
	if patched["notes"] != "old notes" {
		t.Errorf("notes = %v, want unchanged old notes", patched["notes"])
	}

	stored, err := store.Get("tenant-a", id)
	if err != nil {
		t.Fatalf("patched lead not stored: %v", err)
	}
	if stored.Company != "Acme Holdings" || stored.Email != "billing@acme.com" {
		t.Errorf("stored patch = %q/%q, want Acme Holdings/billing@acme.com", stored.Company, stored.Email)
	}

	recUnknown := doJSON(t, handler, http.MethodPatch, "/api/leads/does-not-exist", token, `{"company":"X"}`)
	if recUnknown.Code != http.StatusNotFound {
		t.Errorf("patch unknown id status = %d, want 404", recUnknown.Code)
	}
}

// TestLeadsPatchClearsOptionalFields: the pointer-per-field patch separates
// "absent" from "empty", so a present empty string clears an optional field,
// absent fields stay untouched, and a present-but-blank name is 422 (name is
// required, mirroring create) without touching the stored row.
func TestLeadsPatchClearsOptionalFields(t *testing.T) {
	handler, store := mounted(t)
	token := signToken(t, "tenant-a")

	lead, _ := createLead(t, handler, token,
		`{"name":"Acme Corp","company":"Acme","email":"billing@acme.com","notes":"q1 renewal"}`)
	id, _ := lead["id"].(string)

	rec := doJSON(t, handler, http.MethodPatch, "/api/leads/"+id, token, `{"notes":"","email":""}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("clearing patch status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
	}
	var patched map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &patched); err != nil {
		t.Fatalf("patched lead is not a JSON object: %v", err)
	}
	if patched["notes"] != "" {
		t.Errorf("notes = %v, want cleared", patched["notes"])
	}
	if patched["email"] != "" {
		t.Errorf("email = %v, want cleared", patched["email"])
	}
	if patched["company"] != "Acme" {
		t.Errorf("company = %v, want untouched Acme (absent field)", patched["company"])
	}
	if patched["name"] != "Acme Corp" {
		t.Errorf("name = %v, want untouched Acme Corp", patched["name"])
	}

	stored, err := store.Get("tenant-a", id)
	if err != nil {
		t.Fatalf("patched lead not stored: %v", err)
	}
	if stored.Notes != "" || stored.Email != "" {
		t.Errorf("stored notes/email = %q/%q, want both cleared", stored.Notes, stored.Email)
	}
	if stored.Company != "Acme" || stored.Name != "Acme Corp" {
		t.Errorf("stored company/name = %q/%q, want untouched", stored.Company, stored.Name)
	}

	recBlank := doJSON(t, handler, http.MethodPatch, "/api/leads/"+id, token, `{"name":"   ","company":"NewCo"}`)
	if recBlank.Code != http.StatusUnprocessableEntity {
		t.Errorf("blank-name patch status = %d, want 422", recBlank.Code)
	}
	still, err := store.Get("tenant-a", id)
	if err != nil {
		t.Fatalf("lead vanished after rejected patch: %v", err)
	}
	if still.Company != "Acme" {
		t.Errorf("company = %q after rejected patch, want untouched Acme", still.Company)
	}
}

// TestLeadsDeleteReturns204Then404: 204 with an empty body, then the id is
// gone (404) for its own tenant; deleting an unknown id is also 404.
func TestLeadsDeleteReturns204Then404(t *testing.T) {
	handler, _ := mounted(t)
	token := signToken(t, "tenant-a")

	lead, _ := createLead(t, handler, token, `{"name":"Acme Corp"}`)
	id, _ := lead["id"].(string)

	rec := doJSON(t, handler, http.MethodDelete, "/api/leads/"+id, token, "")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("delete status = %d, want 204", rec.Code)
	}
	if rec.Body.Len() != 0 {
		t.Errorf("delete body = %q, want empty", rec.Body.String())
	}

	recAfter := doJSON(t, handler, http.MethodGet, "/api/leads/"+id, token, "")
	if recAfter.Code != http.StatusNotFound {
		t.Errorf("get after delete status = %d, want 404", recAfter.Code)
	}

	recAgain := doJSON(t, handler, http.MethodDelete, "/api/leads/"+id, token, "")
	if recAgain.Code != http.StatusNotFound {
		t.Errorf("second delete status = %d, want 404", recAgain.Code)
	}
}

// TestLeadsCreateValidation: missing, blank, or whitespace-only name and
// malformed JSON are all 422.
func TestLeadsCreateValidation(t *testing.T) {
	handler, _ := mounted(t)
	token := signToken(t, "tenant-a")

	tests := []struct {
		name string
		body string
	}{
		{name: "missing name", body: `{"company":"Acme"}`},
		{name: "empty name", body: `{"name":""}`},
		{name: "whitespace name", body: `{"name":"   "}`},
		{name: "malformed json", body: `{"name":`},
		{name: "empty body", body: ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := doJSON(t, handler, http.MethodPost, "/api/leads", token, tt.body)
			if rec.Code != http.StatusUnprocessableEntity {
				t.Errorf("status = %d, want 422", rec.Code)
			}
		})
	}
}

// TestLeadsCreateRejectsOversizedBody: a request body over the 1MB cap is
// rejected with 422 before it can balloon memory (security flaw #24).
func TestLeadsCreateRejectsOversizedBody(t *testing.T) {
	handler, _ := mounted(t)
	token := signToken(t, "tenant-a")

	huge := strings.Repeat("x", 2<<20) // 2MB of notes — over the 1MB body cap
	body := `{"name":"Acme Corp","notes":"` + huge + `"}`
	rec := doJSON(t, handler, http.MethodPost, "/api/leads", token, body)

	if rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("oversized body status = %d, want 422", rec.Code)
	}
}

// TestLeadsCreateRejectsOverlongFields: each stored string is bounded so one
// lead has a deterministic memory footprint (security flaw #24).
func TestLeadsCreateRejectsOverlongFields(t *testing.T) {
	handler, _ := mounted(t)
	token := signToken(t, "tenant-a")

	tests := []struct {
		name string
		body string
	}{
		{name: "overlong name", body: `{"name":"` + strings.Repeat("n", 201) + `"}`},
		{name: "overlong company", body: `{"name":"Acme","company":"` + strings.Repeat("c", 201) + `"}`},
		{name: "overlong email", body: `{"name":"Acme","email":"` + strings.Repeat("e", 321) + `"}`},
		{name: "overlong notes", body: `{"name":"Acme","notes":"` + strings.Repeat("n", 10001) + `"}`},
		{name: "boundary notes accepted is separate", body: `{"name":"Acme","notes":"` + strings.Repeat("n", 10000) + `"}`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := doJSON(t, handler, http.MethodPost, "/api/leads", token, tt.body)
			overlong := tt.name != "boundary notes accepted is separate"
			want := http.StatusUnprocessableEntity
			if !overlong {
				want = http.StatusCreated
			}
			if rec.Code != want {
				t.Errorf("status = %d, want %d", rec.Code, want)
			}
		})
	}
}

// TestLeadsCreateEnforcesTenantLimit: the 1001st lead of one tenant is a 409
// and other tenants are unaffected (security flaw #24).
func TestLeadsCreateEnforcesTenantLimit(t *testing.T) {
	handler, _ := mounted(t)
	tokenA := signToken(t, "tenant-a")
	tokenB := signToken(t, "tenant-b")

	for i := 0; i < 1000; i++ {
		rec := doJSON(t, handler, http.MethodPost, "/api/leads", tokenA, `{"name":"filler"}`)
		if rec.Code != http.StatusCreated {
			t.Fatalf("lead %d create status = %d, want 201", i+1, rec.Code)
		}
	}

	recFull := doJSON(t, handler, http.MethodPost, "/api/leads", tokenA, `{"name":"one too many"}`)
	if recFull.Code != http.StatusConflict {
		t.Errorf("over-quota create status = %d, want 409", recFull.Code)
	}
	if !strings.Contains(recFull.Body.String(), "tenant_limit_reached") {
		t.Errorf("over-quota body = %q, want tenant_limit_reached", recFull.Body.String())
	}

	recOther := doJSON(t, handler, http.MethodPost, "/api/leads", tokenB, `{"name":"still fine"}`)
	if recOther.Code != http.StatusCreated {
		t.Errorf("other tenant create status = %d, want 201 — one tenant must not block others", recOther.Code)
	}
}

// TestLeadsListHugePageReturnsCleanEmptyPage: a page number large enough to
// overflow int in the store's (page-1)*limit offset product used to panic the
// request goroutine (index out of range). It must answer a clean, empty page
// instead — and the store must hold that clamp defensively for any caller.
func TestLeadsListHugePageReturnsCleanEmptyPage(t *testing.T) {
	handler, store := mounted(t)
	token := signToken(t, "tenant-a")

	createLead(t, handler, token, `{"name":"lead-1"}`)

	rec := doJSON(t, handler, http.MethodGet, "/api/leads?page=500000000000000000", token, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("list status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
	}
	var page struct {
		Data []map[string]any `json:"data"`
		Meta struct {
			Total int `json:"total"`
		} `json:"meta"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
		t.Fatalf("list body is not the expected envelope: %v", err)
	}
	if len(page.Data) != 0 || page.Meta.Total != 1 {
		t.Errorf("huge page = data %d leads, total %d; want empty data, total 1", len(page.Data), page.Meta.Total)
	}

	// Store level: the same huge page, and a huge limit, stay clamped instead
	// of wrapping the offset negative.
	items, total, err := store.List("tenant-a", 500000000000000000, 25)
	if err != nil || len(items) != 0 || total != 1 {
		t.Errorf("store List huge page = %d items, total %d, err %v; want 0 items, total 1, nil err", len(items), total, err)
	}
	items, total, err = store.List("tenant-a", 2, 1<<62)
	if err != nil || len(items) != 0 || total != 1 {
		t.Errorf("store List huge limit = %d items, total %d, err %v; want 0 items, total 1, nil err", len(items), total, err)
	}
	// The clamps must not disturb ordinary pagination: page 1 still returns
	// the lead, newest first.
	items, total, err = store.List("tenant-a", 1, 25)
	if err != nil || len(items) != 1 || total != 1 || items[0].Name != "lead-1" {
		t.Errorf("store List page 1 = %d items, total %d, err %v; want lead-1, total 1, nil err", len(items), total, err)
	}
}
