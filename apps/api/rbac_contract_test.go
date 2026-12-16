package main

// Contract suite for the owner-ordered auth expansion (Shayan, 2026-12-09
// chat: "fix the auth, create register and login, use auth features like
// roles, permissions, team members") and issue #64 hardening. Every test
// drives the fully-wired NewMux — the same surface the web app calls.

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/webdevshayan/entityflow/apps/api/agents"
	"github.com/webdevshayan/entityflow/apps/api/audit"
	"github.com/webdevshayan/entityflow/apps/api/auth"
	"github.com/webdevshayan/entityflow/apps/api/companies"
	"github.com/webdevshayan/entityflow/apps/api/contacts"
	"github.com/webdevshayan/entityflow/apps/api/deals"
	"github.com/webdevshayan/entityflow/apps/api/leads"
	"github.com/webdevshayan/entityflow/apps/api/tasks"
	"github.com/webdevshayan/entityflow/apps/api/teams"
)

const contractPassword = "correct horse battery"

// rbacHarness is the fully-wired mux plus the stores a test may want to
// inspect or seed directly.
type rbacHarness struct {
	t       *testing.T
	handler http.Handler
	users   auth.UserStore
	teams   teams.Store
	audit   audit.Store
}

func newRBACHarness(t *testing.T) *rbacHarness {
	t.Helper()

	users := auth.NewInMemoryUserStore()
	teamsStore := teams.NewInMemoryStore()
	auditStore := audit.NewInMemoryStore()

	h := &rbacHarness{
		t:       t,
		handler: NewMux(users, leads.NewInMemoryStore(), companies.NewInMemoryStore(), contacts.NewInMemoryStore(), deals.NewInMemoryStore(), tasks.NewInMemoryStore(), teamsStore, auditStore, stubProvider{}, wiringSecret),
		users:   users,
		teams:   teamsStore,
		audit:   auditStore,
	}

	return h
}

// signup seeds a user directly into the store and logs in through the mux,
// returning the persisted user and the Bearer header value.
func (h *rbacHarness) signup(email string) (auth.User, string) {
	h.t.Helper()

	hash, err := bcrypt.GenerateFromPassword([]byte(contractPassword), 10)
	if err != nil {
		h.t.Fatalf("hash password: %v", err)
	}
	user, err := h.users.CreateUser(email, string(hash))
	if err != nil {
		h.t.Fatalf("create user %s: %v", email, err)
	}

	rec := h.do(http.MethodPost, "/api/auth/login", loginBody(email, contractPassword), "")
	if rec.Code != http.StatusOK {
		h.t.Fatalf("login %s: status = %d, body = %s", email, rec.Code, rec.Body.String())
	}

	var body struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || body.Token == "" {
		h.t.Fatalf("login %s: no token in response: %s", email, rec.Body.String())
	}

	return user, "Bearer " + body.Token
}

func (h *rbacHarness) do(method, target, body, token string) *httptest.ResponseRecorder {
	h.t.Helper()

	var reader *strings.Reader
	if body != "" {
		reader = strings.NewReader(body)
	} else {
		reader = strings.NewReader("")
	}
	req := httptest.NewRequest(method, target, reader)
	if token != "" {
		req.Header.Set("Authorization", token)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	// The BYOK LLM proxy routes (chat, resolve) require the user's key per
	// request; every other route ignores the header entirely.
	req.Header.Set("X-LLM-API-Key", "sk-b1-contract-test-key")
	rec := httptest.NewRecorder()
	h.handler.ServeHTTP(rec, req)

	return rec
}

func decode[T any](t *testing.T, rec *httptest.ResponseRecorder) T {
	t.Helper()

	var out T
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode status %d: %v — body: %s", rec.Code, err, rec.Body.String())
	}

	return out
}

// --- Identity: GET /api/auth/me ------------------------------------------

