package resolve_test

import (
	"golang.org/x/crypto/bcrypt"

	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/golang-jwt/jwt/v5"

	"github.com/webdevshayan/entityflow/apps/api/auth"
	"github.com/webdevshayan/entityflow/apps/api/leads"
	"github.com/webdevshayan/entityflow/apps/api/resolve"
)

/**
 * Test-first contract for issue #8 — API LLM Entity Resolution BYOK.
 * POST /api/resolve, body {"lead_ids":[...]}:
 *   -> 200 {"entities":[{"id":"ent_..","name":..,"lead_ids":[..],"confidence":0..1}]}
 *   -> 401 {"error":"invalid_token"}            (no JWT)
 *   -> 401 {"error":"byok_key_required"}        (no X-LLM-API-Key header)
 *   -> 402 {"error":"provider_key_rejected","message":"..redacted.."}
 *   -> 422 {"error":"empty_request"}            (no lead_ids)
 *   -> 422 {"error":"no_candidates"}            (<2 tenant leads resolve)
 *   -> 502 {"error":"provider_unavailable"}     (5xx or timeout)
 * The user's LLM key travels on X-LLM-API-Key, lives in memory only, and
 * must never appear in logs or error bodies. The LLM provider is always a
 * local httptest mock behind resolve.Provider — no real outbound HTTP.
 */

const testSecret = "test-signing-secret"

const userKey = "sk-user-key-123"

type capturedCall struct {
	auth string
	body []byte
}

// mockLLM stands in for the LLM provider; respond writes the raw HTTP reply.
func mockLLM(t *testing.T, respond func(w http.ResponseWriter, call capturedCall)) (*httptest.Server, *[]capturedCall) {
	t.Helper()

	var mu sync.Mutex
	calls := &[]capturedCall{}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read provider request body: %v", err)
		}
		mu.Lock()
		*calls = append(*calls, capturedCall{auth: r.Header.Get("Authorization"), body: body})
		mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		respond(w, capturedCall{auth: r.Header.Get("Authorization"), body: body})
	}))
	t.Cleanup(srv.Close)

	return srv, calls
}

func mockReply(content string) func(w http.ResponseWriter, _ capturedCall) {
	return func(w http.ResponseWriter, _ capturedCall) {
		_, _ = fmt.Fprintf(w, `{"choices":[{"message":{"content":%q}}]}`, content)
	}
}

func callCount(calls *[]capturedCall) int { return len(*calls) }

func mounted(t *testing.T, provider resolve.Provider) (http.Handler, *leads.InMemoryStore, *bytes.Buffer) {
	t.Helper()

	store := leads.NewInMemoryStore()
	logBuf := &bytes.Buffer{}
	handler := auth.RequireAuth(testUsers, testSecret)(resolve.NewHandler(store, provider, log.New(logBuf, "", 0), nil))

	return handler, store, logBuf
}

func providerFor(t *testing.T, srv *httptest.Server) resolve.Provider {
	t.Helper()

	return resolve.NewHTTPProvider(srv.URL, "test-model", 50*time.Millisecond)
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

	signed, err := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.RegisteredClaims{
		Subject:   subject,
		ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour)),
	}).SignedString([]byte(testSecret))
	if err != nil {
		t.Fatalf("sign token: %v", err)
	}

	return signed
}

func doResolve(handler http.Handler, token, key, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/api/resolve", strings.NewReader(body))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if key != "" {
		req.Header.Set("X-LLM-API-Key", key)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	return rec
}

func seedLead(t *testing.T, store *leads.InMemoryStore, tenant, name string) leads.Lead {
	t.Helper()

	lead, err := store.Create(leads.Lead{TenantID: tenant, Name: name, Company: name + " Ltd", Email: "c@" + strings.ToLower(strings.ReplaceAll(name, " ", "")) + ".com"})
	if err != nil {
		t.Fatalf("seed lead %q: %v", name, err)
	}

	return lead
}

type resolution struct {
	Entities []struct {
		ID         string   `json:"id"`
		Name       string   `json:"name"`
		LeadIDs    []string `json:"lead_ids"`
		Confidence float64  `json:"confidence"`
	} `json:"entities"`
}

