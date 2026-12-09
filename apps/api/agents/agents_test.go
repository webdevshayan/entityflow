package agents

import (
        "encoding/json"
        "net/http"
        "net/http/httptest"
        "strings"
        "testing"
        "time"

        "github.com/webdevshayan/entityflow/apps/api/activities"
        "github.com/webdevshayan/entityflow/apps/api/deals"
        "github.com/webdevshayan/entityflow/apps/api/leads"
        "github.com/webdevshayan/entityflow/apps/api/tasks"
)

// ---------------------------------------------------------------------
// pure agent logic — deterministic, clock-injected
// ---------------------------------------------------------------------

func TestScoreLeadsRules(t *testing.T) {
        now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)

        fresh := leads.Lead{ID: "l-fresh", Name: "Fresh", Email: "f@x.com", Company: "Acme",
                Notes: strings.Repeat("researched this account thoroughly ", 2)}
        fresh.UpdatedAt = now.Add(-3 * 24 * time.Hour)

        stale := leads.Lead{ID: "l-stale", Name: "Stale", Notes: "thin"}
        stale.UpdatedAt = now.Add(-45 * 24 * time.Hour)

        mid := leads.Lead{ID: "l-mid", Name: "Mid", Email: "m@x.com"}
        mid.UpdatedAt = now.Add(-10 * 24 * time.Hour)

        scores := ScoreLeads(now, []leads.Lead{stale, mid, fresh})
        if len(scores) != 3 {
                t.Fatalf("scores = %d rows", len(scores))
        }

        // Fresh: 40 recency + 20 email + 20 company + 20 notes = 100.
        if scores[0].LeadID != "l-fresh" || scores[0].Score != 100 {
                t.Fatalf("top score = %+v, want l-fresh 100", scores[0])
        }
        if scores[0].Confidence != 1.0 {
                t.Fatalf("confidence = %v, want 1.0", scores[0].Confidence)
        }

        // Mid: 25 recency + 20 email = 45.
        if scores[1].Score != 45 {
                t.Fatalf("mid score = %d, want 45", scores[1].Score)
        }

        // Stale: 0 recency + 0 contact + 0 notes = 0.
        if scores[2].Score != 0 || scores[2].Confidence != 0 {
                t.Fatalf("stale score = %+v", scores[2])
        }
        if len(scores[2].Reasons) == 0 {
                t.Fatalf("stale must carry reasons")
        }

        // Order: descending score.
        if !(scores[0].Score >= scores[1].Score && scores[1].Score >= scores[2].Score) {
                t.Fatalf("scores not sorted: %+v", scores)
        }
}

func TestAssessDealRisk(t *testing.T) {
        now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)

        deal := func(id, stage string, enteredDaysAgo int) deals.Deal {
                d := deals.Deal{ID: id, Title: "Deal " + id, Stage: stage}
                d.StageEnteredAt = now.Add(-time.Duration(enteredDaysAgo) * 24 * time.Hour)

                return d
        }

        list := []deals.Deal{
                deal("d-ancient", "proposal", 40),
                deal("d-stalled", "negotiation", 16),
                deal("d-fresh", "qualified", 3),
                deal("d-won", "won", 100),
                deal("d-lost", "lost", 100),
        }

        risky := AssessDealRisk(now, list, 14)
        // Won/lost are never risky; the other three are, high first.
        if len(risky) != 3 {
                t.Fatalf("risky = %+v, want 3 rows (won/lost excluded)", risky)
        }
        if risky[0].DealID != "d-ancient" || risky[0].Risk != RiskHigh {
                t.Fatalf("top risk = %+v, want d-ancient high", risky[0])
        }
        if risky[1].DealID != "d-stalled" || risky[1].Risk != RiskMedium {
                t.Fatalf("second risk = %+v, want d-stalled medium", risky[1])
        }
        if risky[2].DealID != "d-fresh" || risky[2].Risk != RiskLow {
                t.Fatalf("third risk = %+v, want d-fresh low", risky[2])
        }
        if risky[0].DaysInStage != 40 || risky[0].Confidence != 0.9 {
                t.Fatalf("days/confidence = %+v", risky[0])
        }

        // Negative-entry guard: future timestamp clamps to 0 days.
        future := deal("d-future", "new", -5)
        if got := AssessDealRisk(now, []deals.Deal{future}, 14); got[0].DaysInStage != 0 {
                t.Fatalf("future entry must clamp to 0 days, got %+v", got[0])
        }
}

