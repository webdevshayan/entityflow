// Package agents implements the deterministic CRM agent layer: rule-based
// agents over the stored leads, deals and tasks — lead scoring, deal-risk
// assessment, next-best-action suggestions and auto-task drafts — plus the
// run-log store and HTTP surface in this package's siblings. No external AI
// calls: the same stored state always yields the same output.
package agents

import (
	"fmt"
	"time"

	"github.com/webdevshayan/entityflow/apps/api/deals"
	"github.com/webdevshayan/entityflow/apps/api/leads"
	"github.com/webdevshayan/entityflow/apps/api/tasks"
)

// DefaultStallDays is the automation-rule threshold when the caller does not
// send one: a deal sitting in the same stage for two weeks is stalled.
const DefaultStallDays = 14

// minStallDays/maxStallDays bound the caller-provided threshold so one
// request can neither trip on zero nor scan centuries of history.
const (
	minStallDays = 1
	maxStallDays = 365
)

// ClampStallDays validates the caller-provided stall threshold.
func ClampStallDays(days int) (int, bool) {
	if days < minStallDays || days > maxStallDays {
		return 0, false
	}

	return days, true
}

// ---------------------------------------------------------------------
// lead scoring — deterministic recency/engagement rules
// ---------------------------------------------------------------------

// LeadScore is one lead's score with the reasons behind it. Confidence is
// score/100 — the rules are the whole model, so the confidence in the
// suggestion is exactly the score itself.
type LeadScore struct {
	LeadID     string   `json:"lead_id"`
	Name       string   `json:"name"`
	Score      int      `json:"score"`
	Reasons    []string `json:"reasons"`
	Confidence float64  `json:"confidence"`
}

// ScoreLeads scores the given leads (already tenant-filtered by the caller)
// deterministically:
//
//	recency (0-40):  days since last update — <=7: 40, <=14: 25, <=30: 10, else 0
//	contact (0-40):  has email +20, has company +20
//	context (0-20):  notes >= 40 chars +20 (someone has been researching)
//
// Newest-updated leads sort first; ties keep the input order.
func ScoreLeads(now time.Time, leadList []leads.Lead) []LeadScore {
	out := make([]LeadScore, 0, len(leadList))
	for _, lead := range leadList {
		score := 0
		reasons := []string{}

		days := int(now.Sub(lead.UpdatedAt).Hours() / 24)
		switch {
		case days <= 7:
			score += 40
			reasons = append(reasons, "touched within the last week")
		case days <= 14:
			score += 25
			reasons = append(reasons, "touched within the last two weeks")
		case days <= 30:
			score += 10
			reasons = append(reasons, "touched within the last month")
		default:
			reasons = append(reasons, fmt.Sprintf("stale: no update in %d days", days))
		}

		if lead.Email != "" {
			score += 20
			reasons = append(reasons, "has an email on file")
		}
		if lead.Company != "" {
			score += 20
			reasons = append(reasons, "tied to a company")
		}
		if len(lead.Notes) >= 40 {
			score += 20
			reasons = append(reasons, "researched: notes are substantive")
		}

		out = append(out, LeadScore{
			LeadID:     lead.ID,
			Name:       lead.Name,
			Score:      score,
			Reasons:    reasons,
			Confidence: float64(score) / 100,
		})
	}

	// Stable sort by score descending (insertion order breaks ties).
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j].Score > out[j-1].Score; j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}

	return out
}

// ---------------------------------------------------------------------
// deal risk — stalled-stage timer
// ---------------------------------------------------------------------

// DealRiskItem is one deal's stall assessment. Won/lost deals are never
// risky — the pipeline is over for them.
type DealRiskItem struct {
	DealID      string   `json:"deal_id"`
	Title       string   `json:"title"`
	Stage       string   `json:"stage"`
	DaysInStage int      `json:"days_in_stage"`
	Risk        string   `json:"risk"` // high | medium | low
	Reasons     []string `json:"reasons"`
	Confidence  float64  `json:"confidence"`
}

// Risk levels for a stall threshold of N days: >= 2N is high, >= N is
// medium, anything under is low.
const (
	RiskHigh   = "high"
	RiskMedium = "medium"
	RiskLow    = "low"
)

// AssessDealRisk evaluates every non-won/lost deal against the stall
// threshold. Input must already be tenant-filtered by the caller.
func AssessDealRisk(now time.Time, dealList []deals.Deal, stallDays int) []DealRiskItem {
	out := []DealRiskItem{}
	for _, deal := range dealList {
		if deal.Stage == string(deals.StageWon) || deal.Stage == string(deals.StageLost) {
			continue
		}

		days := int(now.Sub(deal.StageEnteredAt).Hours() / 24)
		if days < 0 {
			days = 0
		}

		var risk, reason string
		var confidence float64
		switch {
		case days >= 2*stallDays:
			risk = RiskHigh
			reason = fmt.Sprintf("no stage movement in %d days (threshold %d)", days, 2*stallDays)
			confidence = 0.9
		case days >= stallDays:
			risk = RiskMedium
			reason = fmt.Sprintf("no stage movement in %d days (threshold %d)", days, stallDays)
			confidence = 0.6
		default:
			risk = RiskLow
			reason = fmt.Sprintf("stage is fresh (%d days)", days)
			confidence = 0.3
		}

		out = append(out, DealRiskItem{
			DealID:      deal.ID,
			Title:       deal.Title,
			Stage:       deal.Stage,
			DaysInStage: days,
			Risk:        risk,
			Reasons:     []string{reason},
			Confidence:  confidence,
		})
	}

	// Highest-risk first (stable insertion order otherwise).
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && riskRank(out[j].Risk) < riskRank(out[j-1].Risk); j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}

	return out
}