func decodeResolution(t *testing.T, rec *httptest.ResponseRecorder) resolution {
	t.Helper()

	var out resolution
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("response is not a resolution: %v (%s)", err, rec.Body.String())
	}

	return out
}

// TestResolveRequireAuthAndKey: no JWT is 401 invalid_token; with a JWT but
// no X-LLM-API-Key is 401 byok_key_required — and the provider is never
// contacted in either case.
func TestResolveRequireAuthAndKey(t *testing.T) {
	srv, calls := mockLLM(t, mockReply(`{"duplicate":true,"confidence":0.9}`))
	handler, _, _ := mounted(t, providerFor(t, srv))
	token := signToken(t, "tenant-a")
	body := `{"lead_ids":["l1","l2"]}`

	rec := doResolve(handler, "", userKey, body)
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("no-token status = %d, want 401", rec.Code)
	}
	if got := strings.TrimSpace(rec.Body.String()); got != `{"error":"invalid_token"}` {
		t.Errorf("no-token body = %q, want {\"error\":\"invalid_token\"}", got)
	}

	rec = doResolve(handler, token, "", body)
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("no-key status = %d, want 401", rec.Code)
	}
	if got := strings.TrimSpace(rec.Body.String()); got != `{"error":"byok_key_required"}` {
		t.Errorf("no-key body = %q, want {\"error\":\"byok_key_required\"}", got)
	}

	if got := callCount(calls); got != 0 {
		t.Errorf("provider contacted %d times without a user key, want 0", got)
	}
}

// TestResolveForwardsUserKeyOnce: the mock receives the user's key and the
// prompt exactly once; the response clusters the duplicates with a
// confidence in [0,1]; the key never reaches the logs.
func TestResolveForwardsUserKeyOnce(t *testing.T) {
	srv, calls := mockLLM(t, mockReply(`{"duplicate":true,"confidence":0.93}`))
	handler, store, logBuf := mounted(t, providerFor(t, srv))
	token := signToken(t, "tenant-a")

	a := seedLead(t, store, "tenant-a", "Acme Corp")
	b := seedLead(t, store, "tenant-a", "Acme Corp.")

	rec := doResolve(handler, token, userKey, fmt.Sprintf(`{"lead_ids":[%q,%q]}`, a.ID, b.ID))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
	}
	if got := callCount(calls); got != 1 {
		t.Fatalf("provider calls = %d, want exactly 1", got)
	}
	call := (*calls)[0]
	if call.auth != "Bearer "+userKey {
		t.Errorf("provider Authorization = %q, want Bearer %s (the user's own key)", call.auth, userKey)
	}
	prompt := string(call.body)
	if !strings.Contains(prompt, "Acme Corp") || !strings.Contains(prompt, "Acme Corp.") {
		t.Errorf("prompt did not contain both lead names: %s", prompt)
	}

	out := decodeResolution(t, rec)
	if len(out.Entities) != 1 {
		t.Fatalf("entities = %d, want 1 clustered entity", len(out.Entities))
	}
	entity := out.Entities[0]
	if len(entity.LeadIDs) != 2 {
		t.Errorf("entity lead_ids = %v, want both duplicates", entity.LeadIDs)
	}
	if entity.Confidence < 0 || entity.Confidence > 1 {
		t.Errorf("confidence = %f, want within [0,1]", entity.Confidence)
	}
	if !strings.HasPrefix(entity.ID, "ent_") {
		t.Errorf("entity id = %q, want ent_ prefix", entity.ID)
	}
	if !strings.Contains(entity.Name, "Acme") {
		t.Errorf("entity name = %q, want the Acme cluster label", entity.Name)
	}
	if strings.Contains(logBuf.String(), userKey) {
		t.Errorf("captured logs contain the user's key — redaction failed")
	}
}

