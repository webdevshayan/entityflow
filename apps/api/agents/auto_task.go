// auto_task.go implements the auto-task agent and the automation rules it
// evaluates. Every run walks three deterministic triggers over the stored
// data and creates follow-up tasks, idempotently: a trigger whose task
// already exists (same subject on the same entity) is counted as skipped,
// never duplicated.
//
// Triggers:
//  1. dealIdle — the documented automation rule: a deal idle in its stage
//     beyond the per-stage threshold (automation.go) gets a follow-up
//     email task due in followUpDueInDays.
//  2. leadWithoutFollowup — a lead with no open task gets an intro-call
//     task due in introCallDueInDays.
//  3. overdueFollowup — an open task past its due date gets a chase task
//     on the same entity due in chaseDueInDays (matched by the Chase:
//     subject prefix, so each overdue task is chased at most once).

package agents

import (
	"fmt"

	"github.com/webdevshayan/entityflow/apps/api/deals"
	"github.com/webdevshayan/entityflow/apps/api/tasks"
)

type autoTaskOutput struct {
	Created   []tasks.Task   `json:"created"`
	Triggers  map[string]int `json:"triggers"`
	Skipped   int            `json:"skipped_existing"`
	Evaluated map[string]int `json:"evaluated"`
}

func runAutoTask(d *Dispatcher, tenant, _, _ string) (string, any, float64, error) {
	out := autoTaskOutput{
		Created:   []tasks.Task{},
		Triggers:  map[string]int{"deal_idle": 0, "lead_without_followup": 0, "overdue_followup": 0},
		Evaluated: map[string]int{"deals": 0, "leads": 0, "tasks": 0},
	}
	completeChecks, totalChecks := 0, 0

	// Trigger 1 — the automation rule: idle deals get follow-up tasks.
	dealsList, total, err := d.dealsStore.List(tenant, 1, 1000, "")
	if err != nil {
		return "", nil, 0, err
	}
	for page := 2; len(dealsList) < total; page++ {
		more, moreTotal, err := d.dealsStore.List(tenant, page, 1000, "")
		if err != nil {
			return "", nil, 0, err
		}
		if len(more) == 0 {
			break
		}
		dealsList = append(dealsList, more...)
		if page*1000 >= moreTotal {
			break
		}
	}

	for _, deal := range dealsList {
		if deal.Stage == deals.StageWon || deal.Stage == deals.StageLost {
			continue
		}
		out.Evaluated["deals"]++
		totalChecks++
		if deal.StageEnteredAt.IsZero() {
			continue
		}
		completeChecks++

		threshold := IdleThresholdDays(deal.Stage)
		idleDays := d.daysSince(deal.StageEnteredAt)
		if threshold == 0 || idleDays < threshold {
			continue
		}
		out.Triggers["deal_idle"]++

		subject := followUpPrefix + deal.Name
		if d.hasOpenTask(tenant, subject, string(tasks.EntityDeal), deal.ID) {
			out.Skipped++
			continue
		}
		task, err := d.tasksStore.CreateTask(tasks.Task{
			TenantID: tenant,
			Type:     tasks.TaskEmail,
			Subject:  subject,
			Notes: fmt.Sprintf("Automation rule: deal idle in stage %q for %d day(s) (stall threshold %d).",
				deal.Stage, idleDays, threshold),
			DueDate:    d.date(followUpDueInDays),
			AssignedTo: assignedToAutomation,
			Status:     tasks.TaskOpen,
			EntityType: tasks.EntityDeal,
			EntityID:   deal.ID,
		})
		if err != nil {
			return "", nil, 0, err
		}
		out.Created = append(out.Created, task)
	}

	// Trigger 2 — leads without any open follow-up get an intro-call task.
	allLeads, err := d.listAllLeads(tenant)
	if err != nil {
		return "", nil, 0, err
	}
	for _, lead := range allLeads {
		out.Evaluated["leads"]++
		totalChecks++
		if lead.CreatedAt.IsZero() && lead.UpdatedAt.IsZero() {
			continue
		}
		completeChecks++

		if d.hasOpenTask(tenant, "", string(tasks.EntityLead), lead.ID) {
			continue
		}
		out.Triggers["lead_without_followup"]++

		task, err := d.tasksStore.CreateTask(tasks.Task{
			TenantID:   tenant,
			Type:       tasks.TaskCall,
			Subject:    introCallPrefix + lead.Name,
			Notes:      "Automation rule: lead had no open follow-up task.",
			DueDate:    d.date(introCallDueInDays),
			AssignedTo: assignedToAutomation,
			Status:     tasks.TaskOpen,
			EntityType: tasks.EntityLead,
			EntityID:   lead.ID,
		})
		if err != nil {
			return "", nil, 0, err
		}
		out.Created = append(out.Created, task)
	}

	// Trigger 3 — overdue open tasks get chased once each.
	overdue, _, err := d.tasksStore.ListTasks(tenant, tasks.TaskFilter{Status: tasks.TaskOpen})
	if err != nil {
		return "", nil, 0, err
	}
	today := d.date(0)
	for _, task := range overdue {
		out.Evaluated["tasks"]++
		totalChecks++
		if task.DueDate == "" {
			continue
		}
		completeChecks++

		if task.DueDate >= today {
			continue
		}
		out.Triggers["overdue_followup"]++

		chaseSubject := chaseSubjectPrefix + task.Subject
		if d.hasOpenTask(tenant, chaseSubject, string(task.EntityType), task.EntityID) {
			out.Skipped++
			continue
		}
		created, err := d.tasksStore.CreateTask(tasks.Task{
			TenantID:   tenant,
			Type:       tasks.TaskEmail,
			Subject:    chaseSubject,
			Notes:      fmt.Sprintf("Automation rule: task %q was due %s.", task.Subject, task.DueDate),
			DueDate:    d.date(chaseDueInDays),
			AssignedTo: assignedToAutomation,
			Status:     tasks.TaskOpen,
			EntityType: task.EntityType,
			EntityID:   task.EntityID,
		})
		if err != nil {
			return "", nil, 0, err
		}
		out.Created = append(out.Created, created)
	}

	confidence := 1.0
	if totalChecks > 0 {
		confidence = float64(completeChecks) / float64(totalChecks)
	}

	return fmt.Sprintf("auto-task: created %d task(s), skipped %d existing", len(out.Created), out.Skipped),
		out,
		confidence,
		nil
}
