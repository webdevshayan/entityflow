package resolve

import (
	"bytes"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/webdevshayan/entityflow/apps/api/auth"
	"github.com/webdevshayan/entityflow/apps/api/leads"
)

const (
	testSecret = "resolve-test-secret"
	testTenant = "tenant-resolve-1"
	// testKey stands in for the user's BYOK key. Every security test asserts
	// this exact string never leaks into logs or response bodies.
	testKey = "sk-user-byok-DO-NOT-LOG-0123456789abcdef"
)

// signToken mints a valid HS256 JWT for testTenant the same way the auth
// middleware expects (verified subject, unexpired).
func signToken(t *testing.T) string {
	t.Helper()

	claims := jwt.RegisteredClaims{
		Subject:   testTenant,
		ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour)),
	}
	signed, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte(testSecret))
	if err != nil {
		t.Fatalf("sign token: %v", err)
	}

	return signed
}

// seedLead stores one lead owned by testTenant, letting the store mint the
// id and timestamps exactly like production callers do.
func seedLead(t *testing.T, store *leads.InMemoryStore, name, company, email string) leads.Lead {
	t.Helper()

	lead, err := store.Create(leads.Lead{
		TenantID: testTenant,
		Name:     name,
		Company:  company,
		Email:    email,
	})
	if err != nil {
		t.Fatalf("seed lead %q: %v", name, err)
	}

	return lead
}

// capturedCall records one upstream provider request as the mock saw it.
type capturedCall struct {
	authorization string
	body          string
}

// providerMock is an httptest server that plays the LLM provider. It records
// every request (headers + body) so tests can assert the user's key and the
// prompt arrived exactly once, and replies with a configurable status plus a
// configurable JSON body.
type providerMock struct {
	srv    *httptest.Server
	mu     sync.Mutex
	calls  []capturedCall
	delay  time.Duration
	status int
	fields map[string]string
}

// newProviderMock builds a mock that answers every adjudication with the
// given status and an OpenAI-compatible envelope wrapping the verdict JSON
// in content.
func newProviderMock(t *testing.T, status int, content string) *providerMock {
	t.Helper()

	inner, err := json.Marshal(map[string]any{"choices": []any{map[string]any{
		"message": map[string]string{"content": content},
	}}})
	if err != nil {
		t.Fatalf("marshal mock envelope: %v", err)
	}

	return newProviderMockCustom(t, status, map[string]string{"raw": string(inner)}, 0)
}

// newProviderMockCustom is the configurable variant: rawBody replaces the
// whole response body, delay stalls every reply (for the timeout test).
func newProviderMockCustom(t *testing.T, status int, rawBody map[string]string, delay time.Duration) *providerMock {
	t.Helper()

	m := &providerMock{delay: delay, status: status, fields: rawBody}
	m.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		m.mu.Lock()
		m.calls = append(m.calls, capturedCall{authorization: r.Header.Get("Authorization"), body: string(raw)})
		m.mu.Unlock()

		if m.delay > 0 {
			time.Sleep(m.delay)
		}

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(m.status)
		if len(m.fields) > 0 {
			_ = json.NewEncoder(w).Encode(m.fields)
		}
	}))
	t.Cleanup(m.srv.Close)

	return m
}

// recorded returns a copy of the calls captured so far (race-safe).
func (m *providerMock) recorded() []capturedCall {
	m.mu.Lock()
	defer m.mu.Unlock()

	return append([]capturedCall(nil), m.calls...)
}

// handlerWith composes the handler behind auth.RequireAuth exactly the way
// NewMux wires protected routes in production.
func handlerWith(store *leads.InMemoryStore, provider *HTTPProvider) http.Handler {
	return auth.RequireAuth(testSecret)(NewHandler(store, provider))
}

// providerFromMock exposes the mock through the production HTTP client — the
// real wire format is exercised, nothing is stubbed away.
func providerFromMock(m *providerMock) *HTTPProvider {
	return NewHTTPProvider(m.srv.URL, 2*time.Second)
}