func TestMeEndpointReturnsFreshIdentity(t *testing.T) {
	h := newRBACHarness(t)
	user, token := h.signup("ada@example.com")

	rec := h.do(http.MethodGet, "/api/auth/me", "", token)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
	}

	body := decode[struct {
		ID    string `json:"id"`
		Email string `json:"email"`
		Role  string `json:"role"`
	}](t, rec)
	if body.ID != user.ID || body.Email != "ada@example.com" {
		t.Fatalf("me = %+v, want id %s / email ada@example.com", body, user.ID)
	}
	if body.Role == "" {
		t.Fatal("me.role is empty — roles must always be present")
	}
}

func TestMeEndpointRejectsMissingOrUnknownToken(t *testing.T) {
	h := newRBACHarness(t)

	if rec := h.do(http.MethodGet, "/api/auth/me", "", ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("no token: status = %d, want 401", rec.Code)
	}

	// A syntactically valid token for a user that does not exist must not
	// pass: the middleware re-loads the identity per request (JWT lifecycle:
	// deleted users die immediately, claims cannot resurrect them).
	ghost := "Bearer " + signHS256(t, wiringSecret, "ghost-user")
	if rec := h.do(http.MethodGet, "/api/auth/me", "", ghost); rec.Code != http.StatusUnauthorized {
		t.Fatalf("ghost subject: status = %d, want 401", rec.Code)
	}
}

// --- Roles: the first registered user owns the instance -------------------

func TestFirstUserIsOwnerSubsequentUsersAreMembers(t *testing.T) {
	h := newRBACHarness(t)
	first, _ := h.signup("founder@example.com")
	second, _ := h.signup("joiner@example.com")

	if first.Role != auth.RoleOwner {
		t.Fatalf("first user role = %q, want %q", first.Role, auth.RoleOwner)
	}
	if second.Role != auth.RoleMember {
		t.Fatalf("second user role = %q, want %q", second.Role, auth.RoleMember)
	}
}

func TestGlobalViewerBlockedFromMutationsAllowedReads(t *testing.T) {
	h := newRBACHarness(t)

	// Test/ops seam: seed a global viewer without registering through the
	// public API (registration cannot mint viewers by design).
	hash, err := bcrypt.GenerateFromPassword([]byte(contractPassword), 10)
	if err != nil {
		t.Fatalf("hash: %v", err)
	}
	viewer := auth.User{ID: "viewer-1", Email: "viewer@example.com", PasswordHash: string(hash), Role: auth.RoleViewer}
	seeder, ok := h.users.(interface{ AddUser(auth.User) error })
	if !ok {
		t.Fatal("user store does not expose the AddUser test seam")
	}
	if err := seeder.AddUser(viewer); err != nil {
		t.Fatalf("seed viewer: %v", err)
	}

	rec := h.do(http.MethodPost, "/api/auth/login", loginBody("viewer@example.com", contractPassword), "")
	token := "Bearer " + decode[struct {
		Token string `json:"token"`
	}](t, rec).Token

	if rec := h.do(http.MethodGet, "/api/leads", "", token); rec.Code != http.StatusOK {
		t.Fatalf("viewer read: status = %d, want 200", rec.Code)
	}
	if rec := h.do(http.MethodPost, "/api/leads", `{"name":"nope"}`, token); rec.Code != http.StatusForbidden {
		t.Fatalf("viewer write: status = %d, want 403 forbidden", rec.Code)
	}
	if rec := h.do(http.MethodPost, "/api/leads", `{"name":"nope"}`, token); !strings.Contains(rec.Body.String(), "forbidden") {
		t.Fatalf("viewer write body = %s, want forbidden error", rec.Body.String())
	}
}

// --- Teams: members, roles, permissions -----------------------------------

