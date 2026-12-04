package resolve_test

// suggestions_test.go — issue #39: resolve output must survive the request as
// tenant-scoped suggestions. GET /api/resolve/suggestions lists the pending
// ones in exactly the shape lib/resolve.ts consumes; merge applies the dedup
// (canonical lead kept, duplicates deleted) and retires the suggestion;
// dismiss retires without touching leads. Foreign-tenant ids are 404 —
// never leaked. Everything sits behind the same RequireAuth wrapper as
// POST /api/resolve.

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/webdevshayan/entityflow/apps/api/leads"
)

func doGetSuggestions(handler http.Handler, token string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, "/api/resolve/suggestions", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	return rec
}

func doSuggestionAction(handler http.Handler, token, id, action string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/api/resolve/suggestions/"+id+"/"+action, nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	return rec
}

// resolveDupPair seeds tenant-a with two near-duplicate names, runs the
// pipeline with a mock provider, and asserts the resolve call succeeded.
// Returns the handler (carrying the persisted suggestions) and the store.
func resolveDupPair(t *testing.T) (http.Handler, *leads.InMemoryStore, string, leads.Lead, leads.Lead) {
	t.Helper()

	srv, _ := mockLLM(t, mockReply(`{"duplicate":true,"confidence":0.93}`))
	handler, store, _ := mounted(t, providerFor(t, srv))
	token := signToken(t, "tenant-a")

	a := seedLead(t, store, "tenant-a", "Acme Corp")
	b := seedLead(t, store, "tenant-a", "Acme Corp.")

	rec := doResolve(handler, token, userKey, fmt.Sprintf(`{"lead_ids":[%q,%q]}`, a.ID, b.ID))
	if rec.Code != http.StatusOK {
		t.Fatalf("resolve status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
	}

	return handler, store, token, a, b
}

type suggestionView struct {
	ID         string  `json:"id"`
	Name       string  `json:"name"`
	Confidence float64 `json:"confidence"`
	Leads      []struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"leads"`
}

func decodeSuggestions(t *testing.T, rec *httptest.ResponseRecorder) []suggestionView {
	t.Helper()

	var out struct {
		Suggestions []suggestionView `json:"suggestions"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("response is not a JSON object with suggestions: %v (body: %s)", err, rec.Body.String())
	}

	return out.Suggestions
}

// TestSuggestionsListIsEmptyUntilResolve: the GET route exists and answers
// 200 with an empty list before anything was resolved.
func TestSuggestionsListIsEmptyUntilResolve(t *testing.T) {
	srv, _ := mockLLM(t, mockReply(`{"duplicate":false,"confidence":0.9}`))
	handler, _, _ := mounted(t, providerFor(t, srv))
	token := signToken(t, "tenant-a")

	rec := doGetSuggestions(handler, token)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
	}
	if got := decodeSuggestions(t, rec); len(got) != 0 {
		t.Fatalf("suggestions = %d, want 0 before any resolve", len(got))
	}
}

// TestResolvePersistsSuggestionsAsPending: the pipeline's output survives the
// request — one pending suggestion per entity, in the UI's exact shape.
func TestResolvePersistsSuggestionsAsPending(t *testing.T) {
	handler, _, token, a, b := resolveDupPair(t)

	rec := doGetSuggestions(handler, token)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
	}

	got := decodeSuggestions(t, rec)
	if len(got) != 1 {
		t.Fatalf("suggestions = %d, want 1 (the merged cluster)", len(got))
	}
	s := got[0]
	if s.ID == "" {
		t.Error("suggestion id is empty")
	}
	if s.Name == "" {
		t.Error("suggestion name is empty")
	}
	if s.Confidence <= 0 || s.Confidence > 1 {
		t.Errorf("confidence = %v, want the adjudicated value in (0,1]", s.Confidence)
	}
	if len(s.Leads) != 2 {
		t.Fatalf("suggestion leads = %d, want both cluster members", len(s.Leads))
	}
	seen := map[string]bool{}
	for _, l := range s.Leads {
		seen[l.ID] = true
		if l.Name == "" {
			t.Errorf("lead %q has no name in the suggestion payload", l.ID)
		}
	}
	if !seen[a.ID] || !seen[b.ID] {
		t.Errorf("suggestion does not reference both seeded leads (seen %v)", seen)
	}
}

