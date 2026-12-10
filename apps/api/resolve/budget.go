package resolve

// budget.go holds the cost-control knobs and the typed over-budget error
// for the resolve pipeline (issue #39 fold-in: cluster() unbounded cost).
// The per-tenant route limiter in main.go bounds requests per tenant; these
// knobs bound the paid work a single request can fan out to: a top-K pair
// selection per block, a per-request adjudication budget enforced before
// the first provider call, and a concurrency ceiling on the calls that do
// run. Env overrides are wired in main.go (resolveBudgetsFromEnv).

import "fmt"

// MaxPairsPerBlock caps how many candidate pairs per block go to the LLM:
// the top-K pairs by similarity score with a stable tie-break on lead
// order. Default 20.
var MaxPairsPerBlock = 20

// MaxAdjudicationsPerRequest caps the total Adjudicate calls one
// POST /api/resolve may spend. A request whose candidate pool exceeds the
// budget fails closed with OverBudgetError before the first paid call.
// Default 60.
var MaxAdjudicationsPerRequest = 60

// MaxConcurrentAdjudications bounds how many Adjudicate calls run at once
// per request. Default 4.
var MaxConcurrentAdjudications = 4

// OverBudgetError marks a resolve request whose candidate pool exceeds the
// per-request adjudication budget. It maps to 429 with the
// resolve_budget_exceeded envelope; nothing was sent to the provider.
type OverBudgetError struct {
	Limit      int
	Candidates int
}

func (e *OverBudgetError) Error() string {
	return fmt.Sprintf("resolve budget exceeded: %d candidate pairs over the %d adjudication limit", e.Candidates, e.Limit)
}
