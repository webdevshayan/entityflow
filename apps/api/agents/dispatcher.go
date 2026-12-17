// Package agents implements the deterministic CRM agents — auto-task,
// deal-risk, lead-score and next-best-action — plus the dispatcher that
// routes /api/agent/run payloads to the registered agents and the run-log
// store behind the /agents panel. All agents are server-side rule engines
// over the stored CRM data: no external AI API calls, no keys (BYOK chat
// stays a separate surface).
package agents

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/webdevshayan/entityflow/apps/api/audit"
	"github.com/webdevshayan/entityflow/apps/api/companies"
	"github.com/webdevshayan/entityflow/apps/api/contacts"
	"github.com/webdevshayan/entityflow/apps/api/deals"
	"github.com/webdevshayan/entityflow/apps/api/leads"
	"github.com/webdevshayan/entityflow/apps/api/tasks"
)

// Registered agent names.
const (
	AgentLeadScore      = "lead-score"
	AgentNextBestAction = "next-best-action"
	AgentDealRisk       = "deal-risk"
	AgentAutoTask       = "auto-task"
)

// Agents is the registry the /agents panel renders; order is the display
// order.
var Agents = []string{AgentLeadScore, AgentNextBestAction, AgentDealRisk, AgentAutoTask}

// Errors the dispatcher and agents return, mapped to statuses by the handler.
var (
	ErrUnknownAgent   = fmt.Errorf("%w: unknown agent", ErrInvalidRequest)
	ErrInvalidRequest = fmt.Errorf("invalid agent request")
	ErrEntityRequired = fmt.Errorf("%w: entity_type and entity_id are required", ErrInvalidRequest)
	ErrEntityNotFound = fmt.Errorf("entity not found")
)

// agentFunc is one agent's run body: it reads the tenant's stored data and
// returns the input summary, the JSON-shaped output, and a confidence in
// [0,1] computed from how much data it had to work with.
type agentFunc func(d *Dispatcher, tenant, entityType, entityID string) (summary string, output any, confidence float64, err error)

// Dispatcher owns the agent registry, the shared stores, and the run log.
// The per-entity CRM stores are the interfaces the former shared crm Store
// interface exposed, split per entity family (issue #71). runs and ledger
// may be nil-safe interfaces: WithAudit wires the mutation ledger
// (issue #64) — every completed run and every task an agent creates lands
// in it.
type Dispatcher struct {
	companiesStore companies.Store
	contactsStore  contacts.Store
	dealsStore     deals.Store
	tasksStore     tasks.Store
	leadStore      leads.Store
	runs           RunStore
	ledger         audit.Store
	now            func() time.Time
}

// NewDispatcher builds a dispatcher over the shared stores with its own
// run log.
func NewDispatcher(companiesStore companies.Store, contactsStore contacts.Store, dealsStore deals.Store, tasksStore tasks.Store, leadStore leads.Store) *Dispatcher {
	return &Dispatcher{
		companiesStore: companiesStore,
		contactsStore:  contactsStore,
		dealsStore:     dealsStore,
		tasksStore:     tasksStore,
		leadStore:      leadStore,
		runs:           NewInMemoryRunStore(),
		now:            time.Now,
	}
}

// WithAudit wires the mutation ledger; nil (the default) simply skips
// recording, so token-less local runs keep working unchanged.
func (d *Dispatcher) WithAudit(store audit.Store) *Dispatcher {
	d.ledger = store

	return d
}

// WithClock pins the clock — the deterministic seam the tests drive to age
// deals and leads without sleeping.
func (d *Dispatcher) WithClock(now func() time.Time) *Dispatcher {
	d.now = now

	return d
}

// RunStore exposes the run log for the GET endpoints.
func (d *Dispatcher) RunStore() RunStore {
	return d.runs
}

// registry maps each agent name to its run body.
func (d *Dispatcher) registry() map[string]agentFunc {
	return map[string]agentFunc{
		AgentLeadScore:      runLeadScore,
		AgentNextBestAction: runNextBestAction,
		AgentDealRisk:       runDealRisk,
		AgentAutoTask:       runAutoTask,
	}
}

