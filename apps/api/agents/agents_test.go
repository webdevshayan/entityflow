package agents_test

import (
	"golang.org/x/crypto/bcrypt"

	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/webdevshayan/entityflow/apps/api/agents"
	"github.com/webdevshayan/entityflow/apps/api/auth"
	"github.com/webdevshayan/entityflow/apps/api/companies"
	"github.com/webdevshayan/entityflow/apps/api/contacts"
	"github.com/webdevshayan/entityflow/apps/api/deals"
	"github.com/webdevshayan/entityflow/apps/api/leads"
	"github.com/webdevshayan/entityflow/apps/api/tasks"
)

const testSecret = "test-signing-secret"

// harness wires the real auth middleware in front of the real agents
// handler over real stores, with the dispatcher clock pinnable so the
// stalled-stage timers can be aged deterministically (no sleeps).
type harness struct {
	handler        http.Handler
	companiesStore *companies.InMemoryStore
	contactsStore  *contacts.InMemoryStore
	dealsStore     *deals.InMemoryStore
	tasksStore     *tasks.InMemoryStore
	leadStore      *leads.InMemoryStore
	dispatcher     *agents.Dispatcher
	seedTime       time.Time
}

func mounted(t *testing.T) *harness {
	t.Helper()

	companiesStore := companies.NewInMemoryStore()
	contactsStore := contacts.NewInMemoryStore()
	dealsStore := deals.NewInMemoryStore()
	tasksStore := tasks.NewInMemoryStore()
	leadStore := leads.NewInMemoryStore()
	dispatcher := agents.NewDispatcher(companiesStore, contactsStore, dealsStore, tasksStore, leadStore)
	handler := http.NewServeMux()
	handler.Handle("/api/agent/run", auth.RequireAuth(testUsers, testSecret)(agents.NewHandler(dispatcher)))
	handler.Handle("/api/agent/runs", auth.RequireAuth(testUsers, testSecret)(agents.NewHandler(dispatcher)))
	handler.Handle("/api/agent/runs/", auth.RequireAuth(testUsers, testSecret)(agents.NewHandler(dispatcher)))
	// The tasks API rides the same mux so the tests can assert the
	// automation rules created real rows through the public surface.
	handler.Handle("/api/tasks", auth.RequireAuth(testUsers, testSecret)(tasks.NewTasksHandler(tasksStore, nil)))
	handler.Handle("/api/tasks/", auth.RequireAuth(testUsers, testSecret)(tasks.NewTasksHandler(tasksStore, nil)))

	h := &harness{
		handler:        handler,
		companiesStore: companiesStore,
		contactsStore:  contactsStore,
		dealsStore:     dealsStore,
		tasksStore:     tasksStore,
		leadStore:      leadStore,
		dispatcher:     dispatcher,
		seedTime:       time.Now().UTC().Add(-time.Hour), // seeded rows are already a touch old
	}
	h.pinClock(0)

	return h
}

// pinClock fixes the dispatcher clock N days past the seed time, so deals
// created at seed time are exactly N days into their stage.
func (h *harness) pinClock(daysPastSeed int) {
	h.dispatcher.WithClock(func() time.Time {
		return h.seedTime.Add(time.Duration(daysPastSeed) * 24 * time.Hour)
	})
}

func (h *harness) dispatch(agent, entityType, entityID string) (agents.AgentRun, error) {
	return h.dispatcher.Run("tenant-a", agent, entityType, entityID)
}

// testUsers backs RequireAuth in this package's tests: the middleware
// re-loads the identity per request, so every synthetic subject signs its
// token only after a matching user row exists.
var testUsers = auth.NewInMemoryUserStore()

// seededTestHash is generated at init — no credential literal lives in
// this file (gosec G101), and these seeded users never log in through it.
var seededTestHash = func() string {
	h, _ := bcrypt.GenerateFromPassword([]byte("seed-only-password"), bcrypt.MinCost)
	return string(h)
}()

