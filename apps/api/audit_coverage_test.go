package main

// Audit-ledger coverage contract for the #64 remainder (issue #66
// follow-up): the mutation surfaces that round 2 left out of the ledger —
// teams, leads CRUD and the CSV bulk import — must append rows like the CRM
// and agents surfaces already do. Every row is tenant-scoped, carries the
// verified actor, and the before/after snapshots follow the house pattern
// (a .before-missing flag when the pre-read fails but the mutation lands).

import (
	"bytes"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/webdevshayan/entityflow/apps/api/audit"
)

// ledgerActions lists the tenant's ledger action strings, newest first.
func ledgerActions(t *testing.T, store audit.Store, tenant string) []string {
	t.Helper()

	entries, _, err := store.List(tenant, 100)
	if err != nil {
		t.Fatalf("list ledger for %s: %v", tenant, err)
	}

	actions := make([]string, 0, len(entries))
	for _, e := range entries {
		actions = append(actions, e.Action)
	}

	return actions
}

// countActions counts one action string in the ledger listing.
func countActions(actions []string, want string) int {
	n := 0
	for _, a := range actions {
		if a == want {
			n++
		}
	}

	return n
}

func findEntryByAction(t *testing.T, store audit.Store, tenant, action string) audit.Entry {
	t.Helper()

	entries, _, err := store.List(tenant, 100)
	if err != nil {
		t.Fatalf("list ledger for %s: %v", tenant, err)
	}
	for _, e := range entries {
		if e.Action == action {
			return e
		}
	}
	t.Fatalf("no ledger row with action %q for tenant %s (rows: %v)", action, tenant, ledgerActions(t, store, tenant))

	return audit.Entry{}
}

// TestTeamsMutationLedgerRows: create, invite, role change, member removal
// and team deletion each append exactly one ledger row with the verified
// actor and tenant scope.
func TestTeamsMutationLedgerRows(t *testing.T) {
	h := newRBACHarness(t)
	owner, ownerToken := h.signup("owner-ledger@example.com")
	member, _ := h.signup("member-ledger@example.com")

	rec := h.do(http.MethodPost, "/api/teams", `{"name":"Ledger Team"}`, ownerToken)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create team status = %d, want 201 (body: %s)", rec.Code, rec.Body.String())
	}
	var team struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &team); err != nil || team.ID == "" {
		t.Fatalf("created team has no id: %s", rec.Body.String())
	}

	rec = h.do(http.MethodPost, "/api/teams/"+team.ID+"/members",
		fmt.Sprintf(`{"email":%q,"role":"member"}`, member.Email), ownerToken)
	if rec.Code != http.StatusCreated {
		t.Fatalf("invite member status = %d, want 201 (body: %s)", rec.Code, rec.Body.String())
	}

	rec = h.do(http.MethodPatch, "/api/teams/"+team.ID+"/members/"+member.ID,
		`{"role":"admin"}`, ownerToken)
	if rec.Code != http.StatusOK {
		t.Fatalf("role change status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
	}

	rec = h.do(http.MethodDelete, "/api/teams/"+team.ID+"/members/"+member.ID, "", ownerToken)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("member removal status = %d, want 204 (body: %s)", rec.Code, rec.Body.String())
	}

	rec = h.do(http.MethodDelete, "/api/teams/"+team.ID, "", ownerToken)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("team delete status = %d, want 204 (body: %s)", rec.Code, rec.Body.String())
	}

	actions := ledgerActions(t, h.audit, owner.ID)
	for _, want := range []string{
		"team.created", "team.member.invited", "team.member.role_updated",
		"team.member.removed", "team.deleted",
	} {
		if countActions(actions, want) != 1 {
			t.Errorf("ledger rows for action %q = %d, want 1 (rows: %v)", want, countActions(actions, want), actions)
		}
	}

	created := findEntryByAction(t, h.audit, owner.ID, "team.created")
	if created.TenantID != owner.ID || created.ActorID != owner.ID {
		t.Errorf("team.created row scope = tenant %q actor %q, want both %q", created.TenantID, created.ActorID, owner.ID)
	}
	if !strings.Contains(string(created.After), "Ledger Team") {
		t.Errorf("team.created after-snapshot missing the team name: %s", created.After)
	}

	deleted := findEntryByAction(t, h.audit, owner.ID, "team.deleted")
	if !strings.Contains(string(deleted.Before), "Ledger Team") {
		t.Errorf("team.deleted before-snapshot missing the team name: %s", deleted.Before)
	}
}