func TestTeamCreateListsMembersAndRoleWalls(t *testing.T) {
	h := newRBACHarness(t)
	_, ownerToken := h.signup("owner@example.com")
	memberUser, memberToken := h.signup("member@example.com")
	strangerUser, strangerToken := h.signup("stranger@example.com")

	// Create: the creator becomes the team owner.
	rec := h.do(http.MethodPost, "/api/teams", `{"name":"Revenue Team"}`, ownerToken)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create team: status = %d, body = %s", rec.Code, rec.Body.String())
	}
	team := decode[struct {
		ID        string `json:"id"`
		Name      string `json:"name"`
		CreatedBy string `json:"created_by"`
	}](t, rec)
	if team.ID == "" || team.Name != "Revenue Team" {
		t.Fatalf("team payload = %+v", team)
	}

	// Owner sees the team with their role.
	rec = h.do(http.MethodGet, "/api/teams", "", ownerToken)
	if rec.Code != http.StatusOK {
		t.Fatalf("list teams: status = %d", rec.Code)
	}
	list := decode[struct {
		Data []struct {
			TeamID string `json:"team_id"`
			Role   string `json:"role"`
		} `json:"data"`
	}](t, rec)
	if len(list.Data) != 1 || list.Data[0].TeamID != team.ID || list.Data[0].Role != auth.RoleOwner {
		t.Fatalf("owner team list = %+v", list.Data)
	}

	// Stranger (non-member) gets the same answer as a missing team: 404.
	if rec := h.do(http.MethodGet, "/api/teams/"+team.ID, "", strangerToken); rec.Code != http.StatusNotFound {
		t.Fatalf("stranger team get: status = %d, want 404", rec.Code)
	}

	// Invite a member: admin/owner only.
	rec = h.do(http.MethodPost, "/api/teams/"+team.ID+"/members", `{"email":"member@example.com","role":"member"}`, ownerToken)
	if rec.Code != http.StatusCreated {
		t.Fatalf("invite member: status = %d, body = %s", rec.Code, rec.Body.String())
	}

	// Inviting the same member again is a 409.
	if rec := h.do(http.MethodPost, "/api/teams/"+team.ID+"/members", `{"email":"member@example.com","role":"member"}`, ownerToken); rec.Code != http.StatusConflict {
		t.Fatalf("duplicate invite: status = %d, want 409", rec.Code)
	}

	// Inviting an unregistered email: 404 user_not_found.
	if rec := h.do(http.MethodPost, "/api/teams/"+team.ID+"/members", `{"email":"nobody@example.com","role":"member"}`, ownerToken); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown invite: status = %d, want 404", rec.Code)
	}

	// The member can read the team and its members but cannot manage them.
	if rec := h.do(http.MethodGet, "/api/teams/"+team.ID+"/members", "", memberToken); rec.Code != http.StatusOK {
		t.Fatalf("member reads members: status = %d", rec.Code)
	}
	if rec := h.do(http.MethodPost, "/api/teams/"+team.ID+"/members", `{"email":"stranger@example.com","role":"viewer"}`, memberToken); rec.Code != http.StatusForbidden {
		t.Fatalf("member invite: status = %d, want 403", rec.Code)
	}
	if rec := h.do(http.MethodPatch, "/api/teams/"+team.ID+"/members/"+memberUser.ID, `{"role":"viewer"}`, memberToken); rec.Code != http.StatusForbidden {
		t.Fatalf("member self-promote: status = %d, want 403", rec.Code)
	}
	if rec := h.do(http.MethodDelete, "/api/teams/"+team.ID, "", memberToken); rec.Code != http.StatusForbidden {
		t.Fatalf("member delete team: status = %d, want 403 (owner only)", rec.Code)
	}

	// Admin promotion is owner-only.
	rec = h.do(http.MethodPatch, "/api/teams/"+team.ID+"/members/"+memberUser.ID, `{"role":"admin"}`, ownerToken)
	if rec.Code != http.StatusOK {
		t.Fatalf("promote to admin: status = %d, body = %s", rec.Code, rec.Body.String())
	}

	// Now the admin may invite viewers, but may not grant admin (owner-only)
	// and may not touch the owner.
	if rec := h.do(http.MethodPost, "/api/teams/"+team.ID+"/members", `{"email":"stranger@example.com","role":"viewer"}`, memberToken); rec.Code != http.StatusCreated {
		t.Fatalf("admin invite viewer: status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if rec := h.do(http.MethodPost, "/api/teams/"+team.ID+"/members", `{"email":"stranger@example.com","role":"admin"}`, memberToken); rec.Code != http.StatusForbidden {
		t.Fatalf("admin grants admin: status = %d, want 403 (owner only)", rec.Code)
	}

	ownerUser := decode[struct {
		Data []struct {
			UserID string `json:"user_id"`
			Role   string `json:"role"`
		} `json:"data"`
	}](t, h.do(http.MethodGet, "/api/teams/"+team.ID+"/members", "", ownerToken))
	var ownerID string
	for _, m := range ownerUser.Data {
		if m.Role == auth.RoleOwner {
			ownerID = m.UserID
		}
	}
	if ownerID == "" {
		t.Fatal("no owner in member list")
	}
	if rec := h.do(http.MethodPatch, "/api/teams/"+team.ID+"/members/"+ownerID, `{"role":"viewer"}`, memberToken); rec.Code != http.StatusForbidden {
		t.Fatalf("admin demotes owner: status = %d, want 403", rec.Code)
	}
	if rec := h.do(http.MethodDelete, "/api/teams/"+team.ID+"/members/"+ownerID, "", memberToken); rec.Code != http.StatusForbidden {
		t.Fatalf("admin removes owner: status = %d, want 403", rec.Code)
	}

	// Viewer can read but not write resources.
	_, viewerToken := h.signup("joiner2@example.com")
	if rec := h.do(http.MethodPost, "/api/teams/"+team.ID+"/members", `{"email":"joiner2@example.com","role":"viewer"}`, memberToken); rec.Code != http.StatusCreated {
		t.Fatalf("invite viewer: status = %d", rec.Code)
	}
	if rec := h.do(http.MethodGet, "/api/teams/"+team.ID+"/members", "", viewerToken); rec.Code != http.StatusOK {
		t.Fatalf("viewer reads members: status = %d", rec.Code)
	}

	// Member removal by admin works — the stranger was invited as a viewer
	// above, so removing them is an allowed admin action (204).
	if rec := h.do(http.MethodDelete, "/api/teams/"+team.ID+"/members/"+strangerUser.ID, "", ownerToken); rec.Code != http.StatusNoContent {
		t.Fatalf("remove member: status = %d, want 204", rec.Code)
	}
	// Removing them again is the same miss as any unknown membership.
	if rec := h.do(http.MethodDelete, "/api/teams/"+team.ID+"/members/"+strangerUser.ID, "", ownerToken); rec.Code != http.StatusNotFound {
		t.Fatalf("remove already-removed member: status = %d, want 404", rec.Code)
	}

	// Invalid role names are rejected at the edge.
	if rec := h.do(http.MethodPost, "/api/teams/"+team.ID+"/members", `{"email":"joiner2@example.com","role":"superuser"}`, ownerToken); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("invalid role: status = %d, want 422", rec.Code)
	}
}