// TestResolveSeparatesDistinctLeads: clearly distinct leads stay in separate
// entities and the deterministic stages never bother the provider.
func TestResolveSeparatesDistinctLeads(t *testing.T) {
	srv, calls := mockLLM(t, mockReply(`{"duplicate":true,"confidence":0.99}`))
	handler, store, _ := mounted(t, providerFor(t, srv))
	token := signToken(t, "tenant-a")

	a := seedLead(t, store, "tenant-a", "Globex Industries")
	b := seedLead(t, store, "tenant-a", "Initech Solutions")

	rec := doResolve(handler, token, userKey, fmt.Sprintf(`{"lead_ids":[%q,%q]}`, a.ID, b.ID))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
	}
	out := decodeResolution(t, rec)
	if len(out.Entities) != 2 {
		t.Fatalf("entities = %d, want 2 separate entities", len(out.Entities))
	}
	seen := map[string]bool{}
	for _, e := range out.Entities {
		if len(e.LeadIDs) != 1 {
			t.Errorf("entity %q grouped %v, want its single lead only", e.ID, e.LeadIDs)
		}
		for _, id := range e.LeadIDs {
			seen[id] = true
		}
	}
	if !seen[a.ID] || !seen[b.ID] {
		t.Errorf("entities did not cover both leads: seen %v", seen)
	}
	if got := callCount(calls); got != 0 {
		t.Errorf("provider calls = %d, want 0 — distinct leads need no adjudication", got)
	}
}

// TestResolveProviderUnavailable: provider 5xx and timeouts both map to the
// 502 envelope, and a hostile provider echoing the key back cannot leak it
// into the response or the logs.
func TestResolveProviderUnavailable(t *testing.T) {
	token := signToken(t, "tenant-a")

	t.Run("provider 500 with key-echoing body", func(t *testing.T) {
		srv, _ := mockLLM(t, func(w http.ResponseWriter, _ capturedCall) {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = fmt.Fprintf(w, `{"error":{"message":"upstream exploded for key %s"}}`, userKey)
		})
		handler, store, logBuf := mounted(t, providerFor(t, srv))
		a := seedLead(t, store, "tenant-a", "Acme Corp")
		b := seedLead(t, store, "tenant-a", "Acme Corp.")

		rec := doResolve(handler, token, userKey, fmt.Sprintf(`{"lead_ids":[%q,%q]}`, a.ID, b.ID))

		if rec.Code != http.StatusBadGateway {
			t.Fatalf("status = %d, want 502", rec.Code)
		}
		if got := strings.TrimSpace(rec.Body.String()); got != `{"error":"provider_unavailable"}` {
			t.Errorf("body = %q, want {\"error\":\"provider_unavailable\"}", got)
		}
		if strings.Contains(rec.Body.String(), userKey) {
			t.Errorf("response leaked the user's key")
		}
		if strings.Contains(logBuf.String(), userKey) {
			t.Errorf("logs leaked the user's key")
		}
	})

	t.Run("provider timeout", func(t *testing.T) {
		srv, _ := mockLLM(t, func(w http.ResponseWriter, _ capturedCall) {
			time.Sleep(300 * time.Millisecond)
			mockReply(`{"duplicate":true,"confidence":0.9}`)(w, capturedCall{})
		})
		handler, store, _ := mounted(t, providerFor(t, srv))
		a := seedLead(t, store, "tenant-a", "Acme Corp")
		b := seedLead(t, store, "tenant-a", "Acme Corp.")

		rec := doResolve(handler, token, userKey, fmt.Sprintf(`{"lead_ids":[%q,%q]}`, a.ID, b.ID))

		if rec.Code != http.StatusBadGateway {
			t.Fatalf("status = %d, want 502 on provider timeout", rec.Code)
		}
		if got := strings.TrimSpace(rec.Body.String()); got != `{"error":"provider_unavailable"}` {
			t.Errorf("body = %q, want {\"error\":\"provider_unavailable\"}", got)
		}
	})
}

