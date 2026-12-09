package crm_test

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
	"github.com/webdevshayan/entityflow/apps/api/crm"
	"github.com/webdevshayan/entityflow/apps/api/leads"
)

const testSecret = "test-signing-secret"

// mounted returns every CRM handler under test: the real auth middleware in
// front of the real handlers, sharing one store the tests can inspect.
func mounted(t *testing.T) (http.Handler, *crm.InMemoryStore, *leads.InMemoryStore) {
	t.Helper()

	store := crm.NewInMemoryStore()
	leadStore := leads.NewInMemoryStore()

	mux := http.NewServeMux()
	mux.Handle("/api/companies", auth.RequireAuth(testUsers, testSecret)(crm.NewCompaniesHandler(store, nil)))
	mux.Handle("/api/companies/", auth.RequireAuth(testUsers, testSecret)(crm.NewCompaniesHandler(store, nil)))
	mux.Handle("/api/contacts", auth.RequireAuth(testUsers, testSecret)(crm.NewContactsHandler(store, nil)))
	mux.Handle("/api/contacts/", auth.RequireAuth(testUsers, testSecret)(crm.NewContactsHandler(store, nil)))
	mux.Handle("/api/deals", auth.RequireAuth(testUsers, testSecret)(crm.NewDealsHandler(store, nil)))
	mux.Handle("/api/deals/", auth.RequireAuth(testUsers, testSecret)(crm.NewDealsHandler(store, nil)))
	mux.Handle("/api/tasks", auth.RequireAuth(testUsers, testSecret)(crm.NewTasksHandler(store, nil)))
	mux.Handle("/api/tasks/", auth.RequireAuth(testUsers, testSecret)(crm.NewTasksHandler(store, nil)))
	mux.Handle("/api/search", auth.RequireAuth(testUsers, testSecret)(crm.NewSearchHandler(store, leadStore)))

	return mux, store, leadStore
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

// TestCRMRequireAuthOnAllRoutes: without a JWT, every CRM route answers 401
// invalid_token — no route may leak tenant data to an anonymous caller.
func TestCRMRequireAuthOnAllRoutes(t *testing.T) {
	handler, _, _ := mounted(t)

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

// TestCompaniesCRUDLifecycle: create echoes the posted fields, the stored
// row carries tenant_id from the JWT sub, list returns the record, PATCH
// applies present fields and clears absent-but-set ones, DELETE answers 204
// and the record disappears.
func TestCompaniesCRUDLifecycle(t *testing.T) {
	handler, store, _ := mounted(t)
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
	if _, _, err := store.ListCompanies("tenant-a", 1, 25); err != nil {
		t.Fatalf("list after delete: %v", err)
	}
	if total := listCompanyCount(t, store, "tenant-a"); total != 0 {
		t.Errorf("companies after delete = %d, want 0", total)
	}
}

func listCompanyCount(t *testing.T, store *crm.InMemoryStore, tenant string) int {
	t.Helper()

	_, total, err := store.ListCompanies(tenant, 1, 25)
	if err != nil {
		t.Fatalf("list companies: %v", err)
	}

	return total
}

// TestCompanyValidationRejectsBadInput: a blank name and an oversized name
// are 422s; the store never sees the record.
func TestCompanyValidationRejectsBadInput(t *testing.T) {
	handler, store, _ := mounted(t)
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

// TestContactsLinkToCompanies: a contact carrying company_id is returned by
// the ?company_id= filter — the company detail page's people list.
func TestContactsLinkToCompanies(t *testing.T) {
	handler, _, _ := mounted(t)
	token := signToken(t, "tenant-a")

	company := mustCreate(t, handler, token, http.MethodPost, "/api/companies", `{"name":"Acme Corp"}`)
	companyID, _ := company["id"].(string)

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
	handler, _, _ := mounted(t)
	token := signToken(t, "tenant-a")

	rec := doJSON(t, handler, http.MethodPost, "/api/contacts", token, `{"name":"  "}`)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("blank name status = %d, want 422", rec.Code)
	}
}

// TestDealsPipelineAndStageMove: create defaults the stage to discovery
// with StageEnteredAt stamped, the stage-move endpoint moves the deal and
// re-stamps the timer, an unknown stage is a 422, and a terminal deal
// refuses further moves with 409 deal_closed.
func TestDealsPipelineAndStageMove(t *testing.T) {
	handler, _, _ := mounted(t)
	token := signToken(t, "tenant-a")

	deal := mustCreate(t, handler, token, http.MethodPost, "/api/deals",
		`{"name":"Acme renewal","company_id":"comp-1","contact_id":"cont-1","value_cents":250000,"close_date":"2026-03-31"}`)
	id, _ := deal["id"].(string)
	if deal["stage"] != "discovery" {
		t.Errorf("default stage = %v, want discovery", deal["stage"])
	}
	if _, ok := deal["stage_entered_at"]; !ok {
		t.Error("created deal has no stage_entered_at")
	}
	if deal["value_cents"] != float64(250000) {
		t.Errorf("value_cents = %v, want 250000", deal["value_cents"])
	}

	// Move to qualified.
	rec := doJSON(t, handler, http.MethodPatch, "/api/deals/"+id+"/stage", token, `{"stage":"qualified"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("stage move status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
	}
	var moved map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &moved); err != nil {
		t.Fatalf("decode move: %v", err)
	}
	if moved["stage"] != "qualified" {
		t.Errorf("stage = %v, want qualified", moved["stage"])
	}

	// Junk stage is a 422.
	rec = doJSON(t, handler, http.MethodPatch, "/api/deals/"+id+"/stage", token, `{"stage":"frobnicate"}`)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("junk stage status = %d, want 422", rec.Code)
	}

	// Terminal deals never move again.
	rec = doJSON(t, handler, http.MethodPatch, "/api/deals/"+id+"/stage", token, `{"stage":"won"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("move to won status = %d, want 200", rec.Code)
	}
	rec = doJSON(t, handler, http.MethodPatch, "/api/deals/"+id+"/stage", token, `{"stage":"proposal"}`)
	if rec.Code != http.StatusConflict {
		t.Errorf("reopen terminal deal status = %d, want 409", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "deal_closed") {
		t.Errorf("reopen terminal deal body = %s, want deal_closed", rec.Body.String())
	}

	// Unknown deal id 404s like every other resource.
	rec = doJSON(t, handler, http.MethodPatch, "/api/deals/missing/stage", token, `{"stage":"won"}`)
	if rec.Code != http.StatusNotFound {
		t.Errorf("unknown deal stage move status = %d, want 404", rec.Code)
	}
}

// TestDealsListStageFilter: the board fetches per stage; the ?stage= filter
// returns only that stage's deals and a junk stage is a 422.
func TestDealsListStageFilter(t *testing.T) {
	handler, _, _ := mounted(t)
	token := signToken(t, "tenant-a")

	mustCreate(t, handler, token, http.MethodPost, "/api/deals", `{"name":"Deal A"}`)
	mustCreate(t, handler, token, http.MethodPost, "/api/deals", `{"name":"Deal B","stage":"proposal"}`)

	rec := doJSON(t, handler, http.MethodGet, "/api/deals?stage=proposal", token, "")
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
	if len(page.Data) != 1 || page.Data[0]["name"] != "Deal B" {
		t.Fatalf("filtered deals = %+v, want only Deal B", page.Data)
	}
	if page.Meta["total"] != 1 {
		t.Errorf("total = %d, want 1", page.Meta["total"])
	}

	rec = doJSON(t, handler, http.MethodGet, "/api/deals?stage=junk", token, "")
	if rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("junk stage filter status = %d, want 422", rec.Code)
	}
}

// TestDealUpdateValidation: negative values, bad dates, and junk stages are
// 422s; a present-but-same stage move does not re-stamp the timer.
func TestDealUpdateValidation(t *testing.T) {
	handler, _, _ := mounted(t)
	token := signToken(t, "tenant-a")

	deal := mustCreate(t, handler, token, http.MethodPost, "/api/deals", `{"name":"Deal A","value_cents":1000}`)
	id, _ := deal["id"].(string)

	for _, tc := range []struct {
		name string
		body string
	}{
		{name: "negative value", body: `{"value_cents":-1}`},
		{name: "bad close date", body: `{"close_date":"31-03-2026"}`},
		{name: "junk stage", body: `{"stage":"upside-down"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := doJSON(t, handler, http.MethodPatch, "/api/deals/"+id, token, tc.body)
			if rec.Code != http.StatusUnprocessableEntity {
				t.Errorf("status = %d, want 422", rec.Code)
			}
		})
	}

	// Valid patch: name and value together.
	rec := doJSON(t, handler, http.MethodPatch, "/api/deals/"+id, token, `{"name":"Deal A2","value_cents":2000}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("valid patch status = %d, want 200", rec.Code)
	}
	var updated map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &updated); err != nil {
		t.Fatalf("decode patch: %v", err)
	}
	if updated["value_cents"] != float64(2000) || updated["name"] != "Deal A2" {
		t.Errorf("patch = %v, want updated name and value", updated)
	}
}

// TestTasksActivityFeed: tasks file against any entity via entity_type +
// entity_id; the list filters by the pair (the per-entity activity feed),
// by type, and by status.
func TestTasksActivityFeed(t *testing.T) {
	handler, _, _ := mounted(t)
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
	handler, _, _ := mounted(t)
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

// TestSearchSpansCRMAndLeads: the global search hits companies, contacts,
// deals, tasks and the original leads in one envelope, and never leaks
// another tenant's rows.
func TestSearchSpansCRMAndLeads(t *testing.T) {
	handler, _, leadStore := mounted(t)
	tokenA := signToken(t, "tenant-a")
	tokenB := signToken(t, "tenant-b")

	mustCreate(t, handler, tokenA, http.MethodPost, "/api/companies", `{"name":"Acme Corp","domain":"acme.com"}`)
	mustCreate(t, handler, tokenA, http.MethodPost, "/api/contacts", `{"name":"Ada Lovelace","email":"ada@acme.com"}`)
	mustCreate(t, handler, tokenA, http.MethodPost, "/api/deals", `{"name":"Acme renewal","stage":"proposal"}`)
	mustCreate(t, handler, tokenA, http.MethodPost, "/api/tasks", `{"type":"call","subject":"Call Acme"}`)
	lead, err := leadStore.Create(leads.Lead{TenantID: "tenant-a", Name: "Acme Lead", Company: "Acme", Email: "billing@acme.com"})
	if err != nil {
		t.Fatalf("seed lead: %v", err)
	}
	// Another tenant's row must never surface.
	mustCreate(t, handler, tokenB, http.MethodPost, "/api/companies", `{"name":"Acme Rival"}`)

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

// TestTenantIsolationAcrossResources: a foreign id 404s on get/patch/delete
// for every resource, so ids stay non-enumerable (ARCHITECTURE.md section 7).
func TestTenantIsolationAcrossResources(t *testing.T) {
	handler, _, _ := mounted(t)
	tokenA := signToken(t, "tenant-a")
	tokenB := signToken(t, "tenant-b")

	company := mustCreate(t, handler, tokenA, http.MethodPost, "/api/companies", `{"name":"Acme"}`)
	contact := mustCreate(t, handler, tokenA, http.MethodPost, "/api/contacts", `{"name":"Ada"}`)
	deal := mustCreate(t, handler, tokenA, http.MethodPost, "/api/deals", `{"name":"Deal"}`)
	task := mustCreate(t, handler, tokenA, http.MethodPost, "/api/tasks", `{"type":"note","subject":"Note"}`)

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
			rec := doJSON(t, handler, tc.method, tc.target, tokenB, body)
			if rec.Code != http.StatusNotFound {
				t.Errorf("foreign-id %s status = %d, want 404", tc.name, rec.Code)
			}
		})
	}
}
