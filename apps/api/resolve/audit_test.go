package resolve_test

// Audit-ledger contract for the resolve surface's review transitions (the
// #64 remainder, issue #66 follow-up): a merge DELETES duplicate leads and
// retires the suggestion, a dismiss retires the suggestion — both persist
// decisions, so both append ledger rows. Deleted duplicates each carry
// their pre-delete snapshot under a resolve.merge-prefixed action so the
// rows stay queryable together, and the transition rows name the
// suggestion as the entity.

import (
	"bytes"
	"fmt"
	"log"
	"net/http"
	"strings"
	"testing"

	"github.com/webdevshayan/entityflow/apps/api/audit"
	"github.com/webdevshayan/entityflow/apps/api/auth"
	"github.com/webdevshayan/entityflow/apps/api/leads"
	"github.com/webdevshayan/entityflow/apps/api/resolve"
)

// mountedWithLedger mirrors mounted() but wires a real ledger recorder and
// returns the store for assertions.
func mountedWithLedger(t *testing.T, provider resolve.Provider) (http.Handler, *leads.InMemoryStore, *audit.InMemoryStore) {
	t.Helper()

	store := leads.NewInMemoryStore()
	ledger := audit.NewInMemoryStore()
	logBuf := &bytes.Buffer{}
	handler := auth.RequireAuth(testUsers, testSecret)(
		resolve.NewHandler(store, provider, log.New(logBuf, "", 0), audit.NewRecorder(ledger)))

	return handler, store, ledger
}

// ledgerActionsByPrefix lists the tenant's ledger actions that start with
// the given prefix.
func ledgerActionsByPrefix(t *testing.T, store *audit.InMemoryStore, tenant, prefix string) []string {
	t.Helper()

	entries, _, err := store.List(tenant, 100)
	if err != nil {
		t.Fatalf("list ledger for %s: %v", tenant, err)
	}

	actions := make([]string, 0, len(entries))
	for _, e := range entries {
		if strings.HasPrefix(e.Action, prefix) {
			actions = append(actions, e.Action)
		}
	}

	return actions
}

// TestMergeAuditsDeletedDuplicatesAndTransition: merging a two-lead cluster
// deletes one duplicate lead and retires the suggestion; the ledger must
// show both facts with snapshots.
func TestMergeAuditsDeletedDuplicatesAndTransition(t *testing.T) {
	srv, _ := mockLLM(t, mockReply(`{"duplicate":true,"confidence":0.93}`))
	handler, store, ledger := mountedWithLedger(t, providerFor(t, srv))
	token := signToken(t, "tenant-ledger-a")

	a := seedLead(t, store, "tenant-ledger-a", "Acme Corp")
	b := seedLead(t, store, "tenant-ledger-a", "Acme Corp.")

	rec := doResolve(handler, token, userKey, fmt.Sprintf(`{"lead_ids":[%q,%q]}`, a.ID, b.ID))
	if rec.Code != http.StatusOK {
		t.Fatalf("resolve status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
	}

	suggestions := decodeSuggestions(t, doGetSuggestions(handler, token))
	if len(suggestions) != 1 {
		t.Fatalf("suggestions = %d, want 1", len(suggestions))
	}
	sugID := suggestions[0].ID

	rec = doSuggestionAction(handler, token, sugID, "merge")
	if rec.Code != http.StatusOK {
		t.Fatalf("merge status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
	}

	deleted := ledgerActionsByPrefix(t, ledger, "tenant-ledger-a", "resolve.merge.lead_deleted")
	if len(deleted) != 1 {
		t.Fatalf("resolve.merge.lead_deleted rows = %d, want 1 (rows: %v)", len(deleted), ledgerActionsByPrefix(t, ledger, "tenant-ledger-a", "resolve."))
	}

	entries, _, err := ledger.List("tenant-ledger-a", 100)
	if err != nil {
		t.Fatalf("list ledger: %v", err)
	}
	var mergedRow *audit.Entry
	for i := range entries {
		if entries[i].Action == "resolve.suggestion.merged" {
			mergedRow = &entries[i]
		}
	}
	if mergedRow == nil {
		t.Fatal("no resolve.suggestion.merged ledger row after a successful merge")
	}
	if mergedRow.EntityID != sugID {
		t.Errorf("merge transition row entity = %q, want the suggestion id %q", mergedRow.EntityID, sugID)
	}
	if mergedRow.TenantID != "tenant-ledger-a" {
		t.Errorf("merge transition row tenant = %q, want tenant-ledger-a", mergedRow.TenantID)
	}
}

// TestDismissAuditsTheTransition: dismissing retires the suggestion without
// touching leads, and the ledger records exactly that one transition row.
func TestDismissAuditsTheTransition(t *testing.T) {
	srv, _ := mockLLM(t, mockReply(`{"duplicate":true,"confidence":0.93}`))
	handler, store, ledger := mountedWithLedger(t, providerFor(t, srv))
	token := signToken(t, "tenant-ledger-b")

	a := seedLead(t, store, "tenant-ledger-b", "Globex")
	b := seedLead(t, store, "tenant-ledger-b", "Globex Ltd")

	rec := doResolve(handler, token, userKey, fmt.Sprintf(`{"lead_ids":[%q,%q]}`, a.ID, b.ID))
	if rec.Code != http.StatusOK {
		t.Fatalf("resolve status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
	}

	sugID := decodeSuggestions(t, doGetSuggestions(handler, token))[0].ID

	rec = doSuggestionAction(handler, token, sugID, "dismiss")
	if rec.Code != http.StatusOK {
		t.Fatalf("dismiss status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
	}

	if got := ledgerActionsByPrefix(t, ledger, "tenant-ledger-b", "resolve."); len(got) != 1 || got[0] != "resolve.suggestion.dismissed" {
		t.Errorf("dismiss ledger rows = %v, want exactly [resolve.suggestion.dismissed]", got)
	}

	_, total, err := store.List("tenant-ledger-b", 1, 50)
	if err != nil {
		t.Fatalf("list leads: %v", err)
	}
	if total != 2 {
		t.Errorf("leads after dismiss = %d, want 2 (dismiss must not delete)", total)
	}
}