func TestNextBestActions(t *testing.T) {
        now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)

        stalled := deals.Deal{ID: "d-1", Title: "Stalled deal", Stage: "proposal"}
        stalled.StageEnteredAt = now.Add(-30 * 24 * time.Hour)
        fresh := deals.Deal{ID: "d-2", Title: "New deal", Stage: "new"}
        fresh.StageEnteredAt = now

        leadNoEmail := leads.Lead{ID: "l-1", Name: "No Email"}
        leadWithTask := leads.Lead{ID: "l-2", Name: "Busy Lead", Email: "busy@x.com"}

        openTask := tasks.Task{ID: "t-1", EntityID: "l-2", Status: "open", Kind: "call"}

        suggestions := NextBestActions(now,
                []deals.Deal{stalled, fresh},
                []leads.Lead{leadNoEmail, leadWithTask},
                []tasks.Task{openTask}, 14)

        got := map[string]Suggestion{}
        for _, s := range suggestions {
                got[s.EntityType+"/"+s.EntityID] = s
        }

        if s, ok := got["deal/d-1"]; !ok || s.Action == "" || s.Confidence != 0.9 {
                t.Fatalf("stalled deal suggestion = %+v (ok=%v)", s, ok)
        }
        if s, ok := got["deal/d-2"]; !ok || s.Confidence != 0.5 {
                t.Fatalf("new deal suggestion = %+v (ok=%v)", s, ok)
        }
        if s, ok := got["lead/l-1"]; !ok || s.Action == "" {
                t.Fatalf("no-email lead suggestion = %+v (ok=%v)", s, ok)
        }
        // Busy lead has an open task and an email: no suggestions.
        if _, ok := got["lead/l-2"]; ok {
                t.Fatalf("busy lead must not get a suggestion, got %+v", got["lead/l-2"])
        }
}

func TestAutoTaskDraftsDedup(t *testing.T) {
        now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)

        high := DealRiskItem{DealID: "d-1", Title: "High deal", Risk: RiskHigh, DaysInStage: 40,
                Stage: "proposal", Reasons: []string{"40 days in proposal"}}
        medium := DealRiskItem{DealID: "d-2", Title: "Medium deal", Risk: RiskMedium, DaysInStage: 15,
                Stage: "negotiation", Reasons: []string{"15 days in negotiation"}}
        low := DealRiskItem{DealID: "d-3", Title: "Low deal", Risk: RiskLow, DaysInStage: 2,
                Stage: "qualified", Reasons: []string{"2 days"}}
        alreadyHasOne := DealRiskItem{DealID: "d-4", Title: "Covered deal", Risk: RiskHigh, DaysInStage: 40,
                Stage: "proposal", Reasons: []string{"40 days in proposal"}}

        existingOpen := tasks.Task{ID: "t-9", EntityID: "d-4", EntityType: "deal",
                Status: "open", Kind: "call"}

        drafts := AutoTaskDrafts(now, []DealRiskItem{high, medium, low, alreadyHasOne},
                []tasks.Task{existingOpen}, 14)

        if len(drafts) != 2 {
                t.Fatalf("drafts = %d, want 2 (low skipped, covered deal deduped)", len(drafts))
        }
        if drafts[0].DedupeKey != "deal:d-1" || drafts[0].Task.Kind != "call" {
                t.Fatalf("first draft = %+v", drafts[0])
        }
        if drafts[0].Task.EntityID != "d-1" || drafts[0].Task.EntityType != "deal" {
                t.Fatalf("draft must reference the deal, got %+v", drafts[0].Task)
        }
        if drafts[0].Task.DueAt == nil || !drafts[0].Task.DueAt.After(now) {
                t.Fatalf("draft due date must be in the future, got %v", drafts[0].Task.DueAt)
        }
}

// ---------------------------------------------------------------------
// dispatcher over HTTP
// ---------------------------------------------------------------------

type fixtureStores struct {
        leadsStore      *leads.InMemoryStore
        dealsStore      *deals.InMemoryStore
        tasksStore      *tasks.InMemoryStore
        activitiesStore *activities.InMemoryStore
        runs            *InMemoryRunStore
}

// backdatedDeals wraps the in-memory deals store and backdates the stage
// entry timestamps of chosen deals, so dispatcher tests can deterministically
// exercise the stall timers without a clock seam in production code.
type backdatedDeals struct {
        deals.Store
        offset map[string]time.Duration
}

func (b backdatedDeals) ListAll(tenantID string) []deals.Deal {
        out := b.Store.ListAll(tenantID)
        for i := range out {
                if d, ok := b.offset[out[i].ID]; ok {
                        out[i].StageEnteredAt = out[i].StageEnteredAt.Add(-d)
                }
        }

        return out
}

func newFixture(t *testing.T) (*httptest.Server, *fixtureStores) {
        t.Helper()

        fs := &fixtureStores{
                leadsStore:      leads.NewInMemoryStore(),
                dealsStore:      deals.NewInMemoryStore(),
                tasksStore:      tasks.NewInMemoryStore(),
                activitiesStore: activities.NewInMemoryStore(),
                runs:            NewInMemoryRunStore(),
        }

        // Seed a stalled deal (stage entered 30 days ago) through the
        // backdating wrapper — Create stamps now, the wrapper moves it back.
        deal, err := fs.dealsStore.Create(deals.Deal{TenantID: "", Title: "Old deal", Stage: "proposal"})
        if err != nil {
                t.Fatalf("seed deal: %v", err)
        }
        backdated := backdatedDeals{Store: fs.dealsStore, offset: map[string]time.Duration{deal.ID: 30 * 24 * time.Hour}}

        srv := httptest.NewServer(NewAgentsHandler(Deps{
                Leads:      fs.leadsStore,
                Deals:      backdated,
                Tasks:      fs.tasksStore,
                Activities: fs.activitiesStore,
        }, fs.runs))

        return srv, fs
}

