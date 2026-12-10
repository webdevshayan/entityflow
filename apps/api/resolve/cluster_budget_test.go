package resolve_test

// cluster_budget_test.go — issue #39 fold-in: cluster() unbounded cost.
// Contract pinned here:
//   - per-block top-K: only the MaxPairsPerBlock highest-similarity pairs
//     of a block reach the provider (stable tie-break on lead order, so
//     equal scores keep the lowest index pairs first).
//   - per-request budget: a candidate pool over MaxAdjudicationsPerRequest
//     fails closed with 429 {"error":"resolve_budget_exceeded"} BEFORE the
//     first paid provider call.
//   - bounded concurrency: no more than MaxConcurrentAdjudications
//     Adjudicate calls run at once.
// The knobs are package vars so tests can shrink them; defaults keep every
// small request below the caps (the existing small-payload tests in this
// package are unaffected).

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/webdevshayan/entityflow/apps/api/resolve"
)

// countingProvider implements resolve.Provider: every pair gets a duplicate
// verdict, every call is counted with its pair, and peak in-flight
// parallelism is measured for the concurrency bound.
type countingProvider struct {
	mu        sync.Mutex
	calls     []pairRef
	inFlight  atomic.Int64
	maxFlight atomic.Int64
	delayMs   int
}

type pairRef struct{ left, right string }

func (p *countingProvider) Adjudicate(_ context.Context, _ string, left, right resolve.LeadRef) (resolve.Verdict, error) {
	cur := p.inFlight.Add(1)
	for {
		seen := p.maxFlight.Load()
		if cur <= seen || p.maxFlight.CompareAndSwap(seen, cur) {
			break
		}
	}
	if p.delayMs > 0 {
		time.Sleep(time.Duration(p.delayMs) * time.Millisecond)
	}
	p.mu.Lock()
	p.calls = append(p.calls, pairRef{left: left.Name, right: right.Name})
	p.mu.Unlock()
	p.inFlight.Add(-1)

	return resolve.Verdict{Duplicate: true, Confidence: 0.9}, nil
}

func (p *countingProvider) callCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()

	return len(p.calls)
}

// setBudgetKnobs shrinks the cost knobs for one test and restores the
// previous values on cleanup.
func setBudgetKnobs(t *testing.T, perBlock, perRequest, concurrency int) {
	t.Helper()

	oldBlock, oldRequest, oldConc := resolve.MaxPairsPerBlock, resolve.MaxAdjudicationsPerRequest, resolve.MaxConcurrentAdjudications
	resolve.MaxPairsPerBlock, resolve.MaxAdjudicationsPerRequest, resolve.MaxConcurrentAdjudications = perBlock, perRequest, concurrency
	t.Cleanup(func() {
		resolve.MaxPairsPerBlock, resolve.MaxAdjudicationsPerRequest, resolve.MaxConcurrentAdjudications = oldBlock, oldRequest, oldConc
	})
}

