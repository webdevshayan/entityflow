// Package llm_test pins the shared LLM provider client (issue #11) — the
// OpenAI-compatible chat completions client that #11's chat endpoint uses
// and that #8's resolve pipeline is expected to adopt so key handling lives
// in exactly one place.
//
// Contract under test:
//
//	NewHTTPClient(endpoint, timeout) — per-call timeout, injectable endpoint
//	Complete(ctx, messages, apiKey)  — POSTs {"model", "messages"} to the
//	endpoint with "Authorization: Bearer <apiKey>", parses
//	{"choices":[{"message":{"content": ...}}]} and returns the content.
//	Transport errors, timeouts, 5xx and unparsable replies map to
//	ErrProviderUnavailable; 401/403 map to ErrKeyRejected with the provider's
//	message (callers redact before printing).
//	Redact(message, secret) replaces every occurrence of secret.
package llm

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

const testKey = "sk-user-llm-TEST-KEY"

func chatReply(content string) map[string]any {
	return map[string]any{
		"choices": []map[string]any{
			{"message": map[string]any{"role": "assistant", "content": content}},
		},
	}
}

func TestHTTPClientSendsKeyAndConversation(t *testing.T) {
	var gotAuth string
	var gotPayload map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		if err := json.NewDecoder(r.Body).Decode(&gotPayload); err != nil {
			t.Errorf("decode request payload: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(chatReply("You have 3 new leads."))
	}))
	defer srv.Close()

	client := NewHTTPClient(srv.URL, 5*time.Second)
	reply, err := client.Complete(
		context.Background(),
		[]Message{{Role: RoleUser, Content: "Summarize my leads"}},
		testKey,
	)
	if err != nil {
		t.Fatalf("Complete: %v", err)
	}
	if reply != "You have 3 new leads." {
		t.Fatalf("reply = %q, want the assistant content", reply)
	}
	if gotAuth != "Bearer "+testKey {
		t.Fatalf("Authorization = %q, want the user's key as Bearer", gotAuth)
	}
	if gotPayload["model"] != DefaultModel {
		t.Fatalf("model = %v, want %q", gotPayload["model"], DefaultModel)
	}
	wantMessages := []map[string]any{{"role": "user", "content": "Summarize my leads"}}
	raw, err := json.Marshal(gotPayload["messages"])
	if err != nil {
		t.Fatalf("marshal messages: %v", err)
	}
	var gotMessages []map[string]any
	if err := json.Unmarshal(raw, &gotMessages); err != nil {
		t.Fatalf("unmarshal messages: %v", err)
	}
	if len(gotMessages) != len(wantMessages) {
		t.Fatalf("messages = %v, want %v", gotMessages, wantMessages)
	}
	for i, m := range wantMessages {
		if gotMessages[i]["role"] != m["role"] || gotMessages[i]["content"] != m["content"] {
			t.Fatalf("messages[%d] = %v, want %v", i, gotMessages[i], m)
		}
	}
}

func TestHTTPClientMaps5xxToUnavailable(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, `{"error":{"message":"boom"}}`, http.StatusInternalServerError)
	}))
	defer srv.Close()

	client := NewHTTPClient(srv.URL, 5*time.Second)
	_, err := client.Complete(context.Background(), []Message{{Role: RoleUser, Content: "hi"}}, testKey)

	if !errors.Is(err, ErrProviderUnavailable) {
		t.Fatalf("err = %v, want ErrProviderUnavailable", err)
	}
}

func TestHTTPClientMaps401ToKeyRejected(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, `{"error":{"message":"bad key"}}`, http.StatusUnauthorized)
	}))
	defer srv.Close()

	client := NewHTTPClient(srv.URL, 5*time.Second)
	_, err := client.Complete(context.Background(), []Message{{Role: RoleUser, Content: "hi"}}, testKey)

	if !errors.Is(err, ErrKeyRejected) {
		t.Fatalf("err = %v, want ErrKeyRejected", err)
	}
	var providerErr *ProviderError
	if !errors.As(err, &providerErr) || !strings.Contains(providerErr.Message, "bad key") {
		t.Fatalf("err = %v, want a ProviderError carrying the provider's message", err)
	}
}

func TestHTTPClientTimeoutMapsToUnavailable(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(300 * time.Millisecond)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	client := NewHTTPClient(srv.URL, 100*time.Millisecond)
	_, err := client.Complete(context.Background(), []Message{{Role: RoleUser, Content: "hi"}}, testKey)

	if !errors.Is(err, ErrProviderUnavailable) {
		t.Fatalf("err = %v, want ErrProviderUnavailable on timeout", err)
	}
}

func TestRedactRemovesSecret(t *testing.T) {
	got := Redact("invalid key "+testKey+" — check your settings", testKey)
	if strings.Contains(got, testKey) {
		t.Fatalf("Redact kept the secret: %q", got)
	}
	if !strings.Contains(got, "[redacted]") {
		t.Fatalf("Redact output %q, want a [redacted] marker", got)
	}
	if unchanged := Redact("no secrets here", ""); unchanged != "no secrets here" {
		t.Fatalf("Redact with an empty secret changed the text: %q", unchanged)
	}
}

// TestProviderMessageTruncatesAtRuneBoundary: the raw-body fallback slice
// must end on a rune boundary — a torn multi-byte rune would reach the
// client as invalid UTF-8 (the JSON encoder renders replacement-char noise).
func TestProviderMessageTruncatesAtRuneBoundary(t *testing.T) {
	// 67 three-byte runes = 201 bytes; byte 200 lands inside the 67th rune.
	body := []byte(strings.Repeat("日", 67))

	msg := providerMessage(body)

	want := strings.Repeat("日", 66)
	if msg != want {
		t.Fatalf("providerMessage = %d bytes, want the clean 66-rune prefix (%d bytes)", len(msg), len(want))
	}
	if strings.ContainsRune(msg, utf8.RuneError) {
		t.Fatal("truncated message contains torn-rune replacement characters")
	}
}
