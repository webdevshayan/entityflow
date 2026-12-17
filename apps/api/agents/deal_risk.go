// deal_risk.go implements the deal-risk agent: a stalled-stage timer scan
// over the tenant's open deals. Every non-terminal deal is checked against
// the automation thresholds (see automation.go) plus close-date and
// high-value signals; anything flagged comes back with reasons.

package agents

import (
	"fmt"
	"strings"

	"github.com/webdevshayan/entityflow/apps/api/deals"
	"github.com/webdevshayan/entityflow/apps/api/tasks"
)

type dealRiskRow struct {
	DealID        string   `json:"deal_id"`
	Name          string   `json:"name"`
	Stage         string   `json:"stage"`
	ValueCents    int64    `json:"value_cents"`
	CloseDate     string   `json:"close_date,omitempty"`
	IdleDays      int      `json:"idle_days"`
	ThresholdDays int      `json:"threshold_days"`
	RiskLevel     string   `json:"risk_level"`
	Reasons       []string `json:"reasons"`
}

type dealRiskOutput struct {
	Risks   []dealRiskRow  `json:"risks"`
	Summary map[string]int `json:"summary"`
}

// Risk levels. High means act today: a stall at 1.5x its threshold, a
// close date already in the past, or a high-value deal gone quiet.
const (
	riskHigh   = "high"
	riskMedium = "medium"
)

// highRiskFactor is the stall multiple that escalates medium to high.
const highRiskFactor = 3 // idle >= threshold + threshold*highRiskFactor/2 → high

func runDealRisk(d *Dispatcher, tenant, _, _ string) (string, any, float64, error) {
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

	risks := []dealRiskRow{}
	reviewed := 0
	atRisk := 0
	high := 0
	complete := 0

	for _, deal := range dealsList {
		if deal.Stage == deals.StageWon || deal.Stage == deals.StageLost {
			continue
		}
		reviewed++

		if deal.ValueCents > 0 && deal.CloseDate != "" {
			complete++
		}

		idleDays := d.daysSince(deal.StageEnteredAt)
		threshold := IdleThresholdDays(deal.Stage)
		row := dealRiskRow{
			DealID:        deal.ID,
			Name:          deal.Name,
			Stage:         string(deal.Stage),
			ValueCents:    deal.ValueCents,
			CloseDate:     deal.CloseDate,
			IdleDays:      idleDays,
			ThresholdDays: threshold,
			Reasons:       []string{},
		}

		if threshold > 0 && idleDays >= threshold {
			row.Reasons = append(row.Reasons, fmt.Sprintf(
				"idle in %q for %d day(s) (stall threshold %d)", deal.Stage, idleDays, threshold))
		}
		if deal.CloseDate != "" {
			if daysUntil(d.now(), deal.CloseDate) < 0 {
				row.Reasons = append(row.Reasons, fmt.Sprintf(
					"close date %s has passed while the deal is still open", deal.CloseDate))
			}
		}
		if deal.ValueCents >= highValueDealCents && !d.hasOpenTask(tenant, "", string(tasks.EntityDeal), deal.ID) {
			row.Reasons = append(row.Reasons, "high-value deal with no open activities")
		}

		if len(row.Reasons) > 0 {
			row.RiskLevel = riskLevelFor(idleDays, threshold, row.Reasons)
			atRisk++
			if row.RiskLevel == riskHigh {
				high++
			}
			risks = append(risks, row)
		}
	}

	summary := map[string]int{
		"reviewed": reviewed,
		"at_risk":  atRisk,
		"high":     high,
	}

	confidence := 1.0
	if reviewed > 0 {
		confidence = 0.5 + 0.5*float64(complete)/float64(reviewed)
	}

	return fmt.Sprintf("scanned %d open deal(s), %d at risk", reviewed, atRisk),
		dealRiskOutput{Risks: risks, Summary: summary},
		confidence,
		nil
}

// riskLevelFor escalates a flagged deal: a stall well past its threshold or
// a passed close date is high; anything else flagged is medium.
func riskLevelFor(idleDays, threshold int, reasons []string) string {
	for _, reason := range reasons {
		if strings.Contains(reason, "close date") {
			return riskHigh
		}
	}
	if threshold > 0 && idleDays >= threshold+threshold*(highRiskFactor-1)/2 {
		return riskHigh
	}

	return riskMedium
}
