// next_best_action.go implements the next-best-action agent: for one
// entity, a rule pass over the stored data produces an ordered, rationaled
// list of suggested follow-ups. Deterministic rules only — the same stored
// state always yields the same actions.

package agents

import (
	"fmt"
	"time"

	"github.com/webdevshayan/entityflow/apps/api/deals"
	"github.com/webdevshayan/entityflow/apps/api/tasks"
)

type suggestedAction struct {
	Action    string `json:"action"`
	Rationale string `json:"rationale"`
	Priority  int    `json:"priority"`
}

type nextBestActionOutput struct {
	EntityType string            `json:"entity_type"`
	EntityID   string            `json:"entity_id"`
	Actions    []suggestedAction `json:"actions"`
}

// Rules per entity type — the denominators of the confidence computation.
const (
	leadRules    = 4
	dealRules    = 4
	contactRules = 3
	companyRules = 3
)

func runNextBestAction(d *Dispatcher, tenant, entityType, entityID string) (string, any, float64, error) {
	if entityType == "" || entityID == "" {
		return "", nil, 0, ErrEntityRequired
	}

	switch tasks.EntityType(entityType) {
	case tasks.EntityLead:
		return nextForLead(d, tenant, entityID)
	case tasks.EntityDeal:
		return nextForDeal(d, tenant, entityID)
	case tasks.EntityContact:
		return nextForContact(d, tenant, entityID)
	case tasks.EntityCompany:
		return nextForCompany(d, tenant, entityID)
	}

	return "", nil, 0, ErrEntityNotFound
}

func nextForLead(d *Dispatcher, tenant, entityID string) (string, any, float64, error) {
	lead, err := d.leadStore.Get(tenant, entityID)
	if err != nil {
		return "", nil, 0, ErrEntityNotFound
	}

	actions := []suggestedAction{}
	matched := 0
	idleDays := d.daysSince(orFreshness(lead.UpdatedAt, lead.CreatedAt))

	if !d.hasOpenTask(tenant, "", string(tasks.EntityLead), lead.ID) {
		matched++
		actions = append(actions, suggestedAction{
			Action:    "schedule_intro_call",
			Rationale: "No open follow-up task for this lead — book the first call.",
			Priority:  1,
		})
	}
	if idleDays > 14 {
		matched++
		actions = append(actions, suggestedAction{
			Action:    "send_reengagement_email",
			Rationale: fmt.Sprintf("Lead has been quiet for %d day(s) — send a re-engagement note.", idleDays),
			Priority:  2,
		})
	}
	if lead.Email == "" {
		matched++
		actions = append(actions, suggestedAction{
			Action:    "capture_email_address",
			Rationale: "No email on file — outreach cannot reach this lead.",
			Priority:  2,
		})
	}
	if lead.Notes == "" {
		matched++
		actions = append(actions, suggestedAction{
			Action:    "capture_discovery_notes",
			Rationale: "No notes captured — record discovery context while it is fresh.",
			Priority:  3,
		})
	}

	return d.summarize(tasks.EntityLead, "next action for lead", entityID, actions, matched, leadRules)
}

func nextForDeal(d *Dispatcher, tenant, entityID string) (string, any, float64, error) {
	deal, err := d.dealsStore.Get(tenant, entityID)
	if err != nil {
		return "", nil, 0, ErrEntityNotFound
	}

	actions := []suggestedAction{}
	matched := 0
	idleDays := d.daysSince(deal.StageEnteredAt)
	threshold := IdleThresholdDays(deal.Stage)
	terminal := deal.Stage == deals.StageWon || deal.Stage == deals.StageLost

	if !terminal && threshold > 0 && idleDays >= threshold {
		matched++
		actions = append(actions, suggestedAction{
			Action:    "send_stage_followup",
			Rationale: fmt.Sprintf("Deal has sat in %q for %d day(s) (stall threshold %d) — follow up.", deal.Stage, idleDays, threshold),
			Priority:  1,
		})
	}
	if !d.hasOpenTask(tenant, "", string(tasks.EntityDeal), deal.ID) {
		matched++
		actions = append(actions, suggestedAction{
			Action:    "create_next_step_task",
			Rationale: "No open task on this deal — define the next concrete step.",
			Priority:  1,
		})
	}
	if closeIn := daysUntil(d.now(), deal.CloseDate); !terminal && closeIn >= 0 && closeIn <= 7 {
		matched++
		actions = append(actions, suggestedAction{
			Action:    "confirm_close_plan",
			Rationale: fmt.Sprintf("Close date is %d day(s) out — confirm the close plan before the date lands.", closeIn),
			Priority:  2,
		})
	}
	if !terminal && deal.CloseDate != "" && daysUntil(d.now(), deal.CloseDate) < 0 {
		matched++
		actions = append(actions, suggestedAction{
			Action:    "reset_close_date",
			Rationale: "The close date has passed while the deal is still open — reset it or close the deal.",
			Priority:  1,
		})
	}

	return d.summarize(tasks.EntityDeal, "next action for deal", entityID, actions, matched, dealRules)
}

