package chat

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/webdevshayan/entityflow/apps/api/auth"
	"github.com/webdevshayan/entityflow/apps/api/internal/llm"
)

// modelMock is the llm.ModelClient double: it records the model the handler
// picked, so the free-selection dispatch (issue #70) is pinned end to end.
type modelMock struct {
	calls     int
	lastModel string
	lastKey   string
	reply     string
}

func (m *modelMock) Complete(_ context.Context, _ []llm.Message, apiKey string) (string, error) {
	m.calls++
	m.lastKey = apiKey
	m.lastModel = llm.DefaultModel

	return m.reply, nil
}

func (m *modelMock) CompleteModel(_ context.Context, _ []llm.Message, apiKey, model string) (string, error) {
	m.calls++
	m.lastKey = apiKey
	m.lastModel = model

	return m.reply, nil
}

// newModelChatHandler wires the mock behind RequireAuth with the injected
// validator — the hermetic seam, so the suite never fetches the live catalog.
func newModelChatHandler(mock *modelMock, validate func(context.Context, string) error) http.Handler {
	return auth.RequireAuth(testUsers, testSecret)(NewHandler(mock).WithModelValidator(validate))
}

func TestChatModelReachesProvider(t *testing.T) {
	mock := &modelMock{reply: "hi"}
	allow := func(_ context.Context, model string) error {
		if model != "z-ai/glm-5.3:free" {
			return errors.New("unexpected model " + model)
		}

		return nil
	}
	h := newModelChatHandler(mock, allow)

	rec := postChat(t, h, `{"message":"hello","model":"z-ai/glm-5.3:free"}`, true, true)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	if mock.lastModel != "z-ai/glm-5.3:free" || mock.calls != 1 || mock.lastKey != testKey {
		t.Fatalf("model=%q calls=%d key=%q, want the picked free model once with the BYOK key", mock.lastModel, mock.calls, mock.lastKey)
	}
}

func TestChatDefaultModelIsTheFreeRouter(t *testing.T) {
	mock := &modelMock{reply: "hi"}
	allow := func(_ context.Context, model string) error {
		if model != llm.DefaultFreeModel {
			return errors.New("unexpected model " + model)
		}

		return nil
	}
	h := newModelChatHandler(mock, allow)

	rec := postChat(t, h, `{"message":"hello"}`, true, true)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	if mock.lastModel != llm.DefaultFreeModel {
		t.Fatalf("default model = %q, want %q", mock.lastModel, llm.DefaultFreeModel)
	}
}

func TestChatPaidModelRejected(t *testing.T) {
	mock := &modelMock{reply: "hi"}
	reject := func(_ context.Context, _ string) error { return errors.New("not free") }
	h := newModelChatHandler(mock, reject)

	rec := postChat(t, h, `{"message":"hello","model":"vendor/paid-model"}`, true, true)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422; body=%s", rec.Code, rec.Body.String())
	}
	if got := decodeBody(t, rec)["error"]; got != "model_not_allowed" {
		t.Fatalf("error = %v, want model_not_allowed", got)
	}
	if mock.calls != 0 {
		t.Fatalf("provider called %d times, want 0 — the gate must fire first", mock.calls)
	}
}

func TestChatNilValidatorFallsBackToProductionGate(t *testing.T) {
	mock := &modelMock{reply: "hi"}
	h := auth.RequireAuth(testUsers, testSecret)(NewHandler(mock).WithModelValidator(nil))

	// The production gate (llm.ValidateFreeModel) runs with whatever the
	// catalog says right now — openai/gpt-4o is a paid pick both when the
	// live catalog answers and when it is down (the ":free" fallback rule),
	// so the rejection is deterministic without mocking the network.
	rec := postChat(t, h, `{"message":"hello","model":"openai/gpt-4o"}`, true, true)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422; body=%s", rec.Code, rec.Body.String())
	}
	if got := decodeBody(t, rec)["error"]; got != "model_not_allowed" {
		t.Fatalf("error = %v, want model_not_allowed", got)
	}
	if mock.calls != 0 {
		t.Fatalf("provider called %d times, want 0", mock.calls)
	}
}
