package agents

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/webdevshayan/entityflow/apps/api/activities"
	"github.com/webdevshayan/entityflow/apps/api/auth"
	"github.com/webdevshayan/entityflow/apps/api/deals"
	"github.com/webdevshayan/entityflow/apps/api/internal/httputil"
	"github.com/webdevshayan/entityflow/apps/api/leads"
	"github.com/webdevshayan/entityflow/apps/api/tasks"
)

// maxLimit caps run-log page size; body cap mirrors every other handler.
const (
	maxLimit     = 100
	maxBodyBytes = 1 << 20
)

// Deps carries the stores the dispatcher reads from and writes to. Every
// store is already tenant-scoped; the JWT sub is the tenant id.
type Deps struct {
	Leads      leads.Store
	Deals      deals.Store
	Tasks      tasks.Store
	Activities activities.Store
}

type agentsHandler struct {
	deps Deps
	runs RunStore
}

// NewAgentsHandler mounts the agent dispatcher (POST /api/agent/run) and the
// run log (GET /api/agent/runs). Must sit behind auth.RequireAuth.
func NewAgentsHandler(deps Deps, runs RunStore) http.Handler {
	h := &agentsHandler{deps: deps, runs: runs}

	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/agent/run", h.handleRun)
	mux.HandleFunc("GET /api/agent/runs", h.handleRuns)

	return mux
}

type runBody struct {
	Kind     string         `json:"kind"`
	EntityID string         `json:"entity_id"`
	Params   map[string]any `json:"params"`
}

// handleRun dispatches one agent kind over the tenant's current CRM state,
// persists the run in the log, records the feed activity, and returns the
// structured results.
func (h *agentsHandler) handleRun(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)

	var body runBody
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeValidation(w)
		return
	}
	if !ValidKind(body.Kind) {
		writeValidation(w)
		return
	}

	tenant := auth.Subject(r.Context())
	now := time.Now().UTC()

	stallDays := DefaultStallDays
	if raw, ok := body.Params["stall_days"].(float64); ok {
		clamped, valid := ClampStallDays(int(raw))
		if !valid {
			writeValidation(w)
			return
		}
		stallDays = clamped
	}

	// Tenant-filtered inputs straight from the stores.
	dealList := h.deps.Deals.ListAll(tenant)
	leadList, _, leadErr := h.deps.Leads.List(tenant, 1, maxLeadFetch)
	taskList := h.deps.Tasks.ListAll(tenant)
	if leadErr != nil {
		writeStoreError(w)
		return
	}

	var (
		output     any
		confidence float64
	)

	switch body.Kind {
	case KindLeadScoring:
		scores := ScoreLeads(now, leadList)
		output = scores
		if len(scores) > 0 {
			confidence = scores[0].Confidence
		}

	case KindDealRisk:
		risky := AssessDealRisk(now, dealList, stallDays)
		output = risky
		if len(risky) > 0 {
			confidence = risky[0].Confidence
		}

	case KindNextBestAction:
		suggestions := NextBestActions(now, dealList, leadList, taskList, stallDays)
		output = suggestions
		if len(suggestions) > 0 {
			confidence = suggestions[0].Confidence
		}

	case KindAutoTask:
		created := h.runAutomation(now, tenant, stallDays, taskList, dealList, "auto_task")
		output = created
		if len(created) > 0 {
			confidence = 0.8
		}

	case KindAutomationRule:
		created := h.runAutomation(now, tenant, stallDays, taskList, dealList, "automation_rules")
		output = created
		if len(created) > 0 {
			confidence = 0.8
		}
	}

	outBytes, err := json.Marshal(output)
	if err != nil {
		writeStoreError(w)
		return
	}

	inputSummary := fmt.Sprintf("kind=%s deals=%d leads=%d tasks=%d stall_days=%d",
		body.Kind, len(dealList), len(leadList), len(taskList), stallDays)
	run := h.runs.Record(AgentRun{
		TenantID:     tenant,
		Agent:        body.Kind,
		InputSummary: inputSummary,
		Output:       string(outBytes),
		Confidence:   confidence,
	})
	h.deps.Activities.Record(activities.Activity{
		TenantID: tenant,
		Kind:     string(activities.KindAgentRun),
		Message:  fmt.Sprintf("agent %s ran: %s", body.Kind, inputSummary),
	})

	httputil.WriteJSON(w, http.StatusOK, map[string]any{
		"run":     run,
		"results": output,
	})
}

// maxLeadFetch bounds how many leads one agent run pulls — scoring is
// per-tenant and the lead quota already caps tenants at 1000.
const maxLeadFetch = 1000

// runAutomation creates the deduped follow-up tasks for at-risk deals and
// returns what it created. kind distinguishes the manual auto_task run from
// the automation_rules run in the feed/log only — the rule engine is shared.
func (h *agentsHandler) runAutomation(now time.Time, tenant string, stallDays int,
	taskList []tasks.Task, dealList []deals.Deal, kind string) []tasks.Task {

	risky := AssessDealRisk(now, dealList, stallDays)
	drafts := AutoTaskDrafts(now, risky, taskList, stallDays)

	created := []tasks.Task{}
	for _, draft := range drafts {
		task, err := h.deps.Tasks.Create(tenantIDTask(draft.Task, tenant))
		if err != nil {
			continue // quota-full tenant: skip, never wedge the run
		}
		created = append(created, task)
		h.deps.Activities.Record(activities.Activity{
			TenantID:   tenant,
			Kind:       string(activities.KindTaskCreated),
			Message:    fmt.Sprintf("agent %s created follow-up task %q (%s)", kind, task.Title, draft.Reason),
			EntityType: "deal",
			EntityID:   task.EntityID,
		})
	}

	return created
}

// tenantIDTask stamps the tenant id on a draft before persistence (drafts
// are built tenant-agnostic so the pure functions stay testable).
func tenantIDTask(task tasks.Task, tenant string) tasks.Task {
	task.TenantID = tenant

	return task
}

// handleRuns returns one page of the tenant's run log, newest first.
func (h *agentsHandler) handleRuns(w http.ResponseWriter, r *http.Request) {
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if page < 1 {
		page = 1
	}
	if limit < 1 || limit > maxLimit {
		limit = 25
	}

	items, total, err := h.runs.List(auth.Subject(r.Context()), page, limit)
	if err != nil {
		writeStoreError(w)
		return
	}

	httputil.WriteJSON(w, http.StatusOK, map[string]any{
		"data": items,
		"meta": map[string]int{"page": page, "limit": limit, "total": total},
	})
}

func writeValidation(w http.ResponseWriter) {
	httputil.WriteJSON(w, http.StatusUnprocessableEntity,
		map[string]string{"error": "validation_failed"})
}

func writeStoreError(w http.ResponseWriter) {
	httputil.WriteJSON(w, http.StatusInternalServerError,
		map[string]string{"error": "internal_error"})
}

// ErrNoDep is a programming-error guard for a dispatcher built without its
// stores; it should be impossible via NewMux wiring.
var ErrNoDep = errors.New("agents dispatcher missing a dependency")
