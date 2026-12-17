// lead_score.go implements the lead-score agent: a deterministic two-signal
// rule score over the stored leads — recency (how fresh the record is) and
// engagement (how much the lead has been worked). No external AI calls; the
// score is computed from the stored fields only.

package agents

import (
	"fmt"

	"github.com/webdevshayan/entityflow/apps/api/leads"
	"github.com/webdevshayan/entityflow/apps/api/tasks"
)

// Recency bands, in points out of 50: a lead touched in the last 3 days is
// maximally fresh; past 60 days it contributes nothing.
const (
	recency3Days  = 50
	recency7Days  = 40
	recency14Days = 30
	recency30Days = 20
	recency60Days = 10
)

// Engagement weights, in points out of 50: an email on file (15), a company
// association (15), captured notes (20).
const (
	engagementEmailPoints   = 15
	engagementCompanyPoints = 15
	engagementNotesPoints   = 20
)

// Tier cut-offs for the 0-100 score.
const (
	tierHot  = 70
	tierWarm = 40
)

type leadScoreRow struct {
	LeadID  string   `json:"lead_id"`
	Name    string   `json:"name"`
	Score   int      `json:"score"`
	Tier    string   `json:"tier"`
	Reasons []string `json:"reasons"`
}

type leadScoreOutput struct {
	Scores  []leadScoreRow `json:"scores"`
	Summary map[string]int `json:"summary"`
}

func runLeadScore(d *Dispatcher, tenant, entityType, entityID string) (string, any, float64, error) {
	var rows []leadScoreRow

	if entityID != "" {
		if entityType != string(tasks.EntityLead) {
			return "", nil, 0, ErrEntityRequired
		}
		lead, err := d.leadStore.Get(tenant, entityID)
		if err != nil {
			return "", nil, 0, ErrEntityNotFound
		}
		rows = append(rows, scoreLead(d, lead))
	} else {
		leads, err := d.listAllLeads(tenant)
		if err != nil {
			return "", nil, 0, err
		}
		for _, lead := range leads {
			rows = append(rows, scoreLead(d, lead))
		}
	}

	summary := map[string]int{"hot": 0, "warm": 0, "cold": 0, "scored": len(rows)}
	completeness := 0.0
	for _, row := range rows {
		summary[row.Tier]++
		completeness += tierConfidence(row.Score)
	}

	confidence := 1.0
	if len(rows) > 0 {
		confidence = completeness / float64(len(rows))
	}

	if entityID != "" {
		return "scored lead " + entityID, leadScoreOutput{Scores: rows, Summary: summary}, confidence, nil
	}

	return fmt.Sprintf("scored %d lead(s)", len(rows)), leadScoreOutput{Scores: rows, Summary: summary}, confidence, nil
}

// scoreLead computes one lead's two-signal score with human-readable reasons
// for each contributing band.
func scoreLead(d *Dispatcher, lead leads.Lead) leadScoreRow {
	row := leadScoreRow{LeadID: lead.ID, Name: lead.Name, Reasons: []string{}}

	// Recency: the record's own freshness, from updated_at falling back to
	// created_at.
	freshness := lead.UpdatedAt
	if freshness.IsZero() {
		freshness = lead.CreatedAt
	}
	idleDays := d.daysSince(freshness)
	switch {
	case idleDays <= 3:
		row.Score += recency3Days
		row.Reasons = append(row.Reasons, fmt.Sprintf("touched %d day(s) ago", idleDays))
	case idleDays <= 7:
		row.Score += recency7Days
		row.Reasons = append(row.Reasons, fmt.Sprintf("touched %d day(s) ago", idleDays))
	case idleDays <= 14:
		row.Score += recency14Days
		row.Reasons = append(row.Reasons, fmt.Sprintf("touched %d day(s) ago", idleDays))
	case idleDays <= 30:
		row.Score += recency30Days
		row.Reasons = append(row.Reasons, fmt.Sprintf("touched %d day(s) ago", idleDays))
	case idleDays <= 60:
		row.Score += recency60Days
		row.Reasons = append(row.Reasons, fmt.Sprintf("touched %d day(s) ago", idleDays))
	default:
		row.Reasons = append(row.Reasons, fmt.Sprintf("stale: untouched for %d day(s)", idleDays))
	}

	// Engagement: the captured contact surface.
	if lead.Email != "" {
		row.Score += engagementEmailPoints
		row.Reasons = append(row.Reasons, "email on file")
	}
	if lead.Company != "" {
		row.Score += engagementCompanyPoints
		row.Reasons = append(row.Reasons, "company association")
	}
	if lead.Notes != "" {
		row.Score += engagementNotesPoints
		row.Reasons = append(row.Reasons, "notes captured")
	}

	row.Tier = tierFor(row.Score)

	return row
}

func tierFor(score int) string {
	switch {
	case score >= tierHot:
		return "hot"
	case score >= tierWarm:
		return "warm"
	}

	return "cold"
}

// tierConfidence maps a lead's data coverage to a confidence weight: a lead
// with every engagement field filled is fully scored data; an empty lead is
// a coin flip.
func tierConfidence(score int) float64 {
	// The 35 engagement points stand in for the three data signals.
	const maxEngagement = engagementEmailPoints + engagementCompanyPoints + engagementNotesPoints

	coverage := score
	if coverage > maxEngagement {
		coverage = maxEngagement
	}

	return float64(coverage) / float64(maxEngagement)
}