func riskRank(risk string) int {
	switch risk {
	case RiskHigh:
		return 0
	case RiskMedium:
		return 1
	default:
		return 2
	}
}

// ---------------------------------------------------------------------
// next best action — one suggestion per entity
// ---------------------------------------------------------------------

// Suggestion is one next-best-action output row.
type Suggestion struct {
	EntityType string   `json:"entity_type"`
	EntityID   string   `json:"entity_id"`
	Title      string   `json:"entity_title"`
	Action     string   `json:"action"`
	Reasons    []string `json:"reasons"`
	Confidence float64  `json:"confidence"`
}

// NextBestActions derives, for every entity in the (already tenant-filtered)
// inputs, the single most useful next step from stored state only:
//
//   - a deal at/over the stall threshold (not won/lost) -> schedule a
//     follow-up call on it
//   - a deal still in "new" -> qualify it
//   - a lead with no open tasks -> make an intro call
//   - a lead without an email -> collect the contact email
//
// At most one suggestion per entity; entities with nothing to do are absent.
func NextBestActions(now time.Time, dealList []deals.Deal, leadList []leads.Lead,
	taskList []tasks.Task, stallDays int) []Suggestion {

	openByEntity := map[string]bool{}
	for _, task := range taskList {
		if task.Status == string(tasks.StatusOpen) {
			openByEntity[task.EntityID] = true
		}
	}

	out := []Suggestion{}
	for _, deal := range dealList {
		if deal.Stage == string(deals.StageWon) || deal.Stage == string(deals.StageLost) {
			continue
		}
		days := int(now.Sub(deal.StageEnteredAt).Hours() / 24)
		if days < 0 {
			days = 0
		}
		switch {
		case days >= stallDays && !openByEntity[deal.ID]:
			out = append(out, Suggestion{
				EntityType: "deal", EntityID: deal.ID, Title: deal.Title,
				Action:     "Schedule a follow-up call — the deal has been sitting in " + deal.Stage,
				Reasons:    []string{fmt.Sprintf("%d days in stage, threshold %d", days, stallDays)},
				Confidence: 0.9,
			})
		case deal.Stage == string(deals.StageNew):
			out = append(out, Suggestion{
				EntityType: "deal", EntityID: deal.ID, Title: deal.Title,
				Action:     "Qualify the deal: confirm budget, authority, need, timeline",
				Reasons:    []string{"deal is still in new"},
				Confidence: 0.5,
			})
		}
	}
	for _, lead := range leadList {
		if lead.Email == "" {
			out = append(out, Suggestion{
				EntityType: "lead", EntityID: lead.ID, Title: lead.Name,
				Action:     "Collect the contact email — enrichment is incomplete",
				Reasons:    []string{"no email on file"},
				Confidence: 0.6,
			})
		}
		if !openByEntity[lead.ID] {
			out = append(out, Suggestion{
				EntityType: "lead", EntityID: lead.ID, Title: lead.Name,
				Action:     "Make an intro call — no open activity",
				Reasons:    []string{"no open tasks reference this lead"},
				Confidence: 0.5,
			})
		}
	}

	return out
}

// ---------------------------------------------------------------------
// auto-task generation — follow-ups for risky deals, deduped
// ---------------------------------------------------------------------

// TaskDraft is a task the auto-task agent wants created. The dispatcher
// persists drafts through the tasks store.
type TaskDraft struct {
	Task tasks.Task `json:"-"`
	// DedupeKey makes re-runs idempotent: one open follow-up per deal.
	DedupeKey string `json:"dedupe_key"`
	Title     string `json:"title"`
	Reason    string `json:"reason"`
}

// AutoTaskDrafts proposes follow-up tasks for the at-risk deals (medium and
// high only — low-risk deals do not need an automated nudge) that do not
// already carry an open follow-up. Input must be tenant-filtered.
func AutoTaskDrafts(now time.Time, risky []DealRiskItem, taskList []tasks.Task, _ int) []TaskDraft {
	openFollowUp := map[string]bool{}
	for _, task := range taskList {
		if task.Status == string(tasks.StatusOpen) &&
			(task.EntityType == "deal" || task.EntityType == "") {
			openFollowUp[task.EntityID] = true
		}
	}

	drafts := []TaskDraft{}
	for _, item := range risky {
		if item.Risk != RiskHigh && item.Risk != RiskMedium {
			continue
		}
		if openFollowUp[item.DealID] {
			continue
		}
		due := now.Add(3 * 24 * time.Hour)
		drafts = append(drafts, TaskDraft{
			Task: tasks.Task{
				Title:      "Follow up: " + item.Title,
				Kind:       string(tasks.KindCall),
				Status:     string(tasks.StatusOpen),
				EntityType: "deal",
				EntityID:   item.DealID,
				Notes:      "Auto-generated: deal stalled " + fmt.Sprintf("%d days in %s", item.DaysInStage, item.Stage),
				DueAt:      &due,
			},
			DedupeKey: "deal:" + item.DealID,
			Title:     "Follow up: " + item.Title,
			Reason:    item.Reasons[0],
		})
	}

	return drafts
}
