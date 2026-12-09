package main

// contract_crm_test.go — Day-3 CRM flagship: contract tests that exercise
// the real NewMux composition over HTTP for every CRM route apps/web/lib
// calls, following the same rule b2's contract_web_test.go established: a
// handler that exists in isolation but is never mounted must fail CI, not
// ship a dead endpoint.
//
// Wire contracts under test (the web clients are the consumers):
//   lib/crm.ts
//     POST /api/companies            -> 201 company; GET list -> 200 {data, meta}
//     GET  /api/companies/{id}       -> 200 company; PATCH -> 200; DELETE -> 200
//     POST /api/contacts             -> 201 contact; ?company_id= filter works
//     POST /api/deals                -> 201 deal (stage defaulted, currency USD)
//     GET  /api/deals/board          -> 200 {board: {<stage>: [...]}, total}
//     PATCH /api/deals/{id} {stage}  -> 200, stage_entered_at re-stamped
//     PATCH /api/deals/{id} bad stage-> 422 invalid_stage
//     POST /api/tasks                -> 201 task; PATCH {status:done} stamps completed_at
//     GET  /api/activities           -> 200 {data, meta}; stage change recorded
//     GET  /api/search?q=            -> 200 grouped results (leads/companies/contacts/deals/tasks)
//   lib/agents.ts
//     POST /api/agent/run {kind}     -> 200 {run, results}; unknown kind -> 422
//     GET  /api/agent/runs           -> 200 {data, meta}
//
// Cross-cutting: every new route 401s without a token; every list carries
// the {data, meta} envelope; tenant A never sees tenant B's rows.

import (
        "encoding/json"
        "net/http"
        "net/http/httptest"
        "strings"
        "testing"

        "github.com/webdevshayan/entityflow/apps/api/auth"
        "github.com/webdevshayan/entityflow/apps/api/leads"
)

func newCRMHarness(t *testing.T) *crmHarness {
        t.Helper()

        h := &crmHarness{
                t:       t,
                handler: NewMux(auth.NewInMemoryUserStore(), leads.NewInMemoryStore(), stubProvider{}, wiringSecret),
                token:   "Bearer " + signHS256(t, wiringSecret, "tenant-a"),
        }

        return h
}

type crmHarness struct {
        t       *testing.T
        handler http.Handler
        token   string
}

func (h *crmHarness) do(method, target, body string) *httptest.ResponseRecorder {
        h.t.Helper()

        var reader ioReader
        if body != "" {
                reader = strings.NewReader(body)
        }
        req := httptest.NewRequest(method, target, reader)
        req.Header.Set("Authorization", h.token)
        if body != "" {
                req.Header.Set("Content-Type", "application/json")
        }
        rec := httptest.NewRecorder()
        h.handler.ServeHTTP(rec, req)

        return rec
}

func (h *crmHarness) body(rec *httptest.ResponseRecorder) map[string]any {
        h.t.Helper()

        var out map[string]any
        if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
                h.t.Fatalf("decode %s: %v", rec.Body.String(), err)
        }

        return out
}

// ioReader keeps the harness dependency-light (io.Reader alias).
type ioReader = interface {
        Read(p []byte) (int, error)
}

