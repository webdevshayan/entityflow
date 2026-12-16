package main

// contract_web_test.go — issue #47: contract tests that exercise the real
// NewMux composition over HTTP for every route apps/web/lib calls, so a
// handler that exists in isolation but is never mounted fails CI instead of
// shipping a dead endpoint (the #39 failure mode: lib/resolve.ts called
// /api/resolve/suggestions and friends while main.go mounted only
// /api/resolve, and no test noticed because resolve's own package tests hit
// resolve.NewHandler directly).
//
// Wire contracts under test (the web clients are the consumers):
//   lib/auth.ts    POST /api/auth/register -> 201; POST /api/auth/login
//                  -> 200 {"token": "..."}; bad creds -> 401 invalid_credentials
//   lib/leads.ts   POST /api/leads -> 201 lead; GET /api/leads?page&limit
//                  -> 200 {"data":[...],"meta":{"page","limit","total"}};
//                  GET /api/leads/{id} -> 200 lead
//   lib/leadsUpload.ts  POST /api/leads/upload (multipart "file") -> 201
//                  {"imported":N,"skipped":[...]}
//   lib/chat.ts    POST /api/chat {"message","history"} -> 200 {"reply":"..."}
//   lib/resolve.ts POST /api/resolve {"lead_ids":[...]} + X-LLM-API-Key
//                  -> 200 {"entities":[...]};
//                  GET  /api/resolve/suggestions -> {"suggestions":[...]}
//                  POST /api/resolve/suggestions/{id}/merge    -> {"status":"merged"}
//                  POST /api/resolve/suggestions/{id}/dismiss  -> {"status":"dismissed"}
//                  unauthenticated -> 401; foreign/unknown id -> 404; replay -> 409

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/webdevshayan/entityflow/apps/api/audit"
	"github.com/webdevshayan/entityflow/apps/api/auth"
	"github.com/webdevshayan/entityflow/apps/api/companies"
	"github.com/webdevshayan/entityflow/apps/api/contacts"
	"github.com/webdevshayan/entityflow/apps/api/deals"
	"github.com/webdevshayan/entityflow/apps/api/leads"
	"github.com/webdevshayan/entityflow/apps/api/tasks"
	"github.com/webdevshayan/entityflow/apps/api/teams"
)

// contractHarness builds the real mux with a local OpenAI-compatible mock,
// one logged-in tenant, and helper closures for authenticated requests.
// users maps the named tenants to their seeded records — RequireAuth
// re-loads identities per request, so tokens must name real users.
type contractHarness struct {
	t       *testing.T
	users   map[string]auth.User
	handler http.Handler
	token   string
	byok    string
}

func newContractHarness(t *testing.T, mockContent string) *contractHarness {
	t.Helper()

	// The resolve provider is built inside NewMux from env, so the mock
	// provider endpoint rides LLM_BASE_URL exactly the way production
	// configuration reaches it.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"choices":[{"message":{"content":%q}}]}`, mockContent)
	}))
	t.Cleanup(srv.Close)
	t.Setenv("LLM_BASE_URL", srv.URL)
	t.Setenv("LLM_MODEL", "test-model")
	t.Setenv("RESOLVE_RATE_LIMIT", "100")
	t.Setenv("RESOLVE_RATE_LIMIT_WINDOW", "1m")

	users := auth.NewInMemoryUserStore()
	userA, err := users.CreateUser("tenant-a@contract.local", "correct horse battery")
	if err != nil {
		t.Fatalf("seed tenant-a: %v", err)
	}
	userB, err := users.CreateUser("tenant-b@contract.local", "correct horse battery")
	if err != nil {
		t.Fatalf("seed tenant-b: %v", err)
	}

	h := &contractHarness{
		t:       t,
		users:   map[string]auth.User{"tenant-a": userA, "tenant-b": userB},
		handler: NewMux(users, leads.NewInMemoryStore(), companies.NewInMemoryStore(), contacts.NewInMemoryStore(), deals.NewInMemoryStore(), tasks.NewInMemoryStore(), teams.NewInMemoryStore(), audit.NewInMemoryStore(), stubProvider{}, wiringSecret),
		token:   "Bearer " + signHS256(t, wiringSecret, userA.ID),
		byok:    "sk-user-key-123",
	}

	return h
}

// asTenant returns the same mux viewed by another tenant, for the
// cross-tenant 404 assertions.
func (h *contractHarness) asTenant(subject string) *contractHarness {
	user, ok := h.users[subject]
	if !ok {
		h.t.Fatalf("asTenant(%q): no seeded user — add one in newContractHarness", subject)
	}

	return &contractHarness{t: h.t, handler: h.handler, token: "Bearer " + signHS256(h.t, wiringSecret, user.ID), byok: h.byok}
}

func (h *contractHarness) do(method, target, body string) *httptest.ResponseRecorder {
	h.t.Helper()

	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, target, reader)
	req.Header.Set("Authorization", h.token)
	if h.byok != "" {
		req.Header.Set("X-LLM-API-Key", h.byok)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	h.handler.ServeHTTP(rec, req)

	return rec
}