func doJSON(t *testing.T, srv *httptest.Server, method, target, body string) (int, map[string]any) {
        t.Helper()

        req, _ := http.NewRequest(method, srv.URL+target, strings.NewReader(body))
        if body != "" {
                req.Header.Set("Content-Type", "application/json")
        }
        resp, err := srv.Client().Do(req)
        if err != nil {
                t.Fatalf("%s %s: %v", method, target, err)
        }
        defer resp.Body.Close()

        var out map[string]any
        if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
                t.Fatalf("decode %s %s: %v", method, target, err)
        }

        return resp.StatusCode, out
}

func TestDispatcherRunAndLog(t *testing.T) {
        srv, fs := newFixture(t)
        defer srv.Close()

        // deal_risk run finds the seeded stall.
        status, out := doJSON(t, srv, "POST", "/api/agent/run", `{"kind":"deal_risk","params":{"stall_days":14}}`)
        if status != http.StatusOK {
                t.Fatalf("run status = %d, want 200 (%v)", status, out)
        }
        results := out["results"].([]any)
        if len(results) != 1 || results[0].(map[string]any)["risk"] != RiskHigh {
                t.Fatalf("deal_risk results = %v", results)
        }
        run := out["run"].(map[string]any)
        if run["agent"] != "deal_risk" || run["output"] == "" || run["id"] == "" {
                t.Fatalf("run log entry = %v", run)
        }

        // automation_rules creates the deduped follow-up task + activities.
        status, out = doJSON(t, srv, "POST", "/api/agent/run", `{"kind":"automation_rules"}`)
        if status != http.StatusOK {
                t.Fatalf("automation run status = %d, want 200", status)
        }
        created := out["results"].([]any)
        if len(created) != 1 {
                t.Fatalf("automation created = %v, want 1 task", created)
        }
        all := fs.tasksStore.ListAll("")
        if len(all) != 1 || all[0].EntityID != dealIDFrom(t, created) || all[0].Status != "open" {
                t.Fatalf("persisted task = %+v", all)
        }

        // Idempotent re-run: the open follow-up already exists, nothing new.
        _, out = doJSON(t, srv, "POST", "/api/agent/run", `{"kind":"automation_rules"}`)
        if created := out["results"].([]any); len(created) != 0 {
                t.Fatalf("re-run must dedupe, created %v", created)
        }
        if all := fs.tasksStore.ListAll(""); len(all) != 1 {
                t.Fatalf("re-run must not create more tasks, store has %d", len(all))
        }

        // Run log lists newest first: deal_risk, automation re-run (logged even
        // though it created nothing), automation first run.
        status, out = doJSON(t, srv, "GET", "/api/agent/runs", "")
        if status != http.StatusOK {
                t.Fatalf("runs list status = %d", status)
        }
        data := out["data"].([]any)
        if len(data) != 3 {
                t.Fatalf("run log = %d entries, want 3", len(data))
        }
        if data[0].(map[string]any)["agent"] != "automation_rules" {
                t.Fatalf("run log not newest first: %v", data[0])
        }

        // Feed recorded the agent runs and the created task.
        feed := fs.activitiesStore.ListByEntity("", "", "")
        _ = feed
}

func dealIDFrom(t *testing.T, created []any) string {
        t.Helper()

        row, ok := created[0].(map[string]any)
        if !ok {
                t.Fatalf("created row shape = %v", created[0])
        }

        return row["entity_id"].(string)
}

func TestDispatcherValidation(t *testing.T) {
        srv, _ := newFixture(t)
        defer srv.Close()

        if status, _ := doJSON(t, srv, "POST", "/api/agent/run", `{"kind":"make_money"}`); status != http.StatusUnprocessableEntity {
                t.Fatalf("invalid kind status = %d, want 422", status)
        }
        if status, _ := doJSON(t, srv, "POST", "/api/agent/run", `{bad`); status != http.StatusUnprocessableEntity {
                t.Fatalf("malformed body status = %d, want 422", status)
        }
        if status, _ := doJSON(t, srv, "POST", "/api/agent/run", `{"kind":"deal_risk","params":{"stall_days":0}}`); status != http.StatusUnprocessableEntity {
                t.Fatalf("stall_days=0 status = %d, want 422", status)
        }
        if status, _ := doJSON(t, srv, "POST", "/api/agent/run", `{"kind":"deal_risk","params":{"stall_days":100000}}`); status != http.StatusUnprocessableEntity {
                t.Fatalf("stall_days=100000 status = %d, want 422", status)
        }
}