// --- Issue #64: audit rows for CRM and agent mutations ---------------------

func TestAuditRowsForCRMMutations(t *testing.T) {
	h := newRBACHarness(t)
	user, token := h.signup("auditor@example.com")

	rec := h.do(http.MethodPost, "/api/deals", `{"name":"Acme renewal","value_cents":120000,"close_date":"2026-06-30"}`, token)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create deal: status = %d, body = %s", rec.Code, rec.Body.String())
	}
	deal := decode[struct {
		ID string `json:"id"`
	}](t, rec)

	rec = h.do(http.MethodPatch, "/api/deals/"+deal.ID, `{"name":"Acme renewal 2027"}`, token)
	if rec.Code != http.StatusOK {
		t.Fatalf("patch deal: status = %d", rec.Code)
	}
	rec = h.do(http.MethodPatch, "/api/deals/"+deal.ID+"/stage", `{"stage":"qualified"}`, token)
	if rec.Code != http.StatusOK {
		t.Fatalf("stage move: status = %d", rec.Code)
	}
	if rec := h.do(http.MethodDelete, "/api/deals/"+deal.ID, "", token); rec.Code != http.StatusNoContent {
		t.Fatalf("delete deal: status = %d", rec.Code)
	}

	rows := h.auditRows(t, token)
	want := map[string]bool{
		"crm.deal.created":     false,
		"crm.deal.updated":     false,
		"crm.deal.stage_moved": false,
		"crm.deal.deleted":     false,
	}
	for _, row := range rows {
		if _, ok := want[row.Action]; ok {
			want[row.Action] = true
		}
		if row.ActorID != user.ID {
			t.Errorf("row %s actor = %q, want %q", row.Action, row.ActorID, user.ID)
		}
	}
	for action, seen := range want {
		if !seen {
			t.Errorf("audit missing action %s; got %v", action, actionsOf(rows))
		}
	}

	// before/after: updated rows must carry both; created carries after only.
	for _, row := range rows {
		switch row.Action {
		case "crm.deal.created":
			if len(row.After) == 0 {
				t.Error("created row has empty after payload")
			}
		case "crm.deal.updated", "crm.deal.stage_moved":
			if len(row.Before) == 0 || len(row.After) == 0 {
				t.Errorf("%s row must carry before+after", row.Action)
			}
		case "crm.deal.deleted":
			if len(row.Before) == 0 {
				t.Error("deleted row must carry the before snapshot")
			}
		}
	}
}

