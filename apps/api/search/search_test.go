package search

import (
	"encoding/json"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/webdevshayan/entityflow/apps/api/companies"
	"github.com/webdevshayan/entityflow/apps/api/contacts"
	"github.com/webdevshayan/entityflow/apps/api/deals"
	"github.com/webdevshayan/entityflow/apps/api/leads"
	"github.com/webdevshayan/entityflow/apps/api/tasks"
)

func TestGlobalSearchFanOut(t *testing.T) {
	deps := Deps{
		Leads:     leads.NewInMemoryStore(),
		Companies: companies.NewInMemoryStore(),
		Contacts:  contacts.NewInMemoryStore(),
		Deals:     deals.NewInMemoryStore(),
		Tasks:     tasks.NewInMemoryStore(),
	}

	// Seed the same token into every family so the fan-out is observable.
	if _, err := deps.Leads.Create(leads.Lead{TenantID: "", Name: "Globex contact person"}); err != nil {
		t.Fatalf("seed lead: %v", err)
	}
	if _, err := deps.Companies.Create(companies.Company{TenantID: "", Name: "Globex Corp"}); err != nil {
		t.Fatalf("seed company: %v", err)
	}
	if _, err := deps.Contacts.Create(contacts.Contact{TenantID: "", Name: "Globex buyer"}); err != nil {
		t.Fatalf("seed contact: %v", err)
	}
	if _, err := deps.Deals.Create(deals.Deal{TenantID: "", Title: "Globex renewal"}); err != nil {
		t.Fatalf("seed deal: %v", err)
	}
	due := time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)
	if _, err := deps.Tasks.Create(tasks.Task{TenantID: "", Title: "Globex intro call", Kind: "call", Status: "open", DueAt: &due}); err != nil {
		t.Fatalf("seed task: %v", err)
	}
	// Foreign-tenant row must never leak.
	if _, err := deps.Companies.Create(companies.Company{TenantID: "other", Name: "Globex foreign"}); err != nil {
		t.Fatalf("seed foreign: %v", err)
	}

	srv := httptest.NewServer(NewSearchHandler(deps))
	defer srv.Close()

	resp, err := srv.Client().Get(srv.URL + "/api/search?q=globex")
	if err != nil {
		t.Fatalf("GET: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()

	var out map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatalf("decode: %v", err)
	}

	results := out["results"].(map[string]any)
	meta := out["meta"].(map[string]any)
	if got := meta["total"].(float64); got != 5 {
		t.Fatalf("total = %v, want 5 (one per family, foreign excluded)", got)
	}
	if l := results["leads"].([]any); len(l) != 1 {
		t.Fatalf("leads group = %v", results["leads"])
	}
	if c := results["companies"].([]any); len(c) != 1 {
		t.Fatalf("companies group = %v", results["companies"])
	}
	if c := results["contacts"].([]any); len(c) != 1 {
		t.Fatalf("contacts group = %v", results["contacts"])
	}
	if d := results["deals"].([]any); len(d) != 1 {
		t.Fatalf("deals group = %v", results["deals"])
	}
	if tk := results["tasks"].([]any); len(tk) != 1 {
		t.Fatalf("tasks group = %v", results["tasks"])
	}
}

func TestGlobalSearchEmptyQuery(t *testing.T) {
	srv := httptest.NewServer(NewSearchHandler(Deps{
		Leads:     leads.NewInMemoryStore(),
		Companies: companies.NewInMemoryStore(),
		Contacts:  contacts.NewInMemoryStore(),
		Deals:     deals.NewInMemoryStore(),
		Tasks:     tasks.NewInMemoryStore(),
	}))
	defer srv.Close()

	resp, err := srv.Client().Get(srv.URL + "/api/search?q=%20%20")
	if err != nil {
		t.Fatalf("GET: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()

	var out map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if out["meta"].(map[string]any)["total"].(float64) != 0 {
		t.Fatalf("blank query must be an empty 200, got %v", out)
	}
	if _, ok := out["results"].(map[string]any)["leads"]; !ok {
		t.Fatalf("blank query must still carry every group, got %v", out["results"])
	}
}