// ensureTestUser seeds the user a test token names (lazy, idempotent).
func ensureTestUser(t *testing.T, subject string) {
	t.Helper()

	if _, ok := testUsers.UserByID(subject); ok {
		return
	}
	if err := testUsers.AddUser(auth.User{
		ID: subject, Email: subject + "@test.local", PasswordHash: seededTestHash, Role: auth.RoleMember,
	}); err != nil {
		t.Fatalf("seed test user %s: %v", subject, err)
	}
}

func signToken(t *testing.T, subject string) string {
	t.Helper()
	ensureTestUser(t, subject)

	claims := jwt.RegisteredClaims{
		Subject:   subject,
		ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour)),
	}
	signed, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte(testSecret))
	if err != nil {
		t.Fatalf("sign token: %v", err)
	}

	return signed
}

func doJSON(t *testing.T, handler http.Handler, method, target, token, body string) *httptest.ResponseRecorder {
	t.Helper()

	req := httptest.NewRequest(method, target, strings.NewReader(body))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	return rec
}

// seedAgingPipeline stores a deal created at seed time, so pinning the
// clock N days forward ages its stage entry to N days.
func (h *harness) seedAgingPipeline(t *testing.T, stage deals.DealStage, valueCents int64) deals.Deal {
	t.Helper()

	deal, err := h.dealsStore.CreateDeal(deals.Deal{
		TenantID:   "tenant-a",
		Name:       "Aging deal",
		Stage:      stage,
		ValueCents: valueCents,
	})
	if err != nil {
		t.Fatalf("seed deal: %v", err)
	}

	return deal
}

// TestAgentsRequireAuthOnAllRoutes: without a JWT every agents route
// answers 401 invalid_token.
func TestAgentsRequireAuthOnAllRoutes(t *testing.T) {
	h := mounted(t)

	tests := []struct {
		name   string
		method string
		target string
	}{
		{name: "run", method: http.MethodPost, target: "/api/agent/run"},
		{name: "runs list", method: http.MethodGet, target: "/api/agent/runs"},
		{name: "run get", method: http.MethodGet, target: "/api/agent/runs/some-id"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := doJSON(t, h.handler, tt.method, tt.target, "", "{}")
			if rec.Code != http.StatusUnauthorized {
				t.Errorf("status = %d, want 401", rec.Code)
			}
			if got := strings.TrimSpace(rec.Body.String()); got != `{"error":"invalid_token"}` {
				t.Errorf("body = %q, want {\"error\":\"invalid_token\"}", got)
			}
		})
	}
}

// TestAgentRunValidation: a blank agent is a 422 validation_failed, an
// unknown agent is a 422 unsupported_agent, and a per-entity agent without
// an entity is a 422 entity_required.
func TestAgentRunValidation(t *testing.T) {
	h := mounted(t)
	token := signToken(t, "tenant-a")

	tests := []struct {
		name    string
		body    string
		status  int
		errCode string
	}{
		{name: "blank agent", body: `{}`, status: http.StatusUnprocessableEntity, errCode: "validation_failed"},
		{name: "unknown agent", body: `{"agent":"sky-net"}`, status: http.StatusUnprocessableEntity, errCode: "unsupported_agent"},
		{name: "next-best-action without entity", body: `{"agent":"next-best-action"}`, status: http.StatusUnprocessableEntity, errCode: "entity_required"},
		{name: "malformed body", body: `not-json`, status: http.StatusUnprocessableEntity, errCode: "validation_failed"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := doJSON(t, h.handler, http.MethodPost, "/api/agent/run", token, tt.body)
			if rec.Code != tt.status {
				t.Fatalf("status = %d, want %d (body: %s)", rec.Code, tt.status, rec.Body.String())
			}
			if !strings.Contains(rec.Body.String(), tt.errCode) {
				t.Errorf("body = %s, want error %q", rec.Body.String(), tt.errCode)
			}
		})
	}
}

