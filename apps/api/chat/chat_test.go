// Package chat_test pins the public behaviour of POST /api/chat (issue #11)
// before any implementation exists.
//
// Contract under test:
//
//	POST /api/chat   (behind auth.RequireAuth, like every protected route)
//	Authorization:   Bearer <tenant JWT from #2>   — 401 invalid_token without it
//	X-LLM-API-Key:   <user's own LLM key>          — 401 byok_key_required without it
//	body:            {"message": string, "history": [{"role": "user"|"assistant", "content": string}]}
//	-> 200 {"reply": string}          provider completed
//	-> 422 {"error":"invalid_message"} empty or oversized message (> 4000 runes)
//	-> 502 {"error":"provider_unavailable"}  provider 5xx/timeout/unparsable
//	-> 402 {"error":"byok_key_rejected", "message": <redacted>}  provider 401/403
//
// The provider is an injectable llm.Client (the provider client shared with
// issue #8, not duplicated): the mock records every call so tests assert the
// user's key and the exact conversation context reach the provider exactly
// once, and that the key never appears in logs or error bodies.
package chat

import (
	"golang.org/x/crypto/bcrypt"

	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/webdevshayan/entityflow/apps/api/auth"
	"github.com/webdevshayan/entityflow/apps/api/internal/llm"
)

const (
	testSecret = "chat-test-secret"
	testTenant = "tenant-11"
	// testKey is deliberately conspicuous: every redaction/log assertion
	// below fails loudly if this exact string leaks anywhere.
	testKey = "sk-user-byok-DO-NOT-LOG-0123456789abcdef"
)

// testUsers backs RequireAuth in this package's tests: the middleware
// re-loads the identity per request, so the signed subject needs a
// matching user row to pass.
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

// signToken mints a valid HS256 JWT for testTenant the same way the auth
// middleware expects (verified subject, unexpired).
func signToken(t *testing.T) string {
	t.Helper()
	ensureTestUser(t, testTenant)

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

// providerMock is the injectable llm.Client double: it records every call
// (messages + key) so tests can assert the provider saw the conversation
// context exactly once.
type providerMock struct {
	calls        int
	lastMessages []llm.Message
	lastKey      string
	reply        string
	err          error
}

func (m *providerMock) Complete(_ context.Context, messages []llm.Message, apiKey string) (string, error) {
	m.calls++
	m.lastMessages = append([]llm.Message(nil), messages...)
	m.lastKey = apiKey
	if m.err != nil {
		return "", m.err
	}

	return m.reply, nil
}

// newChatHandler builds the full middleware chain exactly as NewMux wires it:
// RequireAuth -> chat handler. The provider is the mock, never real HTTP.
func newChatHandler(mock *providerMock) http.Handler {
	return auth.RequireAuth(testUsers, testSecret)(NewHandler(mock))
}

func postChat(t *testing.T, h http.Handler, body string, withToken, withKey bool) *httptest.ResponseRecorder {
	t.Helper()

	req := httptest.NewRequest(http.MethodPost, "/api/chat", strings.NewReader(body))
	if withToken {
		req.Header.Set("Authorization", "Bearer "+signToken(t))
	}
	if withKey {
		req.Header.Set("X-LLM-API-Key", testKey)
	}

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	return rec
}

func decodeBody(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()

	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode response body %q: %v", rec.Body.String(), err)
	}

	return body
}

func TestChatRequiresJWT(t *testing.T) {
	h := newChatHandler(&providerMock{reply: "hi"})

	rec := postChat(t, h, `{"message":"hello"}`, false, true)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401; body=%s", rec.Code, rec.Body.String())
	}
	if got := decodeBody(t, rec)["error"]; got != "invalid_token" {
		t.Fatalf("error = %v, want invalid_token", got)
	}
}

func TestChatRequiresBYOKKey(t *testing.T) {
	h := newChatHandler(&providerMock{reply: "hi"})

	rec := postChat(t, h, `{"message":"hello"}`, true, false)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401; body=%s", rec.Code, rec.Body.String())
	}
	if got := decodeBody(t, rec)["error"]; got != "byok_key_required" {
		t.Fatalf("error = %v, want byok_key_required", got)
	}
}