func (h *contractHarness) doNoAuth(method, target, body string) *httptest.ResponseRecorder {
	h.t.Helper()

	req := httptest.NewRequest(method, target, strings.NewReader(body))
	rec := httptest.NewRecorder()
	h.handler.ServeHTTP(rec, req)

	return rec
}

func decodeBody(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()

	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("response is not a JSON object: %v (body: %s)", err, rec.Body.String())
	}

	return out
}

func wantStatus(t *testing.T, rec *httptest.ResponseRecorder, want int) {
	t.Helper()

	if rec.Code != want {
		t.Fatalf("status = %d, want %d (body: %s)", rec.Code, want, rec.Body.String())
	}
}

func TestAuthContract(t *testing.T) {
	h := newContractHarness(t, `{"duplicate":false,"confidence":0.9}`)

	rec := h.do(http.MethodPost, "/api/auth/register", `{"email":"contract@example.com","password":"correct horse battery"}`)
	wantStatus(t, rec, http.StatusCreated)

	rec = h.do(http.MethodPost, "/api/auth/login", `{"email":"contract@example.com","password":"correct horse battery"}`)
	wantStatus(t, rec, http.StatusOK)
	if token := decodeBody(t, rec)["token"]; token == "" {
		t.Error("login response has no token field")
	}

	// A length-valid but incorrect password: the server's 422 invalid_request
	// guard only covers malformed bodies (short passwords fail there), so the
	// wrong-credential path must send a well-formed secret to reach the 401.
	rec = h.do(http.MethodPost, "/api/auth/login", `{"email":"contract@example.com","password":"not-the-right-password"}`)
	wantStatus(t, rec, http.StatusUnauthorized)
	if got := decodeBody(t, rec)["error"]; got != "invalid_credentials" {
		t.Errorf("error = %v, want invalid_credentials", got)
	}
}

func TestLeadsContract(t *testing.T) {
	h := newContractHarness(t, `{"duplicate":false,"confidence":0.9}`)

	rec := h.do(http.MethodPost, "/api/leads", `{"name":"Acme Corp","company":"Acme","email":"a@acme.com"}`)
	wantStatus(t, rec, http.StatusCreated)
	created := decodeBody(t, rec)
	id, _ := created["id"].(string)
	if id == "" {
		t.Fatal("created lead has no id")
	}

	rec = h.do(http.MethodGet, "/api/leads?page=1&limit=10", "")
	wantStatus(t, rec, http.StatusOK)
	body := decodeBody(t, rec)
	if data, ok := body["data"].([]any); !ok || len(data) != 1 {
		t.Errorf("list data = %v, want one lead", body["data"])
	}
	meta, ok := body["meta"].(map[string]any)
	if !ok || meta["total"] == nil {
		t.Errorf("list meta missing: %v", body["meta"])
	}

	// fetchLead in lib/resolve.ts consumes id/name/company/email off this
	// route for the resolution review split view.
	rec = h.do(http.MethodGet, "/api/leads/"+id, "")
	wantStatus(t, rec, http.StatusOK)
	lead := decodeBody(t, rec)
	for _, field := range []string{"id", "name", "company", "email"} {
		if lead[field] == nil {
			t.Errorf("lead record missing %q", field)
		}
	}
}

func TestUploadContract(t *testing.T) {
	h := newContractHarness(t, `{"duplicate":false,"confidence":0.9}`)

	payload := &bytes.Buffer{}
	mp := multipart.NewWriter(payload)
	part, err := mp.CreateFormFile("file", "leads.csv")
	if err != nil {
		t.Fatalf("form file: %v", err)
	}
	_, _ = io.WriteString(part, "name,company,email\nAcme Corp,Acme,a@acme.com\n")
	_ = mp.Close()

	req := httptest.NewRequest(http.MethodPost, "/api/leads/upload", payload)
	req.Header.Set("Authorization", h.token)
	req.Header.Set("Content-Type", mp.FormDataContentType())
	rec := httptest.NewRecorder()
	h.handler.ServeHTTP(rec, req)

	wantStatus(t, rec, http.StatusCreated)
	report := decodeBody(t, rec)
	if report["imported"] != float64(1) {
		t.Errorf("imported = %v, want 1", report["imported"])
	}
}

func TestChatContract(t *testing.T) {
	h := newContractHarness(t, `{"duplicate":false,"confidence":0.9}`)

	rec := h.do(http.MethodPost, "/api/chat", `{"message":"hello","history":[]}`)
	wantStatus(t, rec, http.StatusOK)
	if reply := decodeBody(t, rec)["reply"]; reply != "ok" {
		t.Errorf("reply = %v, want the stub provider's reply", reply)
	}
}