// TestLeadsMutationLedgerRows: lead create, update and delete append rows,
// and the update/delete rows carry the pre-mutation snapshot.
func TestLeadsMutationLedgerRows(t *testing.T) {
	h := newRBACHarness(t)
	user, token := h.signup("leads-ledger@example.com")

	rec := h.do(http.MethodPost, "/api/leads", `{"name":"Acme Corp","email":"sales@acme.com"}`, token)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create lead status = %d, want 201 (body: %s)", rec.Code, rec.Body.String())
	}
	var lead struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &lead); err != nil || lead.ID == "" {
		t.Fatalf("created lead has no id: %s", rec.Body.String())
	}

	rec = h.do(http.MethodPatch, "/api/leads/"+lead.ID, `{"name":"Acme Corporation"}`, token)
	if rec.Code != http.StatusOK {
		t.Fatalf("update lead status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
	}

	rec = h.do(http.MethodDelete, "/api/leads/"+lead.ID, "", token)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("delete lead status = %d, want 204 (body: %s)", rec.Code, rec.Body.String())
	}

	actions := ledgerActions(t, h.audit, user.ID)
	for _, want := range []string{"lead.created", "lead.updated", "lead.deleted"} {
		if countActions(actions, want) != 1 {
			t.Errorf("ledger rows for action %q = %d, want 1 (rows: %v)", want, countActions(actions, want), actions)
		}
	}

	updated := findEntryByAction(t, h.audit, user.ID, "lead.updated")
	if !strings.Contains(string(updated.Before), "Acme Corp") {
		t.Errorf("lead.updated before-snapshot missing the old name: %s", updated.Before)
	}
	if !strings.Contains(string(updated.After), "Acme Corporation") {
		t.Errorf("lead.updated after-snapshot missing the new name: %s", updated.After)
	}

	deleted := findEntryByAction(t, h.audit, user.ID, "lead.deleted")
	if !strings.Contains(string(deleted.Before), "Acme Corporation") {
		t.Errorf("lead.deleted before-snapshot missing the pre-delete name: %s", deleted.Before)
	}
}

// TestUploadImportLedgerRow: one bulk import appends one bounded ledger row
// describing the import (per-lead rows would let a single CSV retire the
// tenant's whole 1000-row ledger), and a rejected import appends nothing.
func TestUploadImportLedgerRow(t *testing.T) {
	h := newRBACHarness(t)
	user, token := h.signup("upload-ledger@example.com")

	csvUpload := func(body string) *int {
		var buf bytes.Buffer
		mw := multipart.NewWriter(&buf)
		part, _ := mw.CreateFormFile("file", "leads.csv")
		_, _ = part.Write([]byte(body))
		_ = mw.Close()

		req, _ := http.NewRequest(http.MethodPost, "/api/leads/upload", &buf)
		req.Header.Set("Authorization", token)
		req.Header.Set("Content-Type", mw.FormDataContentType())
		rec := httptest.NewRecorder()
		h.handler.ServeHTTP(rec, req)

		return &rec.Code
	}

	if got := *csvUpload("name,email\nAcme Corp,sales@acme.com\nInitech,hi@initech.io\n"); got != http.StatusCreated {
		t.Fatalf("upload status = %d, want 201", got)
	}

	actions := ledgerActions(t, h.audit, user.ID)
	if countActions(actions, "lead.imported") != 1 {
		t.Fatalf("ledger rows for action lead.imported = %d, want 1 (rows: %v)", countActions(actions, "lead.imported"), actions)
	}
	row := findEntryByAction(t, h.audit, user.ID, "lead.imported")
	if !strings.Contains(string(row.After), `"imported":2`) {
		t.Errorf("lead.imported after-snapshot missing the imported count: %s", row.After)
	}

	if got := *csvUpload("wrong,bad\nAcme Corp,sales@acme.com\n"); got != http.StatusUnprocessableEntity {
		t.Fatalf("rejected upload status = %d, want 422", got)
	}
	if countActions(ledgerActions(t, h.audit, user.ID), "lead.imported") != 1 {
		t.Error("a rejected import must not append a ledger row")
	}
}