// postResolve sends an authenticated POST /api/resolve with an optional BYOK
// key header ("" omits the header entirely).
func postResolve(t *testing.T, h http.Handler, key string) *httptest.ResponseRecorder {
	t.Helper()

	req := httptest.NewRequest(http.MethodPost, "/api/resolve", strings.NewReader("{}"))
	req.Header.Set("Authorization", "Bearer "+signToken(t))
	if key != "" {
		req.Header.Set("X-LLM-API-Key", key)
	}

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	return rec
}

// decodeEntities unmarshals the resolution response envelope.
func decodeEntities(t *testing.T, rec *httptest.ResponseRecorder) []entity {
	t.Helper()

	var out struct {
		Entities []entity `json:"entities"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode response %q: %v", rec.Body.String(), err)
	}

	return out.Entities
}

// errorField extracts the "error" field from a JSON error envelope.
func errorField(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()

	var out struct {
		Error string `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode error envelope %q: %v", rec.Body.String(), err)
	}

	return out.Error
}

// TestResolveRequiresJWT: the resolution endpoint sits behind the same auth
// middleware as every other protected route — no/invalid token is 401 and the
// provider is never consulted.
func TestResolveRequiresJWT(t *testing.T) {
	store := leads.NewInMemoryStore()
	mock := newProviderMock(t, 200, `{"merge": true, "confidence": 0.9}`)
	h := handlerWith(store, providerFromMock(mock))

	for _, tc := range []struct {
		name  string
		token string
	}{
		{name: "no token", token: ""},
		{name: "garbage token", token: "Bearer garbage"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/api/resolve", strings.NewReader("{}"))
			if tc.token != "" {
				req.Header.Set("Authorization", tc.token)
			}
			req.Header.Set("X-LLM-API-Key", testKey)

			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)

			if rec.Code != http.StatusUnauthorized {
				t.Errorf("status = %d, want 401", rec.Code)
			}
			if calls := len(mock.recorded()); calls != 0 {
				t.Errorf("provider calls = %d, want 0", calls)
			}
		})
	}
}

// TestResolveRequiresByokKey: a valid JWT without the user's LLM key is a
// 401 with the dedicated byok_key_required envelope, and the provider is
// never called.
func TestResolveRequiresByokKey(t *testing.T) {
	store := leads.NewInMemoryStore()
	mock := newProviderMock(t, 200, `{"merge": true, "confidence": 0.9}`)
	h := handlerWith(store, providerFromMock(mock))

	rec := postResolve(t, h, "")

	if rec.Code != http.StatusUnauthorized {
		t.Errorf("status = %d, want 401", rec.Code)
	}
	if got := errorField(t, rec); got != "byok_key_required" {
		t.Errorf("error = %q, want byok_key_required", got)
	}
	if calls := len(mock.recorded()); calls != 0 {
		t.Errorf("provider calls = %d, want 0", calls)
	}
}

// TestResolveProviderReceivesKeyAndPromptExactlyOnce: with a valid JWT and
// the BYOK header, the provider mock sees the user's key and a prompt
// covering the duplicate pair — exactly once, never twice.
func TestResolveProviderReceivesKeyAndPromptExactlyOnce(t *testing.T) {
	store := leads.NewInMemoryStore()
	seedLead(t, store, "Acme Corp", "Acme Corp", "billing@acme.com")
	seedLead(t, store, "Acme Corp.", "Acme Corp.", "billing@acme.com")

	mock := newProviderMock(t, 200, `{"merge": true, "confidence": 0.94}`)
	h := handlerWith(store, providerFromMock(mock))

	rec := postResolve(t, h, testKey)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	calls := mock.recorded()
	if len(calls) != 1 {
		t.Fatalf("provider calls = %d, want exactly 1", len(calls))
	}
	if calls[0].authorization != "Bearer "+testKey {
		t.Errorf("mock saw Authorization %q, want the user's key as Bearer credentials", calls[0].authorization)
	}
	for _, want := range []string{"Acme Corp", "Acme Corp.", "billing@acme.com"} {
		if !strings.Contains(calls[0].body, want) {
			t.Errorf("prompt %q does not mention %q", calls[0].body, want)
		}
	}
}