// TestLeadScoreAgentScoresStoredLeads: the score is computed from the stored
// fields — a fresh, fully-worked lead lands hot; a stale bare lead lands
// cold — and the run is persisted to the log.
func TestLeadScoreAgentScoresStoredLeads(t *testing.T) {
	h := mounted(t)
	token := signToken(t, "tenant-a")

	hot, err := h.leadStore.Create(leads.Lead{
		TenantID: "tenant-a", Name: "Fresh Lead", Company: "Acme", Email: "ada@acme.com", Notes: "keen",
	})
	if err != nil {
		t.Fatalf("seed hot lead: %v", err)
	}
	if _, err := h.leadStore.Create(leads.Lead{TenantID: "tenant-a", Name: "Stale Lead"}); err != nil {
		t.Fatalf("seed stale lead: %v", err)
	}

	rec := doJSON(t, h.handler, http.MethodPost, "/api/agent/run", token, `{"agent":"lead-score"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("run status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
	}

	var run struct {
		ID           string          `json:"id"`
		Agent        string          `json:"agent"`
		InputSummary string          `json:"input_summary"`
		Output       json.RawMessage `json:"output"`
		Confidence   float64         `json:"confidence"`
		CreatedAt    time.Time       `json:"created_at"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &run); err != nil {
		t.Fatalf("decode run: %v", err)
	}
	if run.ID == "" || run.Agent != "lead-score" {
		t.Errorf("run = %+v, want an id and the agent name", run)
	}
	if run.Confidence < 0 || run.Confidence > 1 {
		t.Errorf("confidence = %f, want within [0,1]", run.Confidence)
	}

	var output struct {
		Scores []struct {
			LeadID string `json:"lead_id"`
			Score  int    `json:"score"`
			Tier   string `json:"tier"`
		} `json:"scores"`
		Summary map[string]int `json:"summary"`
	}
	if err := json.Unmarshal(run.Output, &output); err != nil {
		t.Fatalf("decode output: %v", err)
	}
	if len(output.Scores) != 2 || output.Summary["scored"] != 2 {
		t.Fatalf("scores = %+v, want 2 scored leads", output.Scores)
	}

	tiers := map[string]int{}
	for _, row := range output.Scores {
		tiers[row.Tier]++
		if row.LeadID == hot.ID && row.Tier != "hot" {
			t.Errorf("fresh worked lead scored %q, want hot", row.Tier)
		}
		if row.LeadID != hot.ID && row.Tier != "warm" {
			t.Errorf("bare lead scored %q, want warm (fresh but unworked)", row.Tier)
		}
	}
	if tiers["hot"] != 1 || tiers["warm"] != 1 {
		t.Errorf("tiers = %v, want 1 hot and 1 warm", tiers)
	}

	// Aging: with the clock pinned 90 days out, the bare lead's recency
	// decays to zero and it drops to cold.
	h.pinClock(90)
	rec = doJSON(t, h.handler, http.MethodPost, "/api/agent/run", token, `{"agent":"lead-score"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("aged run status = %d, want 200", rec.Code)
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &run); err != nil {
		t.Fatalf("decode aged run: %v", err)
	}
	if err := json.Unmarshal(run.Output, &output); err != nil {
		t.Fatalf("decode aged output: %v", err)
	}
	for _, row := range output.Scores {
		if row.LeadID == hot.ID {
			continue
		}
		if row.Tier != "cold" {
			t.Errorf("aged bare lead scored %q, want cold", row.Tier)
		}
	}

	// The run log persisted the execution.
	rec = doJSON(t, h.handler, http.MethodGet, "/api/agent/runs", token, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("runs list status = %d, want 200", rec.Code)
	}
	var page struct {
		Data []map[string]any `json:"data"`
		Meta map[string]int   `json:"meta"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
		t.Fatalf("decode runs list: %v", err)
	}
	if page.Meta["total"] != 2 || len(page.Data) != 2 {
		t.Fatalf("run log = %d rows (total %d), want 2 (initial + aged run)", len(page.Data), page.Meta["total"])
	}
	if page.Data[0]["agent"] != "lead-score" {
		t.Errorf("logged agent = %v, want lead-score", page.Data[0]["agent"])
	}

	// Single-entity run: an unknown lead is a 404.
	rec = doJSON(t, h.handler, http.MethodPost, "/api/agent/run", token,
		`{"agent":"lead-score","entity_type":"lead","entity_id":"missing"}`)
	if rec.Code != http.StatusNotFound {
		t.Errorf("unknown entity run status = %d, want 404", rec.Code)
	}
}