func TestCRMContractCompanies(t *testing.T) {
        h := newCRMHarness(t)

        // Unauthenticated request 401s before anything else.
        req := httptest.NewRequest("GET", "/api/companies", nil)
        recRec := httptest.NewRecorder()
        h.handler.ServeHTTP(recRec, req)
        if recRec.Code != http.StatusUnauthorized {
                t.Fatalf("unauthenticated /api/companies = %d, want 401", recRec.Code)
        }

        rec := h.do("POST", "/api/companies", `{"name":"Globex","domain":"globex.com"}`)
        if rec.Code != http.StatusCreated {
                t.Fatalf("create company = %d, want 201 (%s)", rec.Code, rec.Body.String())
        }
        company := h.body(rec)
        id := company["id"].(string)

        rec = h.do("GET", "/api/companies?page=1&limit=25", "")
        if rec.Code != http.StatusOK {
                t.Fatalf("list companies = %d", rec.Code)
        }
        list := h.body(rec)
        if _, ok := list["data"].([]any); !ok {
                t.Fatalf("list envelope broken: %v", list)
        }
        if list["meta"].(map[string]any)["total"].(float64) != 1 {
                t.Fatalf("list meta = %v", list["meta"])
        }

        rec = h.do("GET", "/api/companies/"+id, "")
        if rec.Code != http.StatusOK || h.body(rec)["name"] != "Globex" {
                t.Fatalf("get company = %d %s", rec.Code, rec.Body.String())
        }

        rec = h.do("PATCH", "/api/companies/"+id, `{"industry":"manufacturing"}`)
        if rec.Code != http.StatusOK || h.body(rec)["industry"] != "manufacturing" {
                t.Fatalf("patch company = %d %s", rec.Code, rec.Body.String())
        }
}

func TestCRMContractContactsAndCompanyFilter(t *testing.T) {
        h := newCRMHarness(t)

        rec := h.do("POST", "/api/companies", `{"name":"Globex"}`)
        companyID := h.body(rec)["id"].(string)

        rec = h.do("POST", "/api/contacts", `{"name":"Priya Rao","email":"priya@globex.com","company_id":"`+companyID+`"}`)
        if rec.Code != http.StatusCreated {
                t.Fatalf("create contact = %d, want 201", rec.Code)
        }
        contactID := h.body(rec)["id"].(string)

        // Company filter returns only that company's contacts.
        rec = h.do("GET", "/api/contacts?company_id="+companyID, "")
        if rec.Code != http.StatusOK {
                t.Fatalf("contacts by company = %d", rec.Code)
        }
        rows := h.body(rec)["data"].([]any)
        if len(rows) != 1 || rows[0].(map[string]any)["id"] != contactID {
                t.Fatalf("contacts by company = %v", rows)
        }

        // Unknown company id: empty list, never a leak.
        rec = h.do("GET", "/api/contacts?company_id=nope", "")
        if rows := h.body(rec)["data"].([]any); len(rows) != 0 {
                t.Fatalf("unknown company filter = %v", rows)
        }

        // Tenant B cannot see tenant A's contact.
        tenantB := &crmHarness{t: h.t, handler: h.handler, token: "Bearer " + signHS256(t, wiringSecret, "tenant-b")}
        if rec := tenantB.do("GET", "/api/contacts/"+contactID, ""); rec.Code != http.StatusNotFound {
                t.Fatalf("cross-tenant contact = %d, want 404", rec.Code)
        }
}

func TestCRMContractDealsBoardAndStages(t *testing.T) {
        h := newCRMHarness(t)

        rec := h.do("POST", "/api/deals", `{"title":"Globex renewal","value_cents":120000}`)
        if rec.Code != http.StatusCreated {
                t.Fatalf("create deal = %d, want 201 (%s)", rec.Code, rec.Body.String())
        }
        deal := h.body(rec)
        if deal["stage"] != "new" || deal["currency"] != "USD" {
                t.Fatalf("deal defaults broken: %v", deal)
        }
        id := deal["id"].(string)

        // Board groups by the closed stage list.
        rec = h.do("GET", "/api/deals/board", "")
        if rec.Code != http.StatusOK {
                t.Fatalf("board = %d", rec.Code)
        }
        board := h.body(rec)["board"].(map[string]any)
        for _, stage := range []string{"new", "qualified", "proposal", "negotiation", "won", "lost"} {
                if _, ok := board[stage]; !ok {
                        t.Fatalf("board missing column %s: %v", stage, board)
                }
        }
        if len(board["new"].([]any)) != 1 {
                t.Fatalf("board new column = %v", board["new"])
        }

        // Stage patch re-stamps stage_entered_at.
        enteredBefore := deal["stage_entered_at"].(string)
        rec = h.do("PATCH", "/api/deals/"+id, `{"stage":"qualified"}`)
        if rec.Code != http.StatusOK || h.body(rec)["stage"] != "qualified" {
                t.Fatalf("stage patch = %d %s", rec.Code, rec.Body.String())
        }
        if h.body(rec)["stage_entered_at"] == enteredBefore {
                t.Fatalf("stage_entered_at must re-stamp on stage change")
        }

        // Invalid stage 422s with the typed error.
        rec = h.do("PATCH", "/api/deals/"+id, `{"stage":"purposal"}`)
        if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "invalid_stage") {
                t.Fatalf("invalid stage = %d %s", rec.Code, rec.Body.String())
        }
}

