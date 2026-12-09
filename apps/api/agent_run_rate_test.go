package main

// Rate-budget contract for POST /api/agent/run (issue #66 follow-up of the
// #64 remainder): every run mutates stores and appends ledger rows, so the
// endpoint spends server resources per call and gets a per-tenant fixed
// window like the other expensive routes. The budget is env-tunable and the
// reads (GET /api/agent/runs, GET /api/agent/runs/{id}) stay outside it.

import (
	"net/http"
	"testing"
)

// TestAgentRunRateBudgetPerTenant: two runs are within a budget of two, the
// third is a 429 with Retry-After, a different tenant still gets 200, and
// the run-log reads stay unbudgeted.
func TestAgentRunRateBudgetPerTenant(t *testing.T) {
	t.Setenv("AGENT_RUN_RATE_LIMIT", "2")
	t.Setenv("AGENT_RUN_RATE_LIMIT_WINDOW", "1m")

	h := newRBACHarness(t)
	ada, adaToken := h.signup("ada@example.com")
	grace, graceToken := h.signup("grace@example.com")

	run := func(token string) *int {
		rec := h.do(http.MethodPost, "/api/agent/run", `{"agent":"deal-risk"}`, token)
		return &rec.Code
	}

	if got := *run(adaToken); got != http.StatusOK {
		t.Fatalf("first run status = %d, want 200", got)
	}
	if got := *run(adaToken); got != http.StatusOK {
		t.Fatalf("second run status = %d, want 200", got)
	}

	rec := h.do(http.MethodPost, "/api/agent/run", `{"agent":"deal-risk"}`, adaToken)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("third run status = %d, want 429 (body: %s)", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Retry-After") == "" {
		t.Fatal("the 429 response must carry a Retry-After hint")
	}

	if got := *run(graceToken); got != http.StatusOK {
		t.Fatalf("other tenant's first run status = %d, want 200 (budgets are per tenant)", got)
	}
	if grace.ID == ada.ID {
		t.Fatal("harness produced identical user ids; the per-tenant assertion is vacuous")
	}

	listRec := h.do(http.MethodGet, "/api/agent/runs", "", adaToken)
	if listRec.Code != http.StatusOK {
		t.Errorf("run-log read status = %d, want 200 (reads stay outside the run budget)", listRec.Code)
	}
}