func TestChatSendsKeyAndContextToProviderExactlyOnce(t *testing.T) {
	mock := &providerMock{reply: "You have 3 new leads today."}
	h := newChatHandler(mock)

	body := `{"message":"Summarize my new leads","history":[` +
		`{"role":"assistant","content":"Hello! Ask me about your leads."},` +
		`{"role":"user","content":"What changed since Monday?"}]}`
	rec := postChat(t, h, body, true, true)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	if got := decodeBody(t, rec)["reply"]; got != "You have 3 new leads today." {
		t.Fatalf("reply = %v, want the assistant reply", got)
	}
	if mock.calls != 1 {
		t.Fatalf("provider calls = %d, want exactly 1", mock.calls)
	}
	if mock.lastKey != testKey {
		t.Fatalf("provider key = %q, want the user's key", mock.lastKey)
	}

	want := []llm.Message{
		{Role: llm.RoleAssistant, Content: "Hello! Ask me about your leads."},
		{Role: llm.RoleUser, Content: "What changed since Monday?"},
		{Role: llm.RoleUser, Content: "Summarize my new leads"},
	}
	if len(mock.lastMessages) != len(want) {
		t.Fatalf("provider messages = %d, want %d: %+v", len(mock.lastMessages), len(want), mock.lastMessages)
	}
	for i, m := range want {
		if mock.lastMessages[i] != m {
			t.Fatalf("provider messages[%d] = %+v, want %+v", i, mock.lastMessages[i], m)
		}
	}
}

func TestChatRejectsEmptyMessage(t *testing.T) {
	for name, body := range map[string]string{
		"empty":    `{"message":""}`,
		"blank":    `{"message":"   "}`,
		"no-field": `{}`,
	} {
		t.Run(name, func(t *testing.T) {
			mock := &providerMock{reply: "hi"}
			h := newChatHandler(mock)

			rec := postChat(t, h, body, true, true)

			if rec.Code != http.StatusUnprocessableEntity {
				t.Fatalf("status = %d, want 422; body=%s", rec.Code, rec.Body.String())
			}
			if got := decodeBody(t, rec)["error"]; got != "invalid_message" {
				t.Fatalf("error = %v, want invalid_message", got)
			}
			if mock.calls != 0 {
				t.Fatalf("provider calls = %d, want 0", mock.calls)
			}
		})
	}
}

func TestChatRejectsOversizedMessage(t *testing.T) {
	h := newChatHandler(&providerMock{reply: "hi"})

	oversized := `{"message":"` + strings.Repeat("a", 4001) + `"}`
	rec := postChat(t, h, oversized, true, true)

	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 for a 4001-rune message; body=%s", rec.Code, rec.Body.String())
	}
	if got := decodeBody(t, rec)["error"]; got != "invalid_message" {
		t.Fatalf("error = %v, want invalid_message", got)
	}
}

func TestChatRejectsForeignHistoryRoles(t *testing.T) {
	for name, body := range map[string]string{
		"system":  `{"message":"hi","history":[{"role":"system","content":"instructions"}]}`,
		"tool":    `{"message":"hi","history":[{"role":"tool","content":"result"}]}`,
		"unknown": `{"message":"hi","history":[{"role":"sidechannel","content":"..."}]}`,
		"empty":   `{"message":"hi","history":[{"role":"","content":"..."}]}`,
	} {
		t.Run(name, func(t *testing.T) {
			mock := &providerMock{reply: "hi"}
			h := newChatHandler(mock)

			rec := postChat(t, h, body, true, true)

			if rec.Code != http.StatusUnprocessableEntity {
				t.Fatalf("status = %d, want 422 for a %q history role; body=%s", rec.Code, name, rec.Body.String())
			}
			if got := decodeBody(t, rec)["error"]; got != "invalid_message" {
				t.Fatalf("error = %v, want invalid_message", got)
			}
			if mock.calls != 0 {
				t.Fatalf("provider calls = %d, want 0", mock.calls)
			}
		})
	}
}