// TestResolveGroupsDuplicatesIntoOneEntity: two duplicate leads resolve into
// a single entity carrying the LLM confidence in [0,1].
func TestResolveGroupsDuplicatesIntoOneEntity(t *testing.T) {
	store := leads.NewInMemoryStore()
	first := seedLead(t, store, "Acme Corp", "Acme Corp", "billing@acme.com")
	second := seedLead(t, store, "Acme Corp.", "Acme Corp.", "billing@acme.com")

	mock := newProviderMock(t, 200, `{"merge": true, "confidence": 0.94}`)
	h := handlerWith(store, providerFromMock(mock))

	rec := postResolve(t, h, testKey)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	entities := decodeEntities(t, rec)
	if len(entities) != 1 {
		t.Fatalf("entities = %d, want 1 merged entity", len(entities))
	}
	e := entities[0]
	if e.Confidence < 0 || e.Confidence > 1 {
		t.Errorf("confidence = %v, want within [0,1]", e.Confidence)
	}
	if e.Confidence != 0.94 {
		t.Errorf("confidence = %v, want the adjudicated 0.94", e.Confidence)
	}
	if len(e.Leads) != 2 {
		t.Fatalf("entity holds %d leads, want 2", len(e.Leads))
	}
	ids := map[string]bool{e.Leads[0].ID: true, e.Leads[1].ID: true}
	if !ids[first.ID] || !ids[second.ID] {
		t.Errorf("entity leads %v missing seeded ids %q %q", ids, first.ID, second.ID)
	}
}

// TestResolveDistinctLeadsStaySeparate: clearly distinct leads produce no
// candidate pair, so the provider is never called and each lead becomes its
// own entity.
func TestResolveDistinctLeadsStaySeparate(t *testing.T) {
	store := leads.NewInMemoryStore()
	seedLead(t, store, "Acme Corp", "Acme Corp", "billing@acme.com")
	seedLead(t, store, "Globex Industries", "Globex Industries", "hello@globex.io")

	mock := newProviderMock(t, 200, `{"merge": true, "confidence": 0.99}`)
	h := handlerWith(store, providerFromMock(mock))

	rec := postResolve(t, h, testKey)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	entities := decodeEntities(t, rec)
	if len(entities) != 2 {
		t.Fatalf("entities = %d, want 2 separate entities", len(entities))
	}
	for _, e := range entities {
		if len(e.Leads) != 1 {
			t.Errorf("entity holds %d leads, want exactly 1 for distinct leads", len(e.Leads))
		}
	}
	if calls := len(mock.recorded()); calls != 0 {
		t.Errorf("provider calls = %d, want 0 — pre-scoring must not consult the LLM for distinct leads", calls)
	}
}

// TestResolveLLMVetoSplitsCluster: when pre-scoring flags a pair but the LLM
// adjudicates against the merge, the leads come back as separate entities.
func TestResolveLLMVetoSplitsCluster(t *testing.T) {
	store := leads.NewInMemoryStore()
	seedLead(t, store, "Acme Corp", "Acme Corp", "billing@acme.com")
	seedLead(t, store, "Acme Corp.", "Acme Corp.", "billing@acme.com")

	mock := newProviderMock(t, 200, `{"merge": false, "confidence": 0.31}`)
	h := handlerWith(store, providerFromMock(mock))

	rec := postResolve(t, h, testKey)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	entities := decodeEntities(t, rec)
	if len(entities) != 2 {
		t.Fatalf("entities = %d, want 2 after LLM veto", len(entities))
	}
	for _, e := range entities {
		if len(e.Leads) != 1 {
			t.Errorf("entity holds %d leads, want 1 after veto", len(e.Leads))
		}
	}
	if calls := len(mock.recorded()); calls != 1 {
		t.Errorf("provider calls = %d, want exactly 1", calls)
	}
}

