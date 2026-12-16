// Package resolve clusters duplicate leads into entities (issue #8).
// POST /api/resolve runs deterministic blocking, similarity pre-scoring and
// LLM adjudication behind the Provider interface below, using the user's own
// LLM key from the X-LLM-API-Key header. The key is forwarded per call and
// never persisted.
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
	"unicode/utf8"
)

// LeadRef is the provider-facing projection of one lead: the fields the
// adjudication prompt needs, nothing more.
type LeadRef struct {
	Name    string
	Company string
	Email   string
}

// Verdict is one adjudication outcome.
type Verdict struct {
	Duplicate  bool
	Confidence float64
}

// ErrUnavailable marks provider 5xx responses, timeouts and unparsable
// verdicts — all mapped to the 502 envelope.
var ErrUnavailable = errors.New("provider unavailable")

// KeyRejectedError marks provider 401/403 responses for the user's key.
type KeyRejectedError struct {
	Message string
}

func (e *KeyRejectedError) Error() string { return e.Message }

// Provider adjudicates one candidate pair per call. Implementations must use
// apiKey only for this request.
type Provider interface {
	Adjudicate(ctx context.Context, apiKey string, left, right LeadRef) (Verdict, error)
}

// HTTPProvider speaks the OpenAI chat-completions dialect against any
// compatible base URL.
type HTTPProvider struct {
	baseURL string
	model   string
	client  *http.Client
}

// NewHTTPProvider builds a provider client with a per-request timeout.
func NewHTTPProvider(baseURL, model string, timeout time.Duration) *HTTPProvider {
	return &HTTPProvider{
		baseURL: strings.TrimRight(baseURL, "/"),
		model:   model,
		client:  &http.Client{Timeout: timeout},
	}
}

// WithModel returns a shallow copy bound to the given model — the per-request
// seam the free-model selection rides on (issue #70). The receiver is never
// mutated: the handler shares one provider across concurrent requests, while
// the http.Client inside stays shared (it is safe for concurrent use).
func (p *HTTPProvider) WithModel(model string) Provider {
	cp := *p
	cp.model = model

	return &cp
}

// adjudicationVerdict mirrors the JSON the prompt asks the model to answer.
type adjudicationVerdict struct {
	Duplicate  bool    `json:"duplicate"`
	Confidence float64 `json:"confidence"`
}

// chatResponse mirrors the OpenAI chat-completions envelope.
type chatResponse struct {
	Choices []struct {
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
	} `json:"choices"`
}

// errorEnvelope mirrors the OpenAI error body ({"error":{"message":..}}).
type errorEnvelope struct {
	Error struct {
		Message string `json:"message"`
	} `json:"error"`
	Message string `json:"message"`
}

// adjudicationPrompt renders the pair and demands a strict JSON verdict.
func adjudicationPrompt(left, right LeadRef) string {
	return fmt.Sprintf(
		"Two CRM records follow. Decide whether they refer to the same real-world company.\n"+
			"Record A: name=%q company=%q email=%q\n"+
			"Record B: name=%q company=%q email=%q\n"+
			"Answer with JSON only: {\"duplicate\": true|false, \"confidence\": 0.0-1.0}",
		left.Name, left.Company, left.Email, right.Name, right.Company, right.Email,
	)
}

// Adjudicate performs one chat completion for the pair.
func (p *HTTPProvider) Adjudicate(ctx context.Context, apiKey string, left, right LeadRef) (Verdict, error) {
	payload, err := json.Marshal(map[string]any{
		"model": p.model,
		"messages": []map[string]string{
			{"role": "user", "content": adjudicationPrompt(left, right)},
		},
		"temperature": 0,
	})
	if err != nil {
		return Verdict{}, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}

	// #nosec G704 -- baseURL is operator configuration (LLM_BASE_URL env via
	// NewHTTPProvider), never request input; the user's BYOK key travels only
	// in the Authorization header, never in the URL.
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.baseURL+"/chat/completions", bytes.NewReader(payload))
	if err != nil {
		return Verdict{}, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+apiKey)

	// #nosec G704 -- request target built exclusively from operator config.
	resp, err := p.client.Do(req)
	if err != nil {
		return Verdict{}, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	defer func() {
		if cerr := resp.Body.Close(); cerr != nil {
			_ = cerr // best-effort drain; the verdict below already succeeded or failed
		}
	}()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return Verdict{}, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}

	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return Verdict{}, &KeyRejectedError{Message: providerMessage(body)}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return Verdict{}, fmt.Errorf("%w: status %d", ErrUnavailable, resp.StatusCode)
	}

	var chat chatResponse
	if err := json.Unmarshal(body, &chat); err != nil || len(chat.Choices) == 0 {
		return Verdict{}, fmt.Errorf("%w: empty provider response", ErrUnavailable)
	}

	verdict, err := parseVerdict(chat.Choices[0].Message.Content)
	if err != nil {
		return Verdict{}, err
	}

	return verdict, nil
}

// providerMessage extracts a human-readable message from a provider error
// body, falling back to a truncated raw body. The caller redacts it before
// storing or logging.
func providerMessage(body []byte) string {
	var envelope errorEnvelope
	if err := json.Unmarshal(body, &envelope); err == nil {
		if envelope.Error.Message != "" {
			return envelope.Error.Message
		}
		if envelope.Message != "" {
			return envelope.Message
		}
	}

	const maxRaw = 200
	raw := string(body)
	if len(raw) > maxRaw {
		cut := maxRaw
		// Back off to a rune boundary: byte-slicing mid-rune yields
		// invalid UTF-8, which the JSON encoder renders as
		// replacement-char noise in the client-facing 402 message.
		for cut > 0 && !utf8.RuneStart(raw[cut]) {
			cut--
		}

		raw = raw[:cut]
	}

	return strings.TrimSpace(raw)
}

// parseVerdict pulls the JSON object out of a (possibly fenced) completion.
func parseVerdict(content string) (Verdict, error) {
	start := strings.Index(content, "{")
	end := strings.LastIndex(content, "}")
	if start < 0 || end <= start {
		return Verdict{}, fmt.Errorf("%w: no verdict JSON in %q", ErrUnavailable, content)
	}

	var v adjudicationVerdict
	if err := json.Unmarshal([]byte(content[start:end+1]), &v); err != nil {
		return Verdict{}, fmt.Errorf("%w: bad verdict JSON: %v", ErrUnavailable, err)
	}
	if v.Confidence < 0 {
		v.Confidence = 0
	}
	if v.Confidence > 1 {
		v.Confidence = 1
	}

	return Verdict(v), nil
}