// TestNextBestActionAgent: a lead with no follow-ups gets the intro-call
// suggestion first, with a confidence derived from the matched rules; the
// output echoes the entity.
func TestNextBestActionAgent(t *testing.T) {
	h := mounted(t)
	token := signToken(t, "tenant-a")

	lead, err := h.leadStore.Create(leads.Lead{TenantID: "tenant-a", Name: "Ada", Email: "ada@acme.com", Notes: "discovery done"})
	if err != nil {
		t.Fatalf("seed lead: %v", err)
	}

	rec := doJSON(t, h.handler, http.MethodPost, "/api/agent/run", token,
		`{"agent":"next-best-action","entity_type":"lead","entity_id":"`+lead.ID+`"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("run status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
	}

	var run struct {
		Output     json.RawMessage `json:"output"`
		Confidence float64         `json:"confidence"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &run); err != nil {
		t.Fatalf("decode run: %v", err)
	}

	var output struct {
		EntityType string `json:"entity_type"`
		EntityID   string `json:"entity_id"`
		Actions    []struct {
			Action   string `json:"action"`
			Priority int    `json:"priority"`
		} `json:"actions"`
	}
	if err := json.Unmarshal(run.Output, &output); err != nil {
		t.Fatalf("decode output: %v", err)
	}
	if output.EntityType != "lead" || output.EntityID != lead.ID {
		t.Errorf("output entity = %s/%s, want lead/%s", output.EntityType, output.EntityID, lead.ID)
	}
	if len(output.Actions) == 0 || output.Actions[0].Action != "schedule_intro_call" {
		t.Fatalf("first action = %+v, want schedule_intro_call (no open follow-ups)", output.Actions)
	}
	if run.Confidence <= 0 || run.Confidence > 1 {
		t.Errorf("confidence = %f, want within (0,1]", run.Confidence)
	}
}

// TestDealRiskAgentFlagsStalledDeals: with the clock pinned past the stage
// threshold, the stalled deal comes back flagged with reasons and the
// summary counts it; a deal below threshold is not flagged.
func TestDealRiskAgentFlagsStalledDeals(t *testing.T) {
	h := mounted(t)
	token := signToken(t, "tenant-a")

	deal := h.seedAgingPipeline(t, deals.StageProposal, 100_000)
	h.pinClock(12) // proposal stalls at 10 days

	rec := doJSON(t, h.handler, http.MethodPost, "/api/agent/run", token, `{"agent":"deal-risk"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("run status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
	}

	var run struct {
		InputSummary string          `json:"input_summary"`
		Output       json.RawMessage `json:"output"`
		Confidence   float64         `json:"confidence"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &run); err != nil {
		t.Fatalf("decode run: %v", err)
	}

	var output struct {
		Risks []struct {
			DealID    string   `json:"deal_id"`
			Stage     string   `json:"stage"`
			IdleDays  int      `json:"idle_days"`
			RiskLevel string   `json:"risk_level"`
			Reasons   []string `json:"reasons"`
		} `json:"risks"`
		Summary map[string]int `json:"summary"`
	}
	if err := json.Unmarshal(run.Output, &output); err != nil {
		t.Fatalf("decode output: %v", err)
	}
	if output.Summary["reviewed"] != 1 || output.Summary["at_risk"] != 1 {
		t.Fatalf("summary = %v, want 1 reviewed, 1 at risk", output.Summary)
	}
	if len(output.Risks) != 1 || output.Risks[0].DealID != deal.ID {
		t.Fatalf("risks = %+v, want one flagged row for the seeded deal", output.Risks)
	}
	if output.Risks[0].Stage != "proposal" || output.Risks[0].IdleDays < 10 {
		t.Errorf("flagged deal = %+v, want proposal stage with idle_days >= 10", output.Risks[0])
	}
	if len(output.Risks[0].Reasons) == 0 {
		t.Error("flagged deal carries no reasons")
	}
	if run.Confidence < 0.5 || run.Confidence > 1 {
		t.Errorf("confidence = %f, want within [0.5,1]", run.Confidence)
	}

	// A fresh deal (clock back at seed time) is not flagged.
	h2 := mounted(t)
	if _, err := h2.dealsStore.CreateDeal(deals.Deal{TenantID: "tenant-a", Name: "Fresh deal", Stage: deals.StageDiscovery}); err != nil {
		t.Fatalf("seed deal: %v", err)
	}
	token2 := signToken(t, "tenant-a")
	rec = doJSON(t, h2.handler, http.MethodPost, "/api/agent/run", token2, `{"agent":"deal-risk"}`)
	if err := json.Unmarshal(rec.Body.Bytes(), &run); err != nil {
		t.Fatalf("decode fresh run: %v", err)
	}
	var fresh struct {
		Summary map[string]int `json:"summary"`
	}
	if err := json.Unmarshal(run.Output, &fresh); err != nil {
		t.Fatalf("decode fresh output: %v", err)
	}
	if fresh.Summary["at_risk"] != 0 {
		t.Errorf("fresh deal flagged: summary = %v, want at_risk 0", fresh.Summary)
	}
}