// TestResolveProvider5xxMapsTo502: an upstream outage surfaces as the 502
// provider_unavailable envelope, never as a crash or leaked internals.
func TestResolveProvider5xxMapsTo502(t *testing.T) {
	store := leads.NewInMemoryStore()
	seedLead(t, store, "Acme Corp", "Acme Corp", "billing@acme.com")
	seedLead(t, store, "Acme Corp.", "Acme Corp.", "billing@acme.com")

	mock := newProviderMockCustom(t, 500, map[string]string{"error": "upstream boom"}, 0)
	h := handlerWith(store, providerFromMock(mock))

	rec := postResolve(t, h, testKey)

	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502; body=%s", rec.Code, rec.Body.String())
	}
	if got := errorField(t, rec); got != "provider_unavailable" {
		t.Errorf("error = %q, want provider_unavailable", got)
	}
	if strings.Contains(rec.Body.String(), testKey) {
		t.Error("502 body leaks the user's key")
	}
}

// TestResolveProviderTimeoutMapsTo502: a hung provider is cut off by the
// client timeout and reported as provider_unavailable.
func TestResolveProviderTimeoutMapsTo502(t *testing.T) {
	store := leads.NewInMemoryStore()
	seedLead(t, store, "Acme Corp", "Acme Corp", "billing@acme.com")
	seedLead(t, store, "Acme Corp.", "Acme Corp.", "billing@acme.com")

	mock := newProviderMockCustom(t, 200, map[string]string{"raw": `{"choices":[{"message":{"content":"{\"merge\": true, \"confidence\": 0.9}"}}]}`}, 400*time.Millisecond)
	slow := NewHTTPProvider(mock.srv.URL, 50*time.Millisecond)
	h := handlerWith(store, slow)

	rec := postResolve(t, h, testKey)

	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502; body=%s", rec.Code, rec.Body.String())
	}
	if got := errorField(t, rec); got != "provider_unavailable" {
		t.Errorf("error = %q, want provider_unavailable", got)
	}
}

