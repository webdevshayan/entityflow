package llm

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// catalogPayload mixes a free text model, a paid model and a free audio-only
// model — the filter must keep exactly the first one.
const catalogPayload = `{"data":[
  {"id":"z-ai/glm-5.3:free","name":"GLM 5.3 (free)","context_length":1048576,
   "architecture":{"input_modalities":["text"],"output_modalities":["text"]},
   "pricing":{"prompt":"0","completion":"0"}},
  {"id":"vendor/paid-model","name":"Paid","context_length":128000,
   "architecture":{"input_modalities":["text"],"output_modalities":["text"]},
   "pricing":{"prompt":"0.0000015","completion":"0.000002"}},
  {"id":"vendor/music-maker","name":"Music (free)","context_length":8192,
   "architecture":{"input_modalities":["text"],"output_modalities":["audio"]},
   "pricing":{"prompt":"0","completion":"0"}},
  {"id":"vendor/multimodal-maker","name":"Music+Text (free)","context_length":8192,
   "architecture":{"input_modalities":["text","image"],"output_modalities":["text","audio"]},
   "pricing":{"prompt":"0","completion":"0"}},
  {"id":"openrouter/free","name":"OpenRouter Auto (free)","context_length":200000,
   "architecture":{"input_modalities":["text"],"output_modalities":["text"]},
   "pricing":{"prompt":"0","completion":"0"}}
]}`

// withStubCatalog points ModelsURL at srv and isolates the package cache, so
// tests never touch the network and never leak cache state between cases.
func withStubCatalog(t *testing.T, body string, status int) *httptest.Server {
	t.Helper()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))

	oldURL, oldModels, oldFetched := ModelsURL, catalogModels, catalogFetched
	ModelsURL, catalogModels, catalogFetched = srv.URL, nil, time.Time{}
	t.Cleanup(func() {
		srv.Close()
		ModelsURL, catalogModels, catalogFetched = oldURL, oldModels, oldFetched
	})

	return srv
}

func TestFetchFreeModelsKeepsOnlyFreeChatModels(t *testing.T) {
	withStubCatalog(t, catalogPayload, http.StatusOK)

	models, err := FetchFreeModels(context.Background(), nil)
	if err != nil {
		t.Fatalf("FetchFreeModels: %v", err)
	}

	ids := make([]string, 0, len(models))
	for _, m := range models {
		ids = append(ids, m.ID)
	}
	if len(models) != 2 || ids[0] != "z-ai/glm-5.3:free" || ids[1] != "openrouter/free" {
		t.Fatalf("models = %v, want exactly the two free text models", ids)
	}
	if models[0].ContextLength != 1048576 {
		t.Fatalf("context_length = %d, want 1048576", models[0].ContextLength)
	}
}

func TestFetchFreeModelsMapsUpstreamFailure(t *testing.T) {
	withStubCatalog(t, `{"error":"down"}`, http.StatusInternalServerError)

	if _, err := FetchFreeModels(context.Background(), nil); err != errCatalogUnavailable {
		t.Fatalf("err = %v, want errCatalogUnavailable", err)
	}
}

func TestValidateFreeModelAcceptsCatalogMember(t *testing.T) {
	withStubCatalog(t, catalogPayload, http.StatusOK)

	if err := ValidateFreeModel(context.Background(), "openrouter/free"); err != nil {
		t.Fatalf("ValidateFreeModel(openrouter/free): %v", err)
	}
	if err := ValidateFreeModel(context.Background(), "vendor/paid-model"); err == nil {
		t.Fatal("paid model accepted by catalog validation")
	}
}

func TestValidateFreeModelFallsBackToNamingWhenCatalogDown(t *testing.T) {
	// The stub answers 500, so the catalog is unreachable: the ":free"
	// naming convention is the fallback gate.
	withStubCatalog(t, `{}`, http.StatusInternalServerError)

	if err := ValidateFreeModel(context.Background(), "z-ai/glm-5.3:free"); err != nil {
		t.Fatalf(":free fallback rejected: %v", err)
	}
	if err := ValidateFreeModel(context.Background(), "vendor/paid-model"); err == nil {
		t.Fatal("paid model accepted while catalog unreachable")
	}
	if err := ValidateFreeModel(context.Background(), DefaultFreeModel); err != nil {
		t.Fatalf("default free router rejected: %v", err)
	}
}

func TestCachedFreeModelsSurvivesFailedRefresh(t *testing.T) {
	srv := withStubCatalog(t, catalogPayload, http.StatusOK)

	if _, err := CachedFreeModels(context.Background()); err != nil {
		t.Fatalf("initial refresh: %v", err)
	}

	// Flip the stub to a failure: the stale listing must survive.
	ModelsURL = srv.URL + "/down"
	models, err := CachedFreeModels(context.Background())
	if err != nil {
		t.Fatalf("stale catalog lost on failed refresh: %v", err)
	}
	if len(models) != 2 {
		t.Fatalf("models = %d, want the stale 2", len(models))
	}
}