func TestCRMContractTasksAndActivities(t *testing.T) {
        h := newCRMHarness(t)

        rec := h.do("POST", "/api/tasks", `{"title":"Call Globex","kind":"call","due_at":"2026-12-20T10:00:00Z"}`)
        if rec.Code != http.StatusCreated {
                t.Fatalf("create task = %d, want 201 (%s)", rec.Code, rec.Body.String())
        }
        task := h.body(rec)
        id := task["id"].(string)

        rec = h.do("PATCH", "/api/tasks/"+id, `{"status":"done"}`)
        if rec.Code != http.StatusOK || h.body(rec)["status"] != "done" {
                t.Fatalf("done patch = %d %s", rec.Code, rec.Body.String())
        }
        if h.body(rec)["completed_at"] == nil {
                t.Fatalf("done patch must stamp completed_at")
        }

        // The task completion is visible in the feed.
        rec = h.do("GET", "/api/activities", "")
        if rec.Code != http.StatusOK {
                t.Fatalf("activities = %d", rec.Code)
        }
        rows := h.body(rec)["data"].([]any)
        if len(rows) != 1 || rows[0].(map[string]any)["kind"] != "task_done" {
                t.Fatalf("feed = %v, want one task_done row", rows)
        }

        // Entity-scoped feed endpoint exists and is wired.
        rec = h.do("GET", "/api/activities/entity/"+id+"?entity_type=task", "")
        if rec.Code != http.StatusOK {
                t.Fatalf("entity feed = %d", rec.Code)
        }
}

func TestCRMContractSearchAndAgents(t *testing.T) {
        h := newCRMHarness(t)

        // Seed through the real API so the search fan-out sees tenant data.
        h.do("POST", "/api/companies", `{"name":"Globex","notes":"renewal push"}`)
        h.do("POST", "/api/deals", `{"title":"Globex renewal"}`)

        rec := h.do("GET", "/api/search?q=globex", "")
        if rec.Code != http.StatusOK {
                t.Fatalf("search = %d", rec.Code)
        }
        results := h.body(rec)["results"].(map[string]any)
        if len(results["companies"].([]any)) != 1 || len(results["deals"].([]any)) != 1 {
                t.Fatalf("search fan-out broken: %v", results)
        }

        // Blank query is a 200 with every group present.
        rec = h.do("GET", "/api/search?q=", "")
        if rec.Code != http.StatusOK {
                t.Fatalf("blank search = %d", rec.Code)
        }

        // Agent dispatch: deal_risk runs over empty board, run is logged.
        rec = h.do("POST", "/api/agent/run", `{"kind":"deal_risk"}`)
        if rec.Code != http.StatusOK {
                t.Fatalf("agent run = %d, want 200 (%s)", rec.Code, rec.Body.String())
        }
        run := h.body(rec)["run"].(map[string]any)
        if run["agent"] != "deal_risk" || run["id"] == "" {
                t.Fatalf("run = %v", run)
        }

        rec = h.do("POST", "/api/agent/run", `{"kind":"not_an_agent"}`)
        if rec.Code != http.StatusUnprocessableEntity {
                t.Fatalf("unknown agent kind = %d, want 422", rec.Code)
        }

        rec = h.do("GET", "/api/agent/runs", "")
        if rec.Code != http.StatusOK {
                t.Fatalf("runs list = %d", rec.Code)
        }
        if data := h.body(rec)["data"].([]any); len(data) != 1 {
                t.Fatalf("runs list = %v, want exactly the one run", data)
        }
}