func TestAuditRowsForAgentRunsAndCreatedTasks(t *testing.T) {
	h := newRBACHarness(t)
	_, token := h.signup("agent-farmer@example.com")

	// A lead without an open follow-up: auto-task creates an intro-call task.
	if rec := h.do(http.MethodPost, "/api/leads", `{"name":"Warm Lead","email":"warm@example.com"}`, token); rec.Code != http.StatusCreated {
		t.Fatalf("seed lead: status = %d", rec.Code)
	}

	rec := h.do(http.MethodPost, "/api/agent/run", `{"agent":"auto-task"}`, token)
	if rec.Code != http.StatusOK {
		t.Fatalf("agent run: status = %d, body = %s", rec.Code, rec.Body.String())
	}

	rows := h.auditRows(t, token)
	var runRow, taskRow bool
	for _, row := range rows {
		if row.Action == "agents.run.completed" {
			runRow = true
		}
		if row.Action == "agents.task.created" {
			taskRow = true
			if len(row.After) == 0 {
				t.Error("agents.task.created row missing after payload")
			}
		}
	}
	if !runRow || !taskRow {
		t.Fatalf("audit rows for agent run missing: run=%v task=%v; actions=%v", runRow, taskRow, actionsOf(rows))
	}
}

func (h *rbacHarness) auditRows(t *testing.T, token string) []struct {
	ID         string          `json:"id"`
	ActorID    string          `json:"actor_id"`
	Action     string          `json:"action"`
	EntityType string          `json:"entity_type"`
	EntityID   string          `json:"entity_id"`
	Before     json.RawMessage `json:"before"`
	After      json.RawMessage `json:"after"`
	CreatedAt  time.Time       `json:"created_at"`
} {
	t.Helper()

	rec := h.do(http.MethodGet, "/api/audit?limit=100", "", token)
	if rec.Code != http.StatusOK {
		t.Fatalf("audit list: status = %d, body = %s", rec.Code, rec.Body.String())
	}

	return decode[struct {
		Data []struct {
			ID         string          `json:"id"`
			ActorID    string          `json:"actor_id"`
			Action     string          `json:"action"`
			EntityType string          `json:"entity_type"`
			EntityID   string          `json:"entity_id"`
			Before     json.RawMessage `json:"before"`
			After      json.RawMessage `json:"after"`
			CreatedAt  time.Time       `json:"created_at"`
		} `json:"data"`
	}](t, rec).Data
}