// TestSuggestionsAreTenantScoped: tenant B sees nothing of tenant A's
// suggestions, and its merge/dismiss on A's ids is a 404 — never a leak.
func TestSuggestionsAreTenantScoped(t *testing.T) {
	handler, _, tokenA, _, _ := resolveDupPair(t)

	other := signToken(t, "tenant-b")
	rec := doGetSuggestions(handler, other)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if got := decodeSuggestions(t, rec); len(got) != 0 {
		t.Fatalf("tenant-b saw %d foreign suggestions, want 0", len(got))
	}

	rec = doGetSuggestions(handler, tokenA)
	id := decodeSuggestions(t, rec)[0].ID

	if rec := doSuggestionAction(handler, other, id, "merge"); rec.Code != http.StatusNotFound {
		t.Errorf("foreign merge status = %d, want 404", rec.Code)
	}
	if rec := doSuggestionAction(handler, other, id, "dismiss"); rec.Code != http.StatusNotFound {
		t.Errorf("foreign dismiss status = %d, want 404", rec.Code)
	}
}

// TestMergeSuggestionDedupesLeadsAndRetires: merging keeps the canonical
// lead, deletes the duplicates, and retires the suggestion — a second merge
// is a 409, not a silent replay.
func TestMergeSuggestionDedupesLeadsAndRetires(t *testing.T) {
	srv, _ := mockLLM(t, mockReply(`{"duplicate":true,"confidence":0.93}`))
	handler, store, _ := mounted(t, providerFor(t, srv))
	token := signToken(t, "tenant-a")

	a := seedLead(t, store, "tenant-a", "Acme Corp")
	b := seedLead(t, store, "tenant-a", "Acme Corp.")
	c := seedLead(t, store, "tenant-a", "Initech Solutions")

	rec := doResolve(handler, token, userKey, fmt.Sprintf(`{"lead_ids":[%q,%q,%q]}`, a.ID, b.ID, c.ID))
	if rec.Code != http.StatusOK {
		t.Fatalf("resolve status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
	}

	suggestions := decodeSuggestions(t, doGetSuggestions(handler, token))
	var dup *suggestionView
	for i := range suggestions {
		if len(suggestions[i].Leads) == 2 {
			dup = &suggestions[i]
			break
		}
	}
	if dup == nil {
		t.Fatalf("no two-lead suggestion among %d", len(suggestions))
	}

	rec = doSuggestionAction(handler, token, dup.ID, "merge")
	if rec.Code != http.StatusOK {
		t.Fatalf("merge status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
	}

	after := decodeSuggestions(t, doGetSuggestions(handler, token))
	for _, s := range after {
		if s.ID == dup.ID {
			t.Error("merged suggestion still listed as pending")
		}
	}

	_, total, err := store.List("tenant-a", 1, 50)
	if err != nil {
		t.Fatalf("list leads: %v", err)
	}
	if total != 2 {
		t.Errorf("leads after merge = %d, want 2 (duplicate removed, others kept)", total)
	}
	// Which duplicate survives is the pipeline's member order, not a
	// contract — the invariant is that exactly one copy of the cluster
	// remains and the other is gone.
	_, aErr := store.Get("tenant-a", a.ID)
	_, bErr := store.Get("tenant-a", b.ID)
	if (aErr == nil) == (bErr == nil) {
		t.Errorf("merge must keep exactly one duplicate (a err: %v, b err: %v)", aErr, bErr)
	}

	if rec := doSuggestionAction(handler, token, dup.ID, "merge"); rec.Code != http.StatusConflict {
		t.Errorf("repeated merge status = %d, want 409", rec.Code)
	}

	if rec := doSuggestionAction(handler, token, "ent_nonexistent", "merge"); rec.Code != http.StatusNotFound {
		t.Errorf("unknown id merge status = %d, want 404", rec.Code)
	}
}

// TestDismissSuggestionRetiresWithoutTouchingLeads: dismissing is a pure
// review decision — the suggestion leaves the pending list, the leads stay.
func TestDismissSuggestionRetiresWithoutTouchingLeads(t *testing.T) {
	handler, store, token, _, _ := resolveDupPair(t)

	suggestions := decodeSuggestions(t, doGetSuggestions(handler, token))
	if len(suggestions) != 1 {
		t.Fatalf("suggestions = %d, want 1", len(suggestions))
	}
	id := suggestions[0].ID

	rec := doSuggestionAction(handler, token, id, "dismiss")
	if rec.Code != http.StatusOK {
		t.Fatalf("dismiss status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
	}

	if got := decodeSuggestions(t, doGetSuggestions(handler, token)); len(got) != 0 {
		t.Fatalf("dismissed suggestion still listed as pending")
	}

	_, total, err := store.List("tenant-a", 1, 50)
	if err != nil {
		t.Fatalf("list leads: %v", err)
	}
	if total != 2 {
		t.Errorf("leads after dismiss = %d, want 2 (dismiss must not delete)", total)
	}

	if rec := doSuggestionAction(handler, token, id, "dismiss"); rec.Code != http.StatusConflict {
		t.Errorf("repeated dismiss status = %d, want 409", rec.Code)
	}
	if rec := doSuggestionAction(handler, token, id, "merge"); rec.Code != http.StatusConflict {
		t.Errorf("merge after dismiss status = %d, want 409", rec.Code)
	}
}