// TestResolveSuggestionsContract is the heart of #47: the full review cycle
// the web's ResolutionView performs, exercised through NewMux — resolve a
// duplicate pair, list suggestions, merge, verify the dedup, verify replays
// and foreign tenants are rejected, and dismiss a second cluster without
// touching its leads.
func TestResolveSuggestionsContract(t *testing.T) {
	h := newContractHarness(t, `{"duplicate":true,"confidence":0.93}`)
	other := h.asTenant("tenant-b")

	rec := h.do(http.MethodPost, "/api/leads", `{"name":"Acme Corp","company":"Acme","email":"a@acme.com"}`)
	wantStatus(t, rec, http.StatusCreated)
	a := decodeBody(t, rec)["id"].(string)
	rec = h.do(http.MethodPost, "/api/leads", `{"name":"Acme Corp.","company":"Acme","email":"a@acme.com"}`)
	wantStatus(t, rec, http.StatusCreated)
	b := decodeBody(t, rec)["id"].(string)

	rec = h.do(http.MethodPost, "/api/resolve", fmt.Sprintf(`{"lead_ids":[%q,%q]}`, a, b))
	wantStatus(t, rec, http.StatusOK)

	rec = h.do(http.MethodGet, "/api/resolve/suggestions", "")
	wantStatus(t, rec, http.StatusOK)
	suggestions, ok := decodeBody(t, rec)["suggestions"].([]any)
	if !ok {
		t.Fatalf("suggestions missing from body: %s", rec.Body.String())
	}
	if len(suggestions) != 1 {
		t.Fatalf("suggestions = %d, want 1 clustered entity", len(suggestions))
	}
	sug, _ := suggestions[0].(map[string]any)
	sugID, _ := sug["id"].(string)
	if sugID == "" || sug["name"] == "" || sug["confidence"] == nil {
		t.Errorf("suggestion payload incomplete: %v", sug)
	}
	refs, _ := sug["leads"].([]any)
	if len(refs) != 2 {
		t.Errorf("suggestion leads = %v, want both duplicates", sug["leads"])
	}

	// Unauthenticated access to the review surface is the same 401 as the
	// resolve route itself.
	rec = h.doNoAuth(http.MethodGet, "/api/resolve/suggestions", "")
	wantStatus(t, rec, http.StatusUnauthorized)

	// Foreign tenants get 404 on merge and dismiss — never a leak.
	rec = other.do(http.MethodPost, "/api/resolve/suggestions/"+sugID+"/merge", "")
	wantStatus(t, rec, http.StatusNotFound)

	rec = h.do(http.MethodPost, "/api/resolve/suggestions/"+sugID+"/merge", "")
	wantStatus(t, rec, http.StatusOK)
	if status := decodeBody(t, rec)["status"]; status != "merged" {
		t.Errorf("status = %v, want merged", status)
	}

	// The dedup is observable through the leads API: exactly one of the
	// pair survives, the suggestion leaves the pending list, and a replay
	// is a 409 rather than a silent second merge.
	aGone := h.do(http.MethodGet, "/api/leads/"+a, "")
	bGone := h.do(http.MethodGet, "/api/leads/"+b, "")
	if (aGone.Code == http.StatusOK) == (bGone.Code == http.StatusOK) {
		t.Errorf("merge must keep exactly one duplicate (a=%d, b=%d)", aGone.Code, bGone.Code)
	}

	rec = h.do(http.MethodGet, "/api/resolve/suggestions", "")
	wantStatus(t, rec, http.StatusOK)
	if remaining, _ := decodeBody(t, rec)["suggestions"].([]any); len(remaining) != 0 {
		t.Errorf("merged suggestion still pending: %v", remaining)
	}

	rec = h.do(http.MethodPost, "/api/resolve/suggestions/"+sugID+"/merge", "")
	wantStatus(t, rec, http.StatusConflict)

	// Dismiss is the pure review decision: retire without touching leads.
	rec = h.do(http.MethodPost, "/api/leads", `{"name":"Initech Solutions","company":"Initech","email":"i@initech.com"}`)
	wantStatus(t, rec, http.StatusCreated)
	c := decodeBody(t, rec)["id"].(string)
	rec = h.do(http.MethodPost, "/api/leads", `{"name":"Initech Solutions.","company":"Initech","email":"i@initech.com"}`)
	wantStatus(t, rec, http.StatusCreated)
	d := decodeBody(t, rec)["id"].(string)

	rec = h.do(http.MethodPost, "/api/resolve", fmt.Sprintf(`{"lead_ids":[%q,%q]}`, c, d))
	wantStatus(t, rec, http.StatusOK)

	rec = h.do(http.MethodGet, "/api/resolve/suggestions", "")
	wantStatus(t, rec, http.StatusOK)
	pending, _ := decodeBody(t, rec)["suggestions"].([]any)
	if len(pending) != 1 {
		t.Fatalf("pending suggestions = %d, want 1", len(pending))
	}
	dismissID := pending[0].(map[string]any)["id"].(string)

	rec = h.do(http.MethodPost, "/api/resolve/suggestions/"+dismissID+"/dismiss", "")
	wantStatus(t, rec, http.StatusOK)
	if status := decodeBody(t, rec)["status"]; status != "dismissed" {
		t.Errorf("status = %v, want dismissed", status)
	}
	for _, id := range []string{c, d} {
		if rec := h.do(http.MethodGet, "/api/leads/"+id, ""); rec.Code != http.StatusOK {
			t.Errorf("dismiss deleted lead %s (status %d)", id, rec.Code)
		}
	}
}