func actionsOf(rows []struct {
	ID         string          `json:"id"`
	ActorID    string          `json:"actor_id"`
	Action     string          `json:"action"`
	EntityType string          `json:"entity_type"`
	EntityID   string          `json:"entity_id"`
	Before     json.RawMessage `json:"before"`
	After      json.RawMessage `json:"after"`
	CreatedAt  time.Time       `json:"created_at"`
}) []string {
	out := make([]string, 0, len(rows))
	for _, row := range rows {
		out = append(out, row.Action)
	}

	return out
}

// --- Issue #64: per-tenant rate limit on the BYOK LLM proxy routes ---------

func TestChatRateLimitedPerTenant(t *testing.T) {
	t.Setenv("CHAT_RATE_LIMIT", "1")
	t.Setenv("CHAT_RATE_LIMIT_WINDOW", "1m")

	h := newRBACHarness(t)
	_, tokenA := h.signup("a@example.com")
	_, tokenB := h.signup("b@example.com")

	if rec := h.do(http.MethodPost, "/api/chat", `{"message":"hi"}`, tokenA); rec.Code != http.StatusOK {
		t.Fatalf("first chat: status = %d, body = %s", rec.Code, rec.Body.String())
	}
	rec := h.do(http.MethodPost, "/api/chat", `{"message":"hi again"}`, tokenA)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("second chat same tenant: status = %d, want 429", rec.Code)
	}
	if rec.Header().Get("Retry-After") == "" {
		t.Fatal("429 missing Retry-After")
	}

	// A different tenant still has their own budget — the bucket is
	// per-tenant, not per-IP.
	if rec := h.do(http.MethodPost, "/api/chat", `{"message":"hi"}`, tokenB); rec.Code != http.StatusOK {
		t.Fatalf("other tenant chat: status = %d, want 200", rec.Code)
	}
}

func TestResolveRateLimitedPerTenant(t *testing.T) {
	// Stub OpenAI-compatible provider, exactly like the contract harness:
	// the resolve route fans out to LLM_BASE_URL with the BYOK header.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = srvWrite(w, `{"choices":[{"message":{"content":"{\"duplicate\":false,\"confidence\":0.9}"}}]}`)
	}))
	t.Cleanup(srv.Close)
	t.Setenv("LLM_BASE_URL", srv.URL)
	t.Setenv("LLM_MODEL", "test-model")
	t.Setenv("RESOLVE_RATE_LIMIT", "1")
	t.Setenv("RESOLVE_RATE_LIMIT_WINDOW", "1m")

	h := newRBACHarness(t)
	_, tokenA := h.signup("r1@example.com")
	_, tokenB := h.signup("r2@example.com")

	leadID := func(token, name string) string {
		rec := h.do(http.MethodPost, "/api/leads", `{"name":"`+name+`","email":"x@example.com"}`, token)
		if rec.Code != http.StatusCreated {
			t.Fatalf("seed lead %s: status = %d, body = %s", name, rec.Code, rec.Body.String())
		}

		return decode[struct {
			ID string `json:"id"`
		}](t, rec).ID
	}
	a1, a2 := leadID(tokenA, "Acme Corp"), leadID(tokenA, "Acme Corp.")
	b1, b2 := leadID(tokenB, "Beta LLC"), leadID(tokenB, "Beta LLC.")

	resolveBody := func(ids ...string) string {
		return `{"lead_ids":["` + strings.Join(ids, `","`) + `"]}`
	}

	if rec := h.do(http.MethodPost, "/api/resolve", resolveBody(a1, a2), tokenA); rec.Code != http.StatusOK {
		t.Fatalf("first resolve: status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if rec := h.do(http.MethodPost, "/api/resolve", resolveBody(a1, a2), tokenA); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("second resolve same tenant: status = %d, want 429", rec.Code)
	}
	if rec := h.do(http.MethodPost, "/api/resolve", resolveBody(b1, b2), tokenB); rec.Code != http.StatusOK {
		t.Fatalf("other tenant resolve: status = %d, want 200", rec.Code)
	}
}