// TestResolveProvider401MapsTo402: a rejected user key maps to 402 with the
// provider's message forwarded — with any echo of the key redacted.
func TestResolveProvider401MapsTo402(t *testing.T) {
	store := leads.NewInMemoryStore()
	seedLead(t, store, "Acme Corp", "Acme Corp", "billing@acme.com")
	seedLead(t, store, "Acme Corp.", "Acme Corp.", "billing@acme.com")

	mock := newProviderMockCustom(t, 401, map[string]string{
		"error": "invalid key " + testKey + " rejected by provider",
	}, 0)
	h := handlerWith(store, providerFromMock(mock))

	rec := postResolve(t, h, testKey)

	if rec.Code != http.StatusPaymentRequired {
		t.Fatalf("status = %d, want 402; body=%s", rec.Code, rec.Body.String())
	}
	if got := errorField(t, rec); got != "byok_key_rejected" {
		t.Errorf("error = %q, want byok_key_rejected", got)
	}
	var body struct {
		Message string `json:"message"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode 402 body: %v", err)
	}
	if !strings.Contains(body.Message, "invalid key") {
		t.Errorf("message %q lost the provider context", body.Message)
	}
	if strings.Contains(rec.Body.String(), testKey) {
		t.Error("402 body leaks the user's key echoed by the provider")
	}
}

// TestResolveKeyNeverInLogsOrErrorBodies: across every failure path the
// user's key stays out of captured log output and response payloads — the
// redaction wrapper's contract.
func TestResolveKeyNeverInLogsOrErrorBodies(t *testing.T) {
	var logBuf bytes.Buffer
	log.SetOutput(&logBuf)
	log.SetFlags(0)
	defer func() {
		log.SetOutput(os.Stderr)
		log.SetFlags(log.LstdFlags)
	}()

	store := leads.NewInMemoryStore()
	seedLead(t, store, "Acme Corp", "Acme Corp", "billing@acme.com")
	seedLead(t, store, "Acme Corp.", "Acme Corp.", "billing@acme.com")

	rejecting := newProviderMockCustom(t, 401, map[string]string{"error": "invalid key " + testKey}, 0)
	failing := newProviderMockCustom(t, 500, map[string]string{"error": "boom " + testKey}, 0)

	for name, h := range map[string]http.Handler{
		"provider-401": handlerWith(store, providerFromMock(rejecting)),
		"provider-500": handlerWith(store, providerFromMock(failing)),
	} {
		t.Run(name, func(t *testing.T) {
			rec := postResolve(t, h, testKey)
			if rec.Code == http.StatusOK {
				t.Fatalf("status = 200, want a failure status; body=%s", rec.Body.String())
			}
			if strings.Contains(rec.Body.String(), testKey) {
				t.Errorf("response body leaks the key: %s", rec.Body.String())
			}
		})
	}

	if strings.Contains(logBuf.String(), testKey) {
		t.Errorf("log output leaks the key: %s", logBuf.String())
	}
	if logBuf.Len() == 0 {
		t.Error("expected failure logs to be produced (so redaction is load-bearing)")
	}
}

// TestResolveEmptyOrSingleLeadIs422: with nothing to deduplicate (no leads,
// or a single lead) the endpoint refuses with 422 and never calls the LLM.
func TestResolveEmptyOrSingleLeadIs422(t *testing.T) {
	for _, tc := range []struct {
		name string
		seed int
	}{
		{name: "no leads for tenant", seed: 0},
		{name: "single lead", seed: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := leads.NewInMemoryStore()
			for i := 0; i < tc.seed; i++ {
				seedLead(t, store, "Acme Corp", "Acme Corp", "billing@acme.com")
			}

			mock := newProviderMock(t, 200, `{"merge": true, "confidence": 0.9}`)
			h := handlerWith(store, providerFromMock(mock))

			rec := postResolve(t, h, testKey)

			if rec.Code != http.StatusUnprocessableEntity {
				t.Fatalf("status = %d, want 422; body=%s", rec.Code, rec.Body.String())
			}
			if got := errorField(t, rec); got != "no_candidates" {
				t.Errorf("error = %q, want no_candidates", got)
			}
			if calls := len(mock.recorded()); calls != 0 {
				t.Errorf("provider calls = %d, want 0", calls)
			}
		})
	}
}

// TestNormalizeName pins the deterministic blocking normalization: case and
// punctuation differences must collapse to the same key.
func TestNormalizeName(t *testing.T) {
	tests := []struct{ raw, want string }{
		{"Acme Corp.", "acme corp"},
		{"  ACME   Corp ", "acme corp"},
		{"Acme-Corp!", "acme corp"},
		{"acme corp", "acme corp"},
	}
	for _, tt := range tests {
		if got := normalizeName(tt.raw); got != tt.want {
			t.Errorf("normalizeName(%q) = %q, want %q", tt.raw, got, tt.want)
		}
	}
}

// TestBigramJaccard pins the similarity pre-score boundaries: identical
// names score 1 (candidate), disjoint names score 0 (no candidate).
func TestBigramJaccard(t *testing.T) {
	if got := bigramJaccard("acme corp", "acme corp"); got != 1 {
		t.Errorf("jaccard(identical) = %v, want 1", got)
	}
	if got := bigramJaccard("acme corp", "globex industries"); got != 0 {
		t.Errorf("jaccard(disjoint) = %v, want 0", got)
	}
	similar := bigramJaccard("acme corp", "acme corporation")
	if similar <= 0 || similar >= 1 {
		t.Errorf("jaccard(partial overlap) = %v, want strictly between 0 and 1", similar)
	}
}
