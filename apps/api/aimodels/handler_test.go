package aimodels_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/webdevshayan/entityflow/apps/api/aimodels"
	"github.com/webdevshayan/entityflow/apps/api/internal/llm"
)

func TestModelsRouteReturnsSortedCatalog(t *testing.T) {
	stub := func(context.Context) ([]llm.FreeModel, error) {
		return []llm.FreeModel{
			{ID: "openrouter/free", Name: "OpenRouter Auto (free)", ContextLength: 200000},
			{ID: "z-ai/glm-5.3:free", Name: "GLM 5.3 (free)", ContextLength: 1048576},
		}, nil
	}
	h := aimodels.NewHandlerWithFetcher(stub)

	req := httptest.NewRequest(http.MethodGet, "/api/ai/models", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}

	var body struct {
		Models  []llm.FreeModel `json:"models"`
		Default string          `json:"default"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(body.Models) != 2 || body.Models[0].ID != "z-ai/glm-5.3:free" {
		t.Fatalf("models = %+v, want widest-context model first", body.Models)
	}
	if body.Default != llm.DefaultFreeModel {
		t.Fatalf("default = %q, want %q", body.Default, llm.DefaultFreeModel)
	}
}

func TestModelsRouteMapsCatalogFailure(t *testing.T) {
	h := aimodels.NewHandlerWithFetcher(func(context.Context) ([]llm.FreeModel, error) {
		return nil, errors.New("gateway down")
	})

	req := httptest.NewRequest(http.MethodGet, "/api/ai/models", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502; body=%s", rec.Code, rec.Body.String())
	}
}