// srvWrite is a tiny indirection so the stub server above can write a
// constant body without importing fmt in this file.
func srvWrite(w http.ResponseWriter, body string) (int, error) {
	return w.Write([]byte(body))
}

// --- Issue #64: cursor (keyset) pagination ---------------------------------

func TestDealsCursorPaginationWalksAllPagesWithoutDupesOrSkips(t *testing.T) {
	h := newRBACHarness(t)
	_, token := h.signup("pager@example.com")

	const total = 5
	ids := map[string]bool{}
	for i := 0; i < total; i++ {
		rec := h.do(http.MethodPost, "/api/deals", `{"name":"Deal `+string(rune('A'+i))+`","value_cents":1000}`, token)
		if rec.Code != http.StatusCreated {
			t.Fatalf("seed deal %d: status = %d", i, rec.Code)
		}
		ids[decode[struct {
			ID string `json:"id"`
		}](t, rec).ID] = true
	}

	seen := map[string]bool{}
	cursor := "" // empty cursor = first keyset page
	pages := 0
	for {
		target := "/api/deals?limit=2&cursor=" + cursor
		rec := h.do(http.MethodGet, target, "", token)
		if rec.Code != http.StatusOK {
			t.Fatalf("page %d: status = %d, body = %s", pages+1, rec.Code, rec.Body.String())
		}

		page := decode[struct {
			Data []struct {
				ID string `json:"id"`
			} `json:"data"`
			Meta struct {
				NextCursor string `json:"next_cursor"`
				Page       int    `json:"page"`
			} `json:"meta"`
		}](t, rec)

		if page.Meta.Page != 0 {
			t.Fatal("cursor mode must not expose the offset page field")
		}
		for _, item := range page.Data {
			if seen[item.ID] {
				t.Fatalf("duplicate id across pages: %s", item.ID)
			}
			if !ids[item.ID] {
				t.Fatalf("unknown id %s returned", item.ID)
			}
			seen[item.ID] = true
		}

		pages++
		if page.Meta.NextCursor == "" {
			break
		}
		cursor = page.Meta.NextCursor
		if pages > 10 {
			t.Fatal("cursor walk did not terminate")
		}
	}

	if len(seen) != total {
		t.Fatalf("walked %d unique rows, want %d", len(seen), total)
	}
	if pages < 3 {
		t.Fatalf("walked %d pages, want at least 3 for limit=2 total=5", pages)
	}
}

