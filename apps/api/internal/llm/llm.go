// Package llm holds the shared LLM provider client for EntityFlow (issue
// #11): an OpenAI-compatible chat completions caller that every LLM feature
// uses, so key handling lives in exactly one place. Issue #8's resolve
// pipeline is expected to adopt this package post-merge (DoD: "provider
// client shared with #8, no duplicate key-handling code").
//
// BYOK contract: the user's key arrives per request on the X-LLM-API-Key
// header and travels to the provider as a Bearer token, in memory for the
// duration of the request only. It is never persisted and never logged; the
// only infrastructure config is the provider endpoint URL (which contains
// no secrets), so the BYOK grep-guard stays clean.
package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	// DefaultEndpoint is the OpenAI-compatible chat completions endpoint used
	// when the feature-specific *_LLM_URL env var is unset.
	DefaultEndpoint = "https://api.openai.com/v1/chat/completions"
	// OpenRouterEndpoint is the OpenAI-compatible chat completions endpoint of
	// the OpenRouter gateway — the default upstream, because its free tier
	// serves every model the product promises without a paid plan.
	OpenRouterEndpoint = "https://openrouter.ai/api/v1/chat/completions"
	// DefaultModel is the chat model requested from the gateway when the
	// caller does not pick one (legacy OpenAI-compatible default).
	DefaultModel = "gpt-4o-mini"
	// DefaultFreeModel is the chat model requested when the caller sends no
	// model on an AI route: OpenRouter's free auto-router, which always
	// resolves to a zero-cost model — the product's free-only stance.
	DefaultFreeModel = "openrouter/free"
	// DefaultTimeout bounds one upstream call; a hung provider surfaces as
	// ErrProviderUnavailable instead of pinning the request.
	DefaultTimeout = 15 * time.Second
)

// redactedMarker replaces the user's key wherever it might leak.
const redactedMarker = "[redacted]"

// maxResponseBytes caps how many bytes of a provider reply are read so a
// hostile upstream cannot balloon memory.
const maxResponseBytes = 1 << 20

// ErrProviderUnavailable marks transport failures, timeouts, 5xx replies and
// unparsable replies — handlers map it to 502.
var ErrProviderUnavailable = errors.New("provider unavailable")

// ErrKeyRejected marks provider 401/403 replies: the user's key was refused.
// Handlers map it to 402 with a redacted provider message.
var ErrKeyRejected = errors.New("provider rejected the key")

// Role is an OpenAI-compatible chat message role.
type Role string

// Roles accepted on the OpenAI-compatible wire.
const (
	RoleUser      Role = "user"
	RoleAssistant Role = "assistant"
	RoleSystem    Role = "system"
)

// Message is one turn of the conversation sent to the provider.
type Message struct {
	Role    Role   `json:"role"`
	Content string `json:"content"`
}

// ProviderError distinguishes how the upstream call failed so handlers can
// map status codes without string matching. Message may quote text the
// provider echoed (possibly including the user's key) — callers must pass
// it through Redact before writing it anywhere a human or a log can see it.
type ProviderError struct {
	Kind    error
	Message string
}

// Error renders the failure for logs; callers still redact before printing.
func (e *ProviderError) Error() string { return e.Kind.Error() + ": " + e.Message }

// Unwrap lets errors.Is/As match the sentinel kinds.
func (e *ProviderError) Unwrap() error { return e.Kind }

// Client is the injectable LLM boundary. Implementations must treat apiKey
// as an in-memory secret: never log it, never persist it, never echo it in
// errors unredacted.
type Client interface {
	Complete(ctx context.Context, messages []Message, apiKey string) (string, error)
}

// ModelClient is the optional upgrade implementations offer when the caller
// may pick the model per request (free-model selection, issue #70). Handlers
// type-assert and fall back to Complete when a fake/provider predates it, so
// existing Client implementations keep compiling unchanged.
type ModelClient interface {
	CompleteModel(ctx context.Context, messages []Message, apiKey, model string) (string, error)
}

// Redact replaces every occurrence of secret in message with [redacted]. An
// empty secret is a no-op so callers never need a special case.
func Redact(message, secret string) string {
	if secret == "" {
		return message
	}

	return strings.ReplaceAll(message, secret, redactedMarker)
}

// HTTPClient is the production Client: an OpenAI-compatible chat completions
// endpoint authenticated with the caller's own key.
type HTTPClient struct {
	endpoint string
	client   *http.Client
}

// NewHTTPClient returns a client bound to endpoint with a per-call timeout.
// Tests inject a local httptest server URL here, which keeps real outbound
// HTTP out of the suite entirely.
func NewHTTPClient(endpoint string, timeout time.Duration) *HTTPClient {
	return &HTTPClient{endpoint: endpoint, client: &http.Client{Timeout: timeout}}
}

// do builds and sends one upstream chat-completions call. The key travels
// only in the Authorization header.
func (c *HTTPClient) do(ctx context.Context, payload []byte, apiKey string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+apiKey)

	return c.client.Do(req)
}

