// Package llm holds the free-model catalog for the OpenRouter gateway
// (issue #70). The product's stance is free-only: every AI route accepts a
// model the caller picked from this catalog and rejects anything that would
// spend money. The catalog is the gateway's public /models listing filtered
// to zero-cost text-in/text-out chat models, cached in-process for ten
// minutes so the routes stay cheap and a flaky upstream degrades to the
// ":free" naming convention instead of hard-failing.
package llm

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"
)

// ModelsURL is the gateway's public model listing. It carries no secret —
// BYOK keys never appear here — so it is a plain variable, not env config;
// it is a var only so the hermetic suite can point it at a local stub.
var ModelsURL = "https://openrouter.ai/api/v1/models"

// catalogTTL bounds how long one upstream listing is trusted.
const catalogTTL = 10 * time.Minute

// FreeModel is one zero-cost chat model the UI may offer in its selector.
type FreeModel struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	ContextLength int    `json:"context_length"`
}

// errCatalogUnavailable marks a failed or unparsable gateway listing.
var errCatalogUnavailable = errors.New("free-model catalog unavailable")

// gatewayModels is the slice of the OpenRouter /models payload the catalog
// needs. Pricing values are strings of the per-token cost ("0" for free).
type gatewayModel struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	ContextLength int    `json:"context_length"`
	Architecture  struct {
		InputModalities  []string `json:"input_modalities"`
		OutputModalities []string `json:"output_modalities"`
	} `json:"architecture"`
	Pricing struct {
		Prompt     string `json:"prompt"`
		Completion string `json:"completion"`
	} `json:"pricing"`
}

// maxModelsResponseBytes caps the listing read so a hostile upstream cannot
// balloon memory — same posture as the chat-completions reader.
const maxModelsResponseBytes = 4 << 20

// FetchFreeModels pulls the gateway listing through client and filters it to
// free chat models: zero prompt/completion pricing and text output (audio and
// image generators like music models are excluded — they are not chat).
// Result order follows the gateway; the UI sorts for display.
func FetchFreeModels(ctx context.Context, client *http.Client) ([]FreeModel, error) {
	if client == nil {
		client = &http.Client{Timeout: DefaultTimeout}
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, ModelsURL, nil)
	if err != nil {
		return nil, errCatalogUnavailable
	}

	resp, err := client.Do(req)
	if err != nil {
		return nil, errCatalogUnavailable
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return nil, errCatalogUnavailable
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxModelsResponseBytes))
	if err != nil {
		return nil, errCatalogUnavailable
	}

	var parsed struct {
		Data []gatewayModel `json:"data"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, errCatalogUnavailable
	}

	models := make([]FreeModel, 0, len(parsed.Data))
	for _, m := range parsed.Data {
		if m.Pricing.Prompt != "0" || m.Pricing.Completion != "0" {
			continue
		}
		// Chat-capable text models only. Text output must be present, and a
		// model that also emits audio or video is a generator (music/video
		// models advertise text alongside their real modality) — the AI
		// routes are chat completions, so those would 4xx at the gateway
		// and look like a provider outage in the UI.
		out := m.Architecture.OutputModalities
		if len(out) > 0 {
			if !slices.Contains(out, "text") || slices.Contains(out, "audio") || slices.Contains(out, "video") {
				continue
			}
		}

		models = append(models, FreeModel{ID: m.ID, Name: m.Name, ContextLength: m.ContextLength})
	}
	if len(models) == 0 {
		return nil, errCatalogUnavailable
	}

	return models, nil
}

// catalog is the process-wide cache: one listing shared by the models route
// and the per-request validators, refreshed at most once per TTL.
var (
	catalogMu      sync.Mutex
	catalogModels  []FreeModel
	catalogFetched time.Time
)

// CachedFreeModels returns the cached listing, refreshing it when older than
// catalogTTL. On a failed refresh the previous listing survives (a stale
// catalog beats no catalog); with no listing ever fetched it errors.
func CachedFreeModels(ctx context.Context) ([]FreeModel, error) {
	catalogMu.Lock()
	defer catalogMu.Unlock()

	if catalogModels != nil && time.Since(catalogFetched) < catalogTTL {
		return catalogModels, nil
	}

	models, err := FetchFreeModels(ctx, nil)
	if err != nil && catalogModels != nil {
		return catalogModels, nil
	}
	if err != nil {
		return nil, err
	}

	catalogModels = models
	catalogFetched = time.Now()

	return catalogModels, nil
}

// ValidateFreeModel reports whether model may run on an AI route. The strict
// rule is membership in the free catalog; when the catalog itself cannot be
// fetched the "…:free" naming convention is the fallback, so an upstream
// listing outage degrades the gate instead of taking chat down with it.
func ValidateFreeModel(ctx context.Context, model string) error {
	if model == "" {
		return errors.New("empty model")
	}

	if models, err := CachedFreeModels(ctx); err == nil {
		for _, m := range models {
			if m.ID == model {
				return nil
			}
		}

		return errors.New("model is not a free chat model")
	}

	if strings.HasSuffix(model, ":free") || model == DefaultFreeModel {
		return nil
	}

	return errors.New("model is not a free chat model and the catalog is unreachable")
}
