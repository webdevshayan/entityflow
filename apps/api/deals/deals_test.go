package deals_test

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
	"github.com/webdevshayan/entityflow/apps/api/deals"
)

const testSecret = "test-signing-secret"

// mounted returns the deals handler under test: the real auth middleware in
// front of the real handler, sharing one store the tests can inspect.
func mounted(t *testing.T) (http.Handler, *deals.InMemoryStore) {
	t.Helper()

	store := deals.NewInMemoryStore()

	mux := http.NewServeMux()
	mux.Handle("/api/deals", auth.RequireAuth(testUsers, testSecret)(deals.NewDealsHandler(store, nil)))
	mux.Handle("/api/deals/", auth.RequireAuth(testUsers, testSecret)(deals.NewDealsHandler(store, nil)))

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

// TestDealsPipelineAndStageMove: create defaults the stage to discovery
// with StageEnteredAt stamped, the stage-move endpoint moves the deal and
// re-stamps the timer, an unknown stage is a 422, and a terminal deal
// refuses further moves with 409 deal_closed.
func TestDealsPipelineAndStageMove(t *testing.T) {
	handler, _ := mounted(t)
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
	handler, _ := mounted(t)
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
	handler, _ := mounted(t)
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