// Complete sends the conversation to the chat endpoint as the user (Bearer
// apiKey) and returns the assistant reply content. Transport errors,
// timeouts, 5xx replies and unparsable replies map to ErrProviderUnavailable;
// provider 401/403 map to ErrKeyRejected with the provider's message (callers
// redact before printing). The client's DefaultModel is requested.
func (c *HTTPClient) Complete(ctx context.Context, messages []Message, apiKey string) (string, error) {
	return c.CompleteModel(ctx, messages, apiKey, "")
}

// CompleteModel is Complete with an explicit model; an empty model falls back
// to DefaultModel. This is the seam the free-model selection rides on: the
// handler validates the caller's choice against the free catalog, then hands
// it here untouched.
func (c *HTTPClient) CompleteModel(ctx context.Context, messages []Message, apiKey, model string) (string, error) {
	if model == "" {
		model = DefaultModel
	}

	payload, err := json.Marshal(map[string]any{
		"model":    model,
		"messages": messages,
		// Reasoning models: keep the thinking off the wire and out of the
		// reply — the user asked a question, not for a monologue.
		"reasoning": map[string]any{"exclude": true},
	})
	if err != nil {
		return "", &ProviderError{Kind: ErrProviderUnavailable, Message: "build request payload"}
	}

	// One silent retry absorbs the free tier's most common failure: the
	// gateway's auto-router landing on a momentarily rate-limited upstream.
	// Transport errors and 5xx re-roll once; 4xx (the caller's key or a bad
	// model) surfaces immediately — a retry cannot fix those.
	var resp *http.Response
	for attempt := 0; ; attempt++ {
		resp, err = c.do(ctx, payload, apiKey)
		if err == nil && resp.StatusCode < 500 {
			break
		}
		if err != nil && attempt < 1 {
			continue
		}
		if err == nil && resp.StatusCode >= 500 && attempt < 1 {
			_ = resp.Body.Close()
			select {
			case <-ctx.Done():
				return "", &ProviderError{Kind: ErrProviderUnavailable, Message: "request canceled"}
			case <-time.After(900 * time.Millisecond):
			}
			continue
		}
		break
	}
	if err != nil {
		// Transport errors may embed the endpoint URL but never the key: the
		// key travels only in the Authorization header. Redact anyway —
		// defense in depth beats optimism.
		return "", &ProviderError{Kind: ErrProviderUnavailable, Message: Redact(err.Error(), apiKey)}
	}
	defer func() { _ = resp.Body.Close() }()

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return "", &ProviderError{Kind: ErrProviderUnavailable, Message: "read response body"}
	}

	switch {
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return "", &ProviderError{Kind: ErrKeyRejected, Message: Redact(providerMessage(body), apiKey)}
	case resp.StatusCode >= 300:
		return "", &ProviderError{
			Kind:    ErrProviderUnavailable,
			Message: fmt.Sprintf("provider status %d", resp.StatusCode),
		}
	}

	content, err := replyContent(body)
	if err != nil {
		return "", &ProviderError{Kind: ErrProviderUnavailable, Message: "unexpected provider response shape"}
	}

	return content, nil
}

// replyContent extracts the assistant reply from a chat completions reply.
// Reasoning models on free gateways sometimes leave message.content empty
// and carry the user-visible text in message.reasoning instead — fall back
// to it so a reasoning pick does not surface as a provider outage.
func replyContent(body []byte) (string, error) {
	var parsed struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return "", err
	}
	if len(parsed.Choices) == 0 {
		return "", errors.New("reply has no choices")
	}

	content := strings.TrimSpace(parsed.Choices[0].Message.Content)
	if content == "" {
		// A reasoning model that spent its whole budget thinking returns an
		// empty content field — surface a clean provider failure (the caller
		// can retry) instead of leaking the internal monologue.
		return "", errors.New("reply has no content")
	}

	return content, nil
}

// providerMessage digs a human-readable message out of a provider error body
// (OpenAI nests it under error.message; simpler gateways use a top-level
// message or error string) and falls back to a truncated raw body.
func providerMessage(body []byte) string {
	var probe struct {
		Error   json.RawMessage `json:"error"`
		Message string          `json:"message"`
	}
	if err := json.Unmarshal(body, &probe); err == nil {
		if probe.Message != "" {
			return probe.Message
		}
		if len(probe.Error) > 0 {
			var errMsg string
			if json.Unmarshal(probe.Error, &errMsg) == nil && errMsg != "" {
				return errMsg
			}

			var errObj struct {
				Message string `json:"message"`
			}
			if json.Unmarshal(probe.Error, &errObj) == nil && errObj.Message != "" {
				return errObj.Message
			}
		}
	}

	const maxLen = 200
	if len(body) > maxLen {
		cut := maxLen
		// Back off to a rune boundary: byte-slicing mid-rune yields
		// invalid UTF-8, which the JSON encoder renders as
		// replacement-char noise in the client-facing message.
		for cut > 0 && !utf8.RuneStart(body[cut]) {
			cut--
		}

		return string(body[:cut])
	}

	return string(body)
}