func nextForContact(d *Dispatcher, tenant, entityID string) (string, any, float64, error) {
	contact, err := d.contactsStore.Get(tenant, entityID)
	if err != nil {
		return "", nil, 0, ErrEntityNotFound
	}

	actions := []suggestedAction{}
	matched := 0

	if contact.Email == "" {
		matched++
		actions = append(actions, suggestedAction{
			Action:    "capture_email_address",
			Rationale: "No email on file for this contact.",
			Priority:  1,
		})
	}
	if contact.CompanyID == "" {
		matched++
		actions = append(actions, suggestedAction{
			Action:    "link_to_company",
			Rationale: "Contact is not tied to a company — link them to map the account.",
			Priority:  2,
		})
	}
	if !d.hasOpenTask(tenant, "", string(tasks.EntityContact), contact.ID) {
		matched++
		actions = append(actions, suggestedAction{
			Action:    "schedule_checkin_call",
			Rationale: "No open check-in on this contact — keep the relationship warm.",
			Priority:  2,
		})
	}

	return d.summarize(tasks.EntityContact, "next action for contact", entityID, actions, matched, contactRules)
}

func nextForCompany(d *Dispatcher, tenant, entityID string) (string, any, float64, error) {
	company, err := d.companiesStore.Get(tenant, entityID)
	if err != nil {
		return "", nil, 0, ErrEntityNotFound
	}

	actions := []suggestedAction{}
	matched := 0

	contacts, _, err := d.contactsStore.List(tenant, 1, 1000, company.ID)
	if err != nil {
		return "", nil, 0, err
	}
	if len(contacts) == 0 {
		matched++
		actions = append(actions, suggestedAction{
			Action:    "map_buying_committee",
			Rationale: "No contacts linked to this company — map the buying committee.",
			Priority:  1,
		})
	}
	dealsList, _, err := d.dealsStore.List(tenant, 1, 1000, "")
	if err != nil {
		return "", nil, 0, err
	}
	dealTotal := 0
	for _, deal := range dealsList {
		if deal.CompanyID == company.ID {
			dealTotal++
		}
	}
	if dealTotal == 0 {
		matched++
		actions = append(actions, suggestedAction{
			Action:    "create_first_opportunity",
			Rationale: "No deals in the pipeline — qualify this company into an opportunity.",
			Priority:  2,
		})
	}
	if !d.hasOpenTask(tenant, "", string(tasks.EntityCompany), company.ID) {
		matched++
		actions = append(actions, suggestedAction{
			Action:    "plan_outreach",
			Rationale: "No open outreach task for this company.",
			Priority:  3,
		})
	}

	return d.summarize(tasks.EntityCompany, "next action for company", entityID, actions, matched, companyRules)
}

// summarize folds the rule matches into the run's summary, output, and a
// confidence computed from how many rules had something to say (the
// fallback counts as one matched rule so a quiet entity still gets an
// actionable suggestion).
func (d *Dispatcher) summarize(entityType tasks.EntityType, prefix, entityID string, actions []suggestedAction, matched, totalRules int) (string, any, float64, error) {
	if len(actions) == 0 {
		actions = append(actions, suggestedAction{
			Action:    "log_routine_checkin",
			Rationale: "No high-signal triggers on this entity right now — log a routine check-in.",
			Priority:  1,
		})
		matched++
	}

	confidence := float64(matched) / float64(totalRules)
	if confidence > 1 {
		confidence = 1
	}

	return fmt.Sprintf("%s %s", prefix, entityID),
		nextBestActionOutput{EntityType: string(entityType), EntityID: entityID, Actions: actions},
		confidence,
		nil
}

// orFreshness picks the freshest of the two record timestamps.
func orFreshness(updated, created time.Time) time.Time {
	if updated.IsZero() {
		return created
	}

	return updated
}

// daysUntil parses a YYYY-MM-DD date against the clock; an unparseable date
// reports 0 (the handlers validate dates, so this only guards agents from
// foreign data).
func daysUntil(now time.Time, date string) int {
	if date == "" {
		return 0
	}
	target, err := time.Parse("2006-01-02", date)
	if err != nil {
		return 0
	}

	return int(target.Sub(now).Hours() / 24)
}