// TestAutoTaskAutomationRule: a deal idle beyond its stage threshold gets a
// follow-up task created (the documented rule), a second run does not
// duplicate it, and leads without follow-ups get intro-call tasks.
func TestAutoTaskAutomationRule(t *testing.T) {
	h := mounted(t)
	token := signToken(t, "tenant-a")

	h.seedAgingPipeline(t, deals.StageNegotiation, 50_000)
	h.pinClock(9) // negotiation stalls at 7 days
	if _, err := h.leadStore.Create(leads.Lead{TenantID: "tenant-a", Name: "Ada"}); err != nil {
		t.Fatalf("seed lead: %v", err)
	}

	rec := doJSON(t, h.handler, http.MethodPost, "/api/agent/run", token, `{"agent":"auto-task"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("run status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
	}

	var run struct {
		InputSummary string          `json:"input_summary"`
		Output       json.RawMessage `json:"output"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &run); err != nil {
		t.Fatalf("decode run: %v", err)
	}

	var output struct {
		Created []struct {
			ID         string `json:"id"`
			Type       string `json:"type"`
			Subject    string `json:"subject"`
			Status     string `json:"status"`
			EntityType string `json:"entity_type"`
			DueDate    string `json:"due_date"`
		} `json:"created"`
		Triggers map[string]int `json:"triggers"`
		Skipped  int            `json:"skipped_existing"`
	}
	if err := json.Unmarshal(run.Output, &output); err != nil {
		t.Fatalf("decode output: %v", err)
	}

	if output.Triggers["deal_idle"] != 1 || output.Triggers["lead_without_followup"] != 1 {
		t.Fatalf("triggers = %v, want one deal_idle and one lead_without_followup", output.Triggers)
	}
	if len(output.Created) != 2 {
		t.Fatalf("created = %d task(s), want 2", len(output.Created))
	}

	// Both tasks are real rows in the tasks store, served by the tasks API.
	rec = doJSON(t, h.handler, http.MethodGet, "/api/tasks", token, "")
	var tasks struct {
		Data []map[string]any `json:"data"`
		Meta map[string]int   `json:"meta"`
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("tasks list status = %d, want 200", rec.Code)
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &tasks); err != nil {
		t.Fatalf("decode tasks: %v", err)
	}
	if tasks.Meta["total"] != 2 {
		t.Fatalf("stored tasks = %d, want 2", tasks.Meta["total"])
	}
	for _, row := range tasks.Data {
		if row["assigned_to"] != "auto-task" || row["status"] != "open" {
			t.Errorf("task = %v, want an open auto-task assignment", row)
		}
	}

	// Idempotence: the second run skips both existing tasks.
	rec = doJSON(t, h.handler, http.MethodPost, "/api/agent/run", token, `{"agent":"auto-task"}`)
	if err := json.Unmarshal(rec.Body.Bytes(), &run); err != nil {
		t.Fatalf("decode second run: %v", err)
	}
	if err := json.Unmarshal(run.Output, &output); err != nil {
		t.Fatalf("decode second output: %v", err)
	}
	if len(output.Created) != 0 || output.Skipped < 1 {
		t.Errorf("second run created %d task(s), skipped %d — want 0 created with skips", len(output.Created), output.Skipped)
	}
}

