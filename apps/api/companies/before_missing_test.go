package companies_test

import (
	"encoding/json"
	"errors"
	"net/http"
	"sync"
	"testing"

	"github.com/webdevshayan/entityflow/apps/api/audit"
	"github.com/webdevshayan/entityflow/apps/api/auth"
	"github.com/webdevshayan/entityflow/apps/api/companies"
)

// capturingAuditor records every entry the handlers emit so a test can
// assert on the exact ledger rows a mutation produced.
type capturingAuditor struct {
	mu      sync.Mutex
	entries []audit.Entry
}

func (c *capturingAuditor) Record(e audit.Entry) {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.entries = append(c.entries, e)
}

func (c *capturingAuditor) snapshot() []audit.Entry {
	c.mu.Lock()
	defer c.mu.Unlock()

	out := make([]audit.Entry, len(c.entries))
	copy(out, c.entries)

	return out
}

// brokenGetStore fails every pre-mutation snapshot read while delegating the
// mutations themselves to the real in-memory store — the exact failure mode
// review round 2 minor #3 describes: the mutation succeeds, the before
// snapshot is unavailable, and the ledger must still speak.
type brokenGetStore struct {
	companies.Store
}

func (b *brokenGetStore) Get(_, _ string) (companies.Company, error) {
	return companies.Company{}, errors.New("snapshot read unavailable")
}

// TestUpdateAuditRowWhenPreMutationReadFails: a succeeded mutation must
// never go unrecorded just because the before-snapshot read failed — the
// row carries an empty before snapshot and a before-missing action flag.
func TestUpdateAuditRowWhenPreMutationReadFails(t *testing.T) {
	const subject = "before-missing-user"

	inner := companies.NewInMemoryStore()
	seeded, err := inner.Create(companies.Company{TenantID: subject, Name: "Acme"})
	if err != nil {
		t.Fatalf("seed company: %v", err)
	}

	auditor := &capturingAuditor{}
	store := &brokenGetStore{Store: inner}

	mux := http.NewServeMux()
	mux.Handle("/api/companies", auth.RequireAuth(testUsers, testSecret)(companies.NewCompaniesHandler(store, auditor)))
	mux.Handle("/api/companies/", auth.RequireAuth(testUsers, testSecret)(companies.NewCompaniesHandler(store, auditor)))

	token := signToken(t, subject)
	rec := doJSON(t, mux, http.MethodPatch, "/api/companies/"+seeded.ID, token, `{"name":"Renamed Co"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("patch status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
	}

	rows := auditor.snapshot()
	if len(rows) != 1 {
		t.Fatalf("exactly one ledger row expected, got %d", len(rows))
	}

	row := rows[0]
	if row.Action != "crm.company.updated.before-missing" {
		t.Errorf("action = %q, want the before-missing flag", row.Action)
	}
	if row.EntityID != seeded.ID {
		t.Errorf("entity id = %q, want %q", row.EntityID, seeded.ID)
	}
	if row.ActorID != subject || row.TenantID != subject {
		t.Errorf("actor/tenant = %q/%q, want %q", row.ActorID, row.TenantID, subject)
	}

	var before map[string]any
	if err := json.Unmarshal(row.Before, &before); err != nil {
		t.Fatalf("before snapshot must be valid JSON: %v (%s)", err, row.Before)
	}
	if len(before) != 0 {
		t.Errorf("before snapshot must be empty when the read failed, got %s", row.Before)
	}
	if len(row.After) == 0 || string(row.After) == "{}" {
		t.Errorf("after snapshot must carry the updated entity, got %s", row.After)
	}
}