func TestDealsCursorPaginationStableUnderInserts(t *testing.T) {
	h := newRBACHarness(t)
	_, token := h.signup("stable@example.com")

	for i := 0; i < 4; i++ {
		if rec := h.do(http.MethodPost, "/api/deals", `{"name":"Original `+string(rune('A'+i))+`"}`, token); rec.Code != http.StatusCreated {
			t.Fatalf("seed deal %d: %d", i, rec.Code)
		}
	}

	page1 := h.do(http.MethodGet, "/api/deals?limit=2&cursor=", "", token)
	p1 := decode[struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
		Meta struct {
			NextCursor string `json:"next_cursor"`
		} `json:"meta"`
	}](t, page1)
	if len(p1.Data) != 2 || p1.Meta.NextCursor == "" {
		t.Fatalf("page1 = %+v", p1)
	}

	// New rows arrive between pages. A keyset walk must neither re-serve
	// page-1 rows on page 2 (offset overlap) nor skip originals (offset
	// shift) — the new rows are simply the newest, i.e. page-1 territory.
	if rec := h.do(http.MethodPost, "/api/deals", `{"name":"Newcomer 1"}`, token); rec.Code != http.StatusCreated {
		t.Fatal("insert newcomer 1")
	}
	if rec := h.do(http.MethodPost, "/api/deals", `{"name":"Newcomer 2"}`, token); rec.Code != http.StatusCreated {
		t.Fatal("insert newcomer 2")
	}

	page2 := h.do(http.MethodGet, "/api/deals?limit=10&cursor="+p1.Meta.NextCursor, "", token)
	p2 := decode[struct {
		Data []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"data"`
	}](t, page2)

	if len(p2.Data) != 2 {
		t.Fatalf("page2 rows = %d, want the 2 remaining originals", len(p2.Data))
	}
	for _, row := range p2.Data {
		if strings.HasPrefix(row.Name, "Newcomer") {
			t.Errorf("newcomer %q leaked onto page 2 — keyset anchor broken", row.Name)
		}
	}
}

func TestDealsCursorRejectsGarbageCursor(t *testing.T) {
	h := newRBACHarness(t)
	_, token := h.signup("garbage@example.com")

	rec := h.do(http.MethodGet, "/api/deals?cursor=not-a-cursor", "", token)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("garbage cursor: status = %d, want 422", rec.Code)
	}
}

func TestTasksCursorPaginationWithActivityFeedFilter(t *testing.T) {
	h := newRBACHarness(t)
	_, token := h.signup("feeder@example.com")

	if rec := h.do(http.MethodPost, "/api/leads", `{"name":"Feed Lead"}`, token); rec.Code != http.StatusCreated {
		t.Fatal("seed lead")
	}
	rec := h.do(http.MethodGet, "/api/leads", "", token)
	leadID := decode[struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}](t, rec).Data[0].ID

	const total = 3
	for i := 0; i < total; i++ {
		body := `{"type":"call","subject":"Call ` + string(rune('1'+i)) + `","entity_type":"lead","entity_id":"` + leadID + `"}`
		if rec := h.do(http.MethodPost, "/api/tasks", body, token); rec.Code != http.StatusCreated {
			t.Fatalf("seed task %d: status = %d, body = %s", i, rec.Code, rec.Body.String())
		}
	}
	// A task on another entity must not enter the filtered feed.
	if rec := h.do(http.MethodPost, "/api/tasks", `{"type":"note","subject":"Other entity"}`, token); rec.Code != http.StatusCreated {
		t.Fatal("seed unrelated task")
	}

	feedTarget := "/api/tasks?entity_type=lead&entity_id=" + leadID + "&limit=2&cursor="
	seen := 0
	cursor := ""
	for {
		rec := h.do(http.MethodGet, feedTarget+cursor, "", token)
		if rec.Code != http.StatusOK {
			t.Fatalf("feed page: status = %d", rec.Code)
		}
		page := decode[struct {
			Data []struct {
				ID string `json:"id"`
			} `json:"data"`
			Meta struct {
				NextCursor string `json:"next_cursor"`
				Total      int    `json:"total"`
			} `json:"meta"`
		}](t, rec)
		seen += len(page.Data)
		if page.Meta.Total != total {
			t.Errorf("feed total = %d, want %d (filter must apply)", page.Meta.Total, total)
		}
		if page.Meta.NextCursor == "" {
			break
		}
		cursor = page.Meta.NextCursor
		if seen > total+2 {
			t.Fatal("feed walk did not terminate")
		}
	}
	if seen != total {
		t.Fatalf("feed rows = %d, want %d", seen, total)
	}
}

// The agents run log keeps its page/limit contract (issue #64 scopes cursor
// pagination to deals/tasks/activities/search) — but it must still be wired
// and scoped.
func TestAgentRunsListingStillScoped(t *testing.T) {
	h := newRBACHarness(t)
	_, token := h.signup("runs@example.com")

	if rec := h.do(http.MethodPost, "/api/agent/run", `{"agent":"lead-score"}`, token); rec.Code != http.StatusOK {
		t.Fatalf("lead-score run: status = %d, body = %s", rec.Code, rec.Body.String())
	}
	rec := h.do(http.MethodGet, "/api/agent/runs", "", token)
	if rec.Code != http.StatusOK {
		t.Fatalf("runs list: status = %d", rec.Code)
	}
	page := decode[struct {
		Data []agents.AgentRun `json:"data"`
	}](t, rec)
	if len(page.Data) != 1 || page.Data[0].Agent != agents.AgentLeadScore {
		t.Fatalf("runs = %+v", page.Data)
	}
}