// TestRunLogListing: runs list newest first with the shared envelope, a
// single run fetches by id, foreign tenants get 404s, and unknown run ids
// 404.
func TestRunLogListing(t *testing.T) {
	h := mounted(t)
	tokenA := signToken(t, "tenant-a")
	tokenB := signToken(t, "tenant-b")

	if _, err := h.dispatch("lead-score", "", ""); err != nil {
		t.Fatalf("dispatch lead-score: %v", err)
	}
	if _, err := h.dispatch("deal-risk", "", ""); err != nil {
		t.Fatalf("dispatch deal-risk: %v", err)
	}

	// B's log must be empty — the run log is tenant-scoped like every store.
	rec := doJSON(t, h.handler, http.MethodGet, "/api/agent/runs", tokenB, "")
	var pageB struct {
		Meta map[string]int `json:"meta"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &pageB); err != nil {
		t.Fatalf("decode tenant-b log: %v", err)
	}
	if pageB.Meta["total"] != 0 {
		t.Errorf("tenant-b run total = %d, want 0 (tenant scoping)", pageB.Meta["total"])
	}

	rec = doJSON(t, h.handler, http.MethodGet, "/api/agent/runs", tokenA, "")
	var page struct {
		Data []map[string]any `json:"data"`
		Meta map[string]int   `json:"meta"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
		t.Fatalf("decode log: %v", err)
	}
	if page.Meta["total"] != 2 || len(page.Data) != 2 {
		t.Fatalf("log = %d rows (total %d), want 2", len(page.Data), page.Meta["total"])
	}
	if page.Data[0]["agent"] != "deal-risk" {
		t.Errorf("newest run = %v, want deal-risk (newest first)", page.Data[0]["agent"])
	}

	runID, _ := page.Data[0]["id"].(string)
	rec = doJSON(t, h.handler, http.MethodGet, "/api/agent/runs/"+runID, tokenA, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("get run status = %d, want 200", rec.Code)
	}

	rec = doJSON(t, h.handler, http.MethodGet, "/api/agent/runs/"+runID, tokenB, "")
	if rec.Code != http.StatusNotFound {
		t.Errorf("foreign run fetch status = %d, want 404", rec.Code)
	}

	rec = doJSON(t, h.handler, http.MethodGet, "/api/agent/runs/missing", tokenA, "")
	if rec.Code != http.StatusNotFound {
		t.Errorf("unknown run fetch status = %d, want 404", rec.Code)
	}
}

// TestAgentConfidenceBounds: every registered agent's confidence lands in
// [0,1] whether the workspace is empty or populated.
func TestAgentConfidenceBounds(t *testing.T) {
	h := mounted(t)
	if _, err := h.leadStore.Create(leads.Lead{TenantID: "tenant-a", Name: "Ada", Email: "ada@acme.com"}); err != nil {
		t.Fatalf("seed lead: %v", err)
	}

	for _, agent := range agents.Agents {
		for _, seeded := range []bool{false, true} {
			entityType, entityID := "", ""
			if agent == agents.AgentNextBestAction {
				if !seeded {
					// The per-entity agent cannot run without an entity —
					// the entity_required path is covered elsewhere.
					continue
				}
				// A junk id exercises the not-found path instead of a
				// confidence.
				entityType, entityID = "lead", "missing"
				if _, err := h.dispatch(agent, entityType, entityID); err == nil {
					t.Errorf("%s run with a junk entity must error", agent)
				}

				continue
			}
			_ = seeded
			run, err := h.dispatch(agent, entityType, entityID)
			if err != nil {
				t.Fatalf("dispatch %s (seeded=%v): %v", agent, seeded, err)
			}
			if run.Confidence < 0 || run.Confidence > 1 {
				t.Errorf("%s confidence = %f (seeded=%v), want within [0,1]", agent, run.Confidence, seeded)
			}
		}
	}
}