// TestResolveKeyRejectedMapsAndRedacts: a provider 401 (the user's key was
// rejected) maps to 402 with the provider's message — with the key itself
// scrubbed from the message, the body and the logs.
func TestResolveKeyRejectedMapsAndRedacts(t *testing.T) {
	srv, _ := mockLLM(t, func(w http.ResponseWriter, _ capturedCall) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = fmt.Fprintf(w, `{"error":{"message":"Invalid API key %s provided"}}`, userKey)
	})
	handler, store, logBuf := mounted(t, providerFor(t, srv))
	token := signToken(t, "tenant-a")
	a := seedLead(t, store, "tenant-a", "Acme Corp")
	b := seedLead(t, store, "tenant-a", "Acme Corp.")

	rec := doResolve(handler, token, userKey, fmt.Sprintf(`{"lead_ids":[%q,%q]}`, a.ID, b.ID))

	if rec.Code != http.StatusPaymentRequired {
		t.Fatalf("status = %d, want 402 for a rejected provider key", rec.Code)
	}
	var body struct {
		Error   string `json:"error"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("response is not a JSON object: %v", err)
	}
	if body.Error != "provider_key_rejected" {
		t.Errorf("error = %q, want provider_key_rejected", body.Error)
	}
	if body.Message == "" {
		t.Errorf("message is empty, want the (redacted) provider message")
	}
	if strings.Contains(rec.Body.String(), userKey) {
		t.Errorf("response leaked the user's key: %s", rec.Body.String())
	}
	if strings.Contains(logBuf.String(), userKey) {
		t.Errorf("logs leaked the user's key")
	}
}

// TestResolveValidation: an empty body, missing/empty lead_ids, unknown ids
// and a single lead are all 422 — nothing reaches the provider.
func TestResolveValidation(t *testing.T) {
	srv, calls := mockLLM(t, mockReply(`{"duplicate":true,"confidence":0.9}`))
	handler, store, _ := mounted(t, providerFor(t, srv))
	token := signToken(t, "tenant-a")
	only := seedLead(t, store, "tenant-a", "Solo Lead")

	tests := []struct {
		name string
		body string
		want string
	}{
		{name: "empty body", body: "", want: "empty_request"},
		{name: "empty object", body: "{}", want: "empty_request"},
		{name: "empty lead_ids", body: `{"lead_ids":[]}`, want: "empty_request"},
		{name: "unknown ids only", body: `{"lead_ids":["nope","nada"]}`, want: "no_candidates"},
		{name: "single lead", body: fmt.Sprintf(`{"lead_ids":[%q]}`, only.ID), want: "no_candidates"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := doResolve(handler, token, userKey, tt.body)

			if rec.Code != http.StatusUnprocessableEntity {
				t.Fatalf("status = %d, want 422 (body: %s)", rec.Code, rec.Body.String())
			}
			var body struct {
				Error string `json:"error"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatalf("response is not a JSON object: %v", err)
			}
			if body.Error != tt.want {
				t.Errorf("error = %q, want %q", body.Error, tt.want)
			}
		})
	}
	if got := callCount(calls); got != 0 {
		t.Errorf("provider contacted on invalid requests (%d calls), want 0", got)
	}
}

// TestResolveProviderErrorMessageTruncatesAtRuneBoundary: the raw-body
// fallback for an opaque provider 401 must slice at a rune boundary — a torn
// multi-byte rune would reach the client as invalid UTF-8 (the JSON encoder
// renders replacement-char noise in the 402 message).
func TestResolveProviderErrorMessageTruncatesAtRuneBoundary(t *testing.T) {
	opaqueBody := strings.Repeat("日", 67) // 201 bytes; byte 200 tears the 67th rune
	srv, _ := mockLLM(t, func(w http.ResponseWriter, _ capturedCall) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(opaqueBody))
	})
	handler, store, _ := mounted(t, providerFor(t, srv))
	token := signToken(t, "tenant-a")
	a := seedLead(t, store, "tenant-a", "Acme Corp")
	b := seedLead(t, store, "tenant-a", "Acme Corp.")

	rec := doResolve(handler, token, userKey, fmt.Sprintf(`{"lead_ids":[%q,%q]}`, a.ID, b.ID))

	if rec.Code != http.StatusPaymentRequired {
		t.Fatalf("status = %d, want 402 (body: %s)", rec.Code, rec.Body.String())
	}
	var body struct {
		Message string `json:"message"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("response is not a JSON object: %v", err)
	}
	if want := strings.Repeat("日", 66); body.Message != want {
		t.Errorf("message = %d bytes, want the clean 66-rune prefix (%d bytes)", len(body.Message), len(want))
	}
	if strings.ContainsRune(body.Message, utf8.RuneError) {
		t.Errorf("message contains torn-rune replacement characters")
	}
}
