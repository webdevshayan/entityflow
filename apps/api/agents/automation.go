// automation.go documents and implements the deterministic automation rules
// the agents evaluate on every run. The rules engine has one rule class:
//
//      Deal idle in stage N days -> auto-create a follow-up task
//
// evaluated by the auto-task agent on each run (trigger dealIdle below) and
// flagged by the deal-risk agent (risk reason "idle in <stage>"). The stage
// thresholds shrink as a deal advances: late-stage deals are hotter and go
// stale sooner. All thresholds are deterministic constants — no clock
// configuration, no external signals.

package agents

import "github.com/webdevshayan/entityflow/apps/api/deals"

// StageIdleDays is the per-stage stall threshold, in days: a deal sitting
// in a stage longer than this is idle. Won/lost deals never idle — they are
// terminal.
var StageIdleDays = map[deals.DealStage]int{
	deals.StageDiscovery:   21,
	deals.StageQualified:   14,
	deals.StageProposal:    10,
	deals.StageNegotiation: 7,
}

// IdleThresholdDays returns the stall threshold for a stage; terminal and
// unknown stages report 0 (never idle).
func IdleThresholdDays(stage deals.DealStage) int {
	if days, ok := StageIdleDays[stage]; ok {
		return days
	}

	return 0
}

// Automation task shapes the rules engine creates. assignedToAutomation is
// the sentinel assignee marking rule-created tasks, and the "Chase: "
// subject prefix marks overdue-task follow-ups so idempotence checks can
// recognize them.
const (
	assignedToAutomation = "auto-task"

	followUpDueInDays  = 3
	introCallDueInDays = 2
	chaseDueInDays     = 1

	chaseSubjectPrefix = "Chase: "
	followUpPrefix     = "Follow up on deal: "
	introCallPrefix    = "Intro call with "
)

// highValueDealCents is the deal-value bar for the deal-risk agent's
// "high-value deal with no open activities" signal: $50,000.00 in cents.
const highValueDealCents int64 = 5_000_000