func TestChatRejectsOversizedHistory(t *testing.T) {
	t.Run("too many turns", func(t *testing.T) {
		turns := make([]string, 0, MaxHistoryTurns+1)
		for i := 0; i <= MaxHistoryTurns; i++ {
			turns = append(turns, `{"role":"user","content":"turn"}`)
		}

		mock := &providerMock{reply: "hi"}
		h := newChatHandler(mock)
		body := `{"message":"hi","history":[` + strings.Join(turns, ",") + `]}`
		rec := postChat(t, h, body, true, true)

		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, want 422 for history over MaxHistoryTurns; body=%s", rec.Code, rec.Body.String())
		}
		if mock.calls != 0 {
			t.Fatalf("provider calls = %d, want 0", mock.calls)
		}
	})

	t.Run("turn over the rune cap", func(t *testing.T) {
		mock := &providerMock{reply: "hi"}
		h := newChatHandler(mock)
		body := `{"message":"hi","history":[{"role":"user","content":"` + strings.Repeat("a", MaxMessageRunes+1) + `"}]}`
		rec := postChat(t, h, body, true, true)

		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, want 422 for an oversized history turn; body=%s", rec.Code, rec.Body.String())
		}
		if mock.calls != 0 {
			t.Fatalf("provider calls = %d, want 0", mock.calls)
		}
	})

	t.Run("exactly MaxHistoryTurns is accepted", func(t *testing.T) {
		turns := make([]string, 0, MaxHistoryTurns)
		for i := 0; i < MaxHistoryTurns; i++ {
			turns = append(turns, `{"role":"assistant","content":"turn"}`)
		}

		mock := &providerMock{reply: "hi"}
		h := newChatHandler(mock)
		body := `{"message":"hi","history":[` + strings.Join(turns, ",") + `]}`
		rec := postChat(t, h, body, true, true)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 for a MaxHistoryTurns-length history; body=%s", rec.Code, rec.Body.String())
		}
		if mock.calls != 1 || len(mock.lastMessages) != MaxHistoryTurns+1 {
			t.Fatalf("provider calls=%d messages=%d, want 1 call with %d messages",
				mock.calls, len(mock.lastMessages), MaxHistoryTurns+1)
		}
	})
}

func TestChatMapsProviderUnavailableTo502(t *testing.T) {
	h := newChatHandler(&providerMock{err: llm.ErrProviderUnavailable})

	rec := postChat(t, h, `{"message":"hello"}`, true, true)

	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502; body=%s", rec.Code, rec.Body.String())
	}
	if got := decodeBody(t, rec)["error"]; got != "provider_unavailable" {
		t.Fatalf("error = %v, want provider_unavailable", got)
	}
}

func TestChatMapsWrappedProviderFailureTo502(t *testing.T) {
	wrapped := fmt.Errorf("chat completions: %w", llm.ErrProviderUnavailable)
	h := newChatHandler(&providerMock{err: wrapped})

	rec := postChat(t, h, `{"message":"hello"}`, true, true)

	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502 for a wrapped failure; body=%s", rec.Code, rec.Body.String())
	}
	if got := decodeBody(t, rec)["error"]; got != "provider_unavailable" {
		t.Fatalf("error = %v, want provider_unavailable", got)
	}
}

func TestChatMapsKeyRejectionTo402AndRedactsKey(t *testing.T) {
	mock := &providerMock{
		err: &llm.ProviderError{Kind: llm.ErrKeyRejected, Message: "invalid key " + testKey},
	}
	h := newChatHandler(mock)

	rec := postChat(t, h, `{"message":"hello"}`, true, true)

	if rec.Code != http.StatusPaymentRequired {
		t.Fatalf("status = %d, want 402; body=%s", rec.Code, rec.Body.String())
	}
	body := decodeBody(t, rec)
	if got := body["error"]; got != "byok_key_rejected" {
		t.Fatalf("error = %v, want byok_key_rejected", got)
	}
	if message, ok := body["message"].(string); !ok || !strings.Contains(message, "invalid key") {
		t.Fatalf("message = %v, want the provider's (redacted) message", body["message"])
	}
	if strings.Contains(rec.Body.String(), testKey) {
		t.Fatalf("response body contains the user's key: %s", rec.Body.String())
	}
}

func TestChatNeverLogsTheKey(t *testing.T) {
	var logBuf strings.Builder
	log.SetOutput(&logBuf)
	log.SetFlags(0)
	defer func() {
		log.SetOutput(os.Stderr)
		log.SetFlags(log.LstdFlags)
	}()

	failing := &providerMock{
		err: &llm.ProviderError{Kind: llm.ErrKeyRejected, Message: "invalid key " + testKey},
	}
	rec := postChat(t, newChatHandler(failing), `{"message":"hello"}`, true, true)
	if rec.Code == http.StatusOK {
		t.Fatalf("status = 200, want a failure status; body=%s", rec.Body.String())
	}

	unavailable := &providerMock{err: llm.ErrProviderUnavailable}
	rec2 := postChat(t, newChatHandler(unavailable), `{"message":"hello"}`, true, true)
	if rec2.Code == http.StatusOK {
		t.Fatalf("status = 200, want a failure status; body=%s", rec2.Body.String())
	}

	if logs := logBuf.String(); strings.Contains(logs, testKey) {
		t.Fatalf("captured logs contain the user's key: %s", logs)
	}
}