// leadIDsFromBody extracts the merged entity (the only one with more than
// one lead) plus the total entity count from a 200 response.
func mergedEntity(t *testing.T, body []byte) (leadIDs []string, total int) {
	t.Helper()

	var out struct {
		Entities []struct {
			ID         string   `json:"id"`
			Name       string   `json:"name"`
			LeadIDs    []string `json:"lead_ids"`
			Confidence float64  `json:"confidence"`
		} `json:"entities"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("decode entities: %v", err)
	}

	for _, e := range out.Entities {
		if len(e.LeadIDs) > 1 {
			leadIDs = e.LeadIDs
		}
	}

	return leadIDs, len(out.Entities)
}

func TestResolveCapsPairsPerBlock(t *testing.T) {
	setBudgetKnobs(t, 3, 100, 4)
	provider := &countingProvider{}
	handler, store, _ := mounted(t, provider)
	token := signToken(t, "tenant-cap")

	// 12 identical names land in one block: 66 candidate pairs, only the
	// top 3 may be adjudicated.
	ids := make([]string, 0, 12)
	for i := 0; i < 12; i++ {
		lead := seedLead(t, store, "tenant-cap", "Acme Corp")
		ids = append(ids, lead.ID)
	}

	quoted := make([]string, 0, len(ids))
	for _, id := range ids {
		quoted = append(quoted, fmt.Sprintf("%q", id))
	}
	rec := doResolve(handler, token, userKey, `{"lead_ids":[`+strings.Join(quoted, ",")+`]}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	if got := provider.callCount(); got != 3 {
		t.Errorf("adjudications = %d, want 3 (per-block top-K)", got)
	}

	// Stable tie-break on equal scores keeps the lowest-index pairs first:
	// (0,1), (0,2), (0,3) all duplicate -> exactly those four leads merge,
	// the other eight stay singletons.
	merged, total := mergedEntity(t, rec.Body.Bytes())
	if total != 9 {
		t.Errorf("entities = %d, want 9 (one merged + eight singletons)", total)
	}
	want := map[string]bool{ids[0]: true, ids[1]: true, ids[2]: true, ids[3]: true}
	if len(merged) != 4 {
		t.Fatalf("merged entity leads = %v, want exactly the first four", merged)
	}
	for _, id := range merged {
		if !want[id] {
			t.Errorf("merged entity holds %q outside the expected top-K component", id)
		}
	}
}

func TestResolveOverBudgetFailsClosed(t *testing.T) {
	setBudgetKnobs(t, 100, 5, 4)
	provider := &countingProvider{}
	handler, store, _ := mounted(t, provider)
	token := signToken(t, "tenant-budget")

	// 6 identical names: 15 candidate pairs, budget 5 -> typed over-budget
	// error and ZERO provider calls (fail closed, no spend).
	ids := make([]string, 0, 6)
	for i := 0; i < 6; i++ {
		lead := seedLead(t, store, "tenant-budget", "Acme Corp")
		ids = append(ids, lead.ID)
	}

	quoted := make([]string, 0, len(ids))
	for _, id := range ids {
		quoted = append(quoted, fmt.Sprintf("%q", id))
	}
	rec := doResolve(handler, token, userKey, `{"lead_ids":[`+strings.Join(quoted, ",")+`]}`)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("status = %d, want 429: %s", rec.Code, rec.Body.String())
	}
	if got := provider.callCount(); got != 0 {
		t.Errorf("provider calls = %d, want 0 (budget enforced before spend)", got)
	}

	var out struct {
		Error      string `json:"error"`
		Limit      int    `json:"limit"`
		Candidates int    `json:"candidates"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode error body: %v", err)
	}
	if out.Error != "resolve_budget_exceeded" {
		t.Errorf("error = %q, want resolve_budget_exceeded", out.Error)
	}
	if out.Limit != 5 || out.Candidates != 15 {
		t.Errorf("limit/candidates = %d/%d, want 5/15", out.Limit, out.Candidates)
	}
}

func TestResolveBoundedAdjudicationConcurrency(t *testing.T) {
	setBudgetKnobs(t, 100, 100, 2)
	provider := &countingProvider{delayMs: 20}
	handler, store, _ := mounted(t, provider)
	token := signToken(t, "tenant-conc")

	// 8 identical names: 28 pairs, all inside the caps, all adjudicated
	// with at most 2 calls in flight.
	ids := make([]string, 0, 8)
	for i := 0; i < 8; i++ {
		lead := seedLead(t, store, "tenant-conc", "Acme Corp")
		ids = append(ids, lead.ID)
	}

	quoted := make([]string, 0, len(ids))
	for _, id := range ids {
		quoted = append(quoted, fmt.Sprintf("%q", id))
	}
	rec := doResolve(handler, token, userKey, `{"lead_ids":[`+strings.Join(quoted, ",")+`]}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	if got := provider.callCount(); got != 28 {
		t.Errorf("adjudications = %d, want 28 (every pair inside the caps)", got)
	}
	if peak := provider.maxFlight.Load(); peak > 2 {
		t.Errorf("peak in-flight adjudications = %d, want <= 2", peak)
	}
}
