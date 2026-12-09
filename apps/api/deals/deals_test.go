package deals

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func newTestServer() (*httptest.Server, *InMemoryStore) {
	store := NewInMemoryStore()
	srv := httptest.NewServer(NewDealsHandler(store))

	return srv, store
}

func post(srv *httptest.Server, method, target, body string) *http.Response {
	req, _ := http.NewRequest(method, srv.URL+target, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := srv.Client().Do(req)
	if err != nil {
		panic(err)
	}

	return resp
}

func decode(t *testing.T, resp *http.Response) map[string]any {
	t.Helper()
	defer func() { _ = resp.Body.Close() }()

	var out map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatalf("decode response: %v", err)
	}

	return out
}

func seed(t *testing.T, srv *httptest.Server) map[string]any {
	t.Helper()

	resp := post(srv, "POST", "/api/deals",
		`{"title":"Globex renewal","company_id":"c-1","contact_id":"p-1","value_cents":120000,"stage":"qualified"}`)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("seed status = %d, want 201", resp.StatusCode)
	}

	return decode(t, resp)
}

func TestDealsCRUDAndDefaults(t *testing.T) {
	srv, _ := newTestServer()
	defer srv.Close()

	created := seed(t, srv)
	if created["stage"] != "qualified" || created["currency"] != "USD" {
		t.Fatalf("create = %v (want stage kept, currency defaulted)", created)
	}
	if created["value_cents"].(float64) != 120000 {
		t.Fatalf("value_cents = %v", created["value_cents"])
	}
	if created["stage_entered_at"] == "" {
		t.Fatalf("create must stamp stage_entered_at, got %v", created)
	}
	id := created["id"].(string)

	// Default stage when none sent is "new".
	resp := post(srv, "POST", "/api/deals", `{"title":"Bare deal"}`)
	bare := decode(t, resp)
	if bare["stage"] != "new" {
		t.Fatalf("default stage = %v, want new", bare["stage"])
	}

	resp = post(srv, "GET", "/api/deals?page=1&limit=25", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("list status = %d, want 200", resp.StatusCode)
	}
	list := decode(t, resp)
	if data, ok := list["data"].([]any); !ok || len(data) != 2 {
		t.Fatalf("list data = %v", list)
	}
	if meta := list["meta"].(map[string]any); meta["total"].(float64) != 2 {
		t.Fatalf("list meta = %v", meta)
	}

	resp = post(srv, "GET", "/api/deals/"+id, "")
	if resp.StatusCode != http.StatusOK || decode(t, resp)["id"] != id {
		t.Fatalf("get by id broken")
	}
}

func TestDealsStageTransitionRestampsEntry(t *testing.T) {
	srv, store := newTestServer()
	defer srv.Close()

	created := seed(t, srv)
	id := created["id"].(string)
	original, err := store.Get("", id)
	if err != nil {
		t.Fatalf("seed lookup: %v", err)
	}

	// Stage change must re-stamp stage_entered_at (the stall timers read it).
	time.Sleep(5 * time.Millisecond)
	resp := post(srv, "PATCH", "/api/deals/"+id, `{"stage":"proposal"}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("stage patch status = %d, want 200", resp.StatusCode)
	}
	updated, err := store.Get("", id)
	if err != nil {
		t.Fatalf("updated lookup: %v", err)
	}
	if updated.Stage != "proposal" {
		t.Fatalf("stage = %v, want proposal", updated.Stage)
	}
	if !updated.StageEnteredAt.After(original.StageEnteredAt) {
		t.Fatalf("stage_entered_at must re-stamp on stage change (before %v, after %v)",
			original.StageEnteredAt, updated.StageEnteredAt)
	}

	// Same-stage PATCH must NOT re-stamp (timer keeps running).
	same := updated.StageEnteredAt
	time.Sleep(5 * time.Millisecond)
	resp = post(srv, "PATCH", "/api/deals/"+id, `{"notes":"same stage"}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("notes patch status = %d, want 200", resp.StatusCode)
	}
	again, _ := store.Get("", id)
	if !again.StageEnteredAt.Equal(same) {
		t.Fatalf("same-stage patch re-stamped the entry time: %v -> %v", same, again.StageEnteredAt)
	}

	// Invalid stage is a 422, and the closed list rejects typos.
	if resp := post(srv, "PATCH", "/api/deals/"+id, `{"stage":"purposal"}`); resp.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("invalid stage status = %d, want 422", resp.StatusCode)
	}
}

func TestDealsBoard(t *testing.T) {
	srv, _ := newTestServer()
	defer srv.Close()

	seed(t, srv)
	post(srv, "POST", "/api/deals", `{"title":"Initech pilot"}`)

	resp := post(srv, "GET", "/api/deals/board", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("board status = %d, want 200", resp.StatusCode)
	}
	board := decode(t, resp)
	cols := board["board"].(map[string]any)
	if len(cols) != len(Stages) {
		t.Fatalf("board has %d columns, want %d", len(cols), len(Stages))
	}
	if q := cols["qualified"].([]any); len(q) != 1 {
		t.Fatalf("qualified column = %v", q)
	}
	if n := cols["new"].([]any); len(n) != 1 {
		t.Fatalf("new column = %v", n)
	}
}

func TestDealsValidation(t *testing.T) {
	srv, _ := newTestServer()
	defer srv.Close()

	if resp := post(srv, "POST", "/api/deals", `{"title":" "}`); resp.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("blank title status = %d, want 422", resp.StatusCode)
	}
	if resp := post(srv, "POST", "/api/deals", `{"title":"ok","stage":"nope"}`); resp.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("invalid create stage status = %d, want 422", resp.StatusCode)
	}
	if resp := post(srv, "POST", "/api/deals", `{"title":"ok","value_cents":-5}`); resp.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("negative value status = %d, want 422", resp.StatusCode)
	}
	huge := `{"title":"ok","value_cents":` + itoa(maxValueCents+1) + `}`
	if resp := post(srv, "POST", "/api/deals", huge); resp.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("oversized value status = %d, want 422", resp.StatusCode)
	}
}

func itoa(n int64) string {
	return strings.TrimSpace(strings.Replace(json.Number(int64String(n)).String(), "e", "e", 1))
}

func int64String(n int64) string {
	b, _ := json.Marshal(n)

	return string(b)
}

func TestDealsListClampsAndSearch(t *testing.T) {
	srv, store := newTestServer()
	defer srv.Close()

	seed(t, srv)

	for _, q := range []string{"?page=999999999999999999&limit=999999999999999999", "?page=-1&limit=-1"} {
		if resp := post(srv, "GET", "/api/deals"+q, ""); resp.StatusCode != http.StatusOK {
			t.Fatalf("list %s status = %d, want 200", q, resp.StatusCode)
		}
	}

	hits := store.Search("", "globex")
	if len(hits) != 1 {
		t.Fatalf("search(globex) = %v", hits)
	}
	if hits := store.Search("", "zzz-nothing"); len(hits) != 0 {
		t.Fatalf("search(miss) = %v", hits)
	}
	all := store.ListAll("")
	if len(all) != 1 {
		t.Fatalf("ListAll = %d rows, want 1", len(all))
	}
}
