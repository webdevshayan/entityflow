// Package resolve implements POST /api/resolve — the tenant-scoped pipeline
// that clusters duplicate leads into entities with confidence scores (issue
// #8). It builds on the leads CRUD (#4) and sits behind the auth middleware
// (#2) like every other protected route.
//
// BYOK contract: the user's LLM key rides the X-LLM-API-Key header, is held
// in memory for the duration of the request only, and is redacted from every
// log line and error body. The provider client is an injectable interface so
// tests drive a local httptest server instead of real outbound HTTP.
package resolve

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
)

// DefaultLLMURL is the OpenAI-compatible chat completions endpoint used when
// RESOLVE_LLM_URL is unset. Only the endpoint is infrastructure config — the
// user's key itself never comes from the environment (BYOK grep-guard).
const DefaultLLMURL = "https://api.openai.com/v1/chat/completions"

// ProviderTimeout bounds one upstream adjudication call; a hung provider
// surfaces as 502 provider_unavailable instead of pinning the request.
const ProviderTimeout = 15 * time.Second

// defaultModel is the chat model requested from the OpenAI-compatible
// gateway. Temperature 0 keeps adjudications reproducible.
const (
	defaultModel        = "gpt-4o-mini"
	providerTemperature = 0
)

// maxProviderResponse caps how many bytes of a provider reply are read so a
// hostile upstream cannot balloon memory.
const maxProviderResponse = 1 << 20

// ErrProviderUnavailable marks transport failures, timeouts, 5xx replies and
// unparsable verdicts — the handler maps them all to 502.
var ErrProviderUnavailable = errors.New("provider unavailable")

// ErrKeyRejected marks provider 401/403 replies: the user's key was refused,
// mapped by the handler to 402 with the provider's (redacted) message.
var ErrKeyRejected = errors.New("provider rejected the key")

// Verdict is the adjudication result the pipeline needs from the LLM.
type Verdict struct {
	Merge      bool    `json:"merge"`
	Confidence float64 `json:"confidence"`
}

// Provider adjudicates one candidate cluster. Implementations must treat
// apiKey as an in-memory secret: never log it, never persist it, never echo
// it in errors.
type Provider interface {
	Adjudicate(ctx context.Context, prompt, apiKey string) (Verdict, error)
}

// ProviderError distinguishes how the upstream call failed so the handler can
// map status codes without string matching. Message may quote text the
// provider echoed (possibly including the user's key) — callers must pass it
// through redact before writing it anywhere a human or a log can see it.
type ProviderError struct {
	Kind    error
	Message string
}

// Error renders the failure for logs; callers still redact before printing.
func (e *ProviderError) Error() string { return e.Kind.Error() + ": " + e.Message }

// Unwrap lets errors.Is/As match the sentinel kinds.
func (e *ProviderError) Unwrap() error { return e.Kind }

// HTTPProvider is the production Provider: it calls an OpenAI-compatible
// chat completions endpoint authenticated with the caller's own key.
type HTTPProvider struct {
	endpoint string
	client   *http.Client
}

// NewHTTPProvider returns a provider bound to endpoint with a per-call
// timeout. Tests inject a local httptest server URL here, which keeps real
// outbound HTTP out of the suite entirely.
func NewHTTPProvider(endpoint string, timeout time.Duration) *HTTPProvider {
	return &HTTPProvider{endpoint: endpoint, client: &http.Client{Timeout: timeout}}
}

// Adjudicate sends prompt to the chat endpoint as the user (Bearer apiKey)
// and parses the strict-JSON verdict out of the reply content.
func (p *HTTPProvider) Adjudicate(ctx context.Context, prompt, apiKey string) (Verdict, error) {
	payload, err := json.Marshal(map[string]any{
		"model":       defaultModel,
		"temperature": providerTemperature,
		"messages":    []map[string]string{{"role": "user", "content": prompt}},
	})
	if err != nil {
		return Verdict{}, &ProviderError{Kind: ErrProviderUnavailable, Message: "build request payload"}
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.endpoint, bytes.NewReader(payload)) // #nosec G704 -- endpoint is operator configuration (RESOLVE_LLM_URL), never user input
	if err != nil {
		return Verdict{}, &ProviderError{Kind: ErrProviderUnavailable, Message: "build request"}
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+apiKey)

	resp, err := p.client.Do(req) // #nosec G704 -- same operator-configured endpoint; the user's key rides the Authorization header, not the URL
	if err != nil {
		// Transport errors may embed the endpoint URL but never the key:
		// the key travels only in the Authorization header.
		return Verdict{}, &ProviderError{Kind: ErrProviderUnavailable, Message: err.Error()}
	}
	defer func() { _ = resp.Body.Close() }()

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxProviderResponse))
	if err != nil {
		return Verdict{}, &ProviderError{Kind: ErrProviderUnavailable, Message: "read response body"}
	}

	switch {
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return Verdict{}, &ProviderError{Kind: ErrKeyRejected, Message: providerMessage(body)}
	case resp.StatusCode >= 300:
		return Verdict{}, &ProviderError{
			Kind:    ErrProviderUnavailable,
			Message: fmt.Sprintf("provider status %d", resp.StatusCode),
		}
	}

	content, err := chatContent(body)
	if err != nil {
		return Verdict{}, &ProviderError{Kind: ErrProviderUnavailable, Message: "unexpected provider response shape"}
	}

	verdict, err := parseVerdict(content)
	if err != nil {
		return Verdict{}, &ProviderError{Kind: ErrProviderUnavailable, Message: "provider returned no parsable verdict"}
	}

	return verdict, nil
}

// chatContent extracts the assistant message content from a chat completions
// reply.
func chatContent(body []byte) (string, error) {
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

	return parsed.Choices[0].Message.Content, nil
}

// parseVerdict pulls the JSON verdict out of the content, tolerating prose
// around it by scanning to the outermost braces.
func parseVerdict(content string) (Verdict, error) {
	start := strings.Index(content, "{")
	end := strings.LastIndex(content, "}")
	if start < 0 || end <= start {
		return Verdict{}, errors.New("no JSON verdict in provider content")
	}

	var verdict Verdict
	if err := json.Unmarshal([]byte(content[start:end+1]), &verdict); err != nil {
		return Verdict{}, err
	}

	return verdict, nil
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
		return string(body[:maxLen])
	}

	return string(body)
}