// KnownAgent reports whether name is a registered agent.
func (d *Dispatcher) KnownAgent(name string) bool {
	_, ok := d.registry()[name]

	return ok
}

// Run executes one agent for a tenant and appends the run to the log.
func (d *Dispatcher) Run(tenant, agent, entityType, entityID string) (AgentRun, error) {
	fn, ok := d.registry()[agent]
	if !ok {
		return AgentRun{}, ErrUnknownAgent
	}

	summary, output, confidence, err := fn(d, tenant, entityType, entityID)
	if err != nil {
		return AgentRun{}, err
	}

	encoded, err := json.Marshal(output)
	if err != nil {
		return AgentRun{}, err
	}

	run, err := d.runs.Append(AgentRun{
		TenantID:     tenant,
		Agent:        agent,
		InputSummary: summary,
		Output:       encoded,
		Confidence:   confidence,
	})
	if err != nil {
		return AgentRun{}, err
	}

	d.record(tenant, agent, run, output)

	return run, nil
}

// record writes the run's audit rows (issue #64: audit rows for every
// agents mutation): one row for the run itself, plus one row per task the
// auto-task agent created. Actor is the agent identity; before stays empty
// (runs and task creations are pure inserts).
func (d *Dispatcher) record(tenant, agent string, run AgentRun, output any) {
	if d.ledger == nil {
		return
	}

	after, err := json.Marshal(map[string]any{
		"agent": agent, "input_summary": run.InputSummary, "confidence": run.Confidence,
	})
	if err == nil {
		_, _ = d.ledger.Append(audit.Entry{
			TenantID: tenant, ActorID: "agent:" + agent, Action: "agents.run.completed",
			EntityType: "agent_run", EntityID: run.ID, After: after,
		})
	}

	if created, ok := output.(autoTaskOutput); ok {
		for _, task := range created.Created {
			taskJSON, err := json.Marshal(task)
			if err != nil {
				continue
			}
			_, _ = d.ledger.Append(audit.Entry{
				TenantID: tenant, ActorID: "agent:" + agent, Action: "agents.task.created",
				EntityType: "task", EntityID: task.ID, After: taskJSON,
			})
		}
	}
}

// daysSince truncates the elapsed wall time to whole days.
func (d *Dispatcher) daysSince(t time.Time) int {
	elapsed := d.now().Sub(t)
	if elapsed < 0 {
		return 0
	}

	return int(elapsed.Hours() / 24)
}

// date lays out a calendar date N days from the dispatcher clock — the due
// dates the automation rules stamp onto generated tasks.
func (d *Dispatcher) date(inDays int) string {
	return d.now().AddDate(0, 0, inDays).Format("2006-01-02")
}

// hasOpenTask reports whether the tenant already has an open task filed
// against the given entity; a non-empty subject narrows the check to that
// exact subject — the idempotence guard that keeps the automation rules
// from double-firing on every run.
func (d *Dispatcher) hasOpenTask(tenant, subject, entityType, entityID string) bool {
	open, _, err := d.tasksStore.ListTasks(tenant, tasks.TaskFilter{
		Status:     tasks.TaskOpen,
		EntityType: entityType,
		EntityID:   entityID,
	})
	if err != nil {
		return false
	}
	for _, task := range open {
		if subject == "" || task.Subject == subject {
			return true
		}
	}

	return false
}

// listAllLeads pulls the tenant's whole lead collection (bounded by the
// leads store's per-tenant quota) for the agents that scan it.
func (d *Dispatcher) listAllLeads(tenant string) ([]leads.Lead, error) {
	items, total, err := d.leadStore.List(tenant, 1, 1000)
	if err != nil {
		return nil, err
	}
	for page := 2; len(items) < total; page++ {
		more, moreTotal, err := d.leadStore.List(tenant, page, 1000)
		if err != nil {
			return nil, err
		}
		if len(more) == 0 {
			break
		}
		items = append(items, more...)
		if page*1000 >= moreTotal {
			break
		}
	}

	return items, nil
}
