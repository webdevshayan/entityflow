package resolve

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/webdevshayan/entityflow/apps/api/leads"
)

// providerState records across WithModel copies — the real provider shares
// its client the same way a shallow copy does, so the stub must count calls
// on shared state, not on the discarded copy.
type providerState struct {
	calls     int
	lastModel string
}

// recordingProvider is the Provider double for the model-override tests: it
// records the model the pipeline adjudicated with (via the WithModel copy)
// and answers "duplicate" so the cluster completes.
type recordingProvider struct {
	state *providerState
	model string
}

func newRecordingProvider() *recordingProvider {
	return &recordingProvider{state: &providerState{}}
}

func (p *recordingProvider) Adjudicate(_ context.Context, _ string, _, _ LeadRef) (Verdict, error) {
	p.state.calls++
	p.state.lastModel = p.model

	return Verdict{Duplicate: true, Confidence: 0.9}, nil
}

// WithModel is the optional override the handler type-asserts on; it returns
// a copy pinned to the model over the same shared recording state.
func (p *recordingProvider) WithModel(model string) Provider {
	return &recordingProvider{state: p.state, model: model}
}

// paidModelValidator is the hermetic stand-in for the free gate.
func paidModelValidator(_ context.Context, model string) error {
	if model == "vendor/paid-model" {
		return errors.New("not free")
	}

	return nil
}

func TestResolvePaidModelRejectedBeforeProvider(t *testing.T) {
	prov := newRecordingProvider()
	h := &resolveHandler{
		store:         leads.NewInMemoryStore(),
		provider:      prov,
		validateModel: paidModelValidator,
	}

	body := `{"lead_ids":["a","b"],"model":"vendor/paid-model"}`
	req := httptest.NewRequest(http.MethodPost, "/api/resolve", strings.NewReader(body))
	req.Header.Set("X-LLM-API-Key", "sk-test-byok")
	rec := httptest.NewRecorder()
	h.handleResolve(rec, req)

	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422; body=%s", rec.Code, rec.Body.String())
	}

	var got map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if got["error"] != "model_not_allowed" {
		t.Fatalf("error = %v, want model_not_allowed", got["error"])
	}
	if prov.state.calls != 0 {
		t.Fatalf("provider calls = %d, want 0 — the gate must fire first", prov.state.calls)
	}
}

func TestResolveModelOverrideReachesProvider(t *testing.T) {
	store := leads.NewInMemoryStore()
	seed := func(email string) string {
		lead, err := store.Create(leads.Lead{
			TenantID: "", Name: "Acme Corp", Company: "Acme Corp", Email: email,
		})
		if err != nil {
			t.Fatalf("seed lead %s: %v", email, err)
		}

		return lead.ID // Create mints the id — the request must cite the real ones
	}
	idA := seed("acme@corp.test")
	idB := seed("acme2@corp.test")

	prov := newRecordingProvider()
	h := &resolveHandler{
		store:         store,
		provider:      prov,
		suggestions:   NewInMemorySuggestionsStore(),
		validateModel: paidModelValidator,
	}

	body := `{"lead_ids":["` + idA + `","` + idB + `"],"model":"z-ai/glm-5.3:free"}`
	req := httptest.NewRequest(http.MethodPost, "/api/resolve", strings.NewReader(body))
	req.Header.Set("X-LLM-API-Key", "sk-test-byok")
	rec := httptest.NewRecorder()
	h.handleResolve(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	if prov.state.calls == 0 {
		t.Fatal("provider never called — pipeline did not reach adjudication")
	}
	if prov.state.lastModel != "z-ai/glm-5.3:free" {
		t.Fatalf("adjudication model = %q, want the caller's free pick", prov.state.lastModel)
	}
}

func TestHTTPProviderWithModelDoesNotMutateReceiver(t *testing.T) {
	var gotModels []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload struct {
			Model string `json:"model"`
		}
		_ = json.NewDecoder(r.Body).Decode(&payload)
		gotModels = append(gotModels, payload.Model)
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"duplicate\":true,\"confidence\":0.9}"}}]}`))
	}))
	defer srv.Close()

	base := NewHTTPProvider(srv.URL, "openrouter/free", 5*time.Second)
	overridden, ok := base.WithModel("z-ai/glm-5.3:free").(*HTTPProvider)
	if !ok {
		t.Fatal("WithModel did not return an *HTTPProvider")
	}

	_, err := overridden.Adjudicate(context.Background(), "key", LeadRef{Name: "Acme"}, LeadRef{Name: "Acme"})
	if err != nil {
		t.Fatalf("Adjudicate: %v", err)
	}
	if len(gotModels) != 1 || gotModels[0] != "z-ai/glm-5.3:free" {
		t.Fatalf("models = %v, want the override", gotModels)
	}

	// The receiver stays on its configured model.
	if baseModel := *base; baseModel.model != "openrouter/free" {
		t.Fatalf("base model = %q, want the receiver untouched", baseModel.model)
	}
}
