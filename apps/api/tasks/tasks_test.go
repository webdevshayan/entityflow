package tasks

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
	srv := httptest.NewServer(NewTasksHandler(store))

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

func TestTasksCRUDAndDefaults(t *testing.T) {
	srv, store := newTestServer()
	defer srv.Close()

	resp := post(srv, "POST", "/api/tasks",
		`{"title":"Call Globex about renewal","kind":"call","due_at":"2026-12-15T10:00:00Z","entity_type":"deal","entity_id":"d-1"}`)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create status = %d, want 201", resp.StatusCode)
	}
	created := decode(t, resp)
	if created["kind"] != "call" || created["status"] != "open" {
		t.Fatalf("create = %v", created)
	}
	if created["due_at"] != "2026-12-15T10:00:00Z" {
		t.Fatalf("due_at round-trip = %v", created["due_at"])
	}
	if created["completed_at"] != nil {
		t.Fatalf("open task must not carry completed_at, got %v", created["completed_at"])
	}
	id := created["id"].(string)

	// Default kind is todo.
	bare := decode(t, post(srv, "POST", "/api/tasks", `{"title":"Untyped"}`))
	if bare["kind"] != "todo" {
		t.Fatalf("default kind = %v, want todo", bare["kind"])
	}

	// Status transition stamps completed_at; back to open clears it.
	resp = post(srv, "PATCH", "/api/tasks/"+id, `{"status":"done"}`)
	done := decode(t, resp)
	if done["status"] != "done" || done["completed_at"] == nil {
		t.Fatalf("done transition = %v", done)
	}
	resp = post(srv, "PATCH", "/api/tasks/"+id, `{"status":"open"}`)
	reopened := decode(t, resp)
	if reopened["status"] != "open" || reopened["completed_at"] != nil {
		t.Fatalf("reopen must clear completed_at, got %v", reopened)
	}

	// DueAt clear: null clears; absent stays.
	resp = post(srv, "PATCH", "/api/tasks/"+id, `{"due_at":null}`)
	cleared := decode(t, resp)
	if cleared["due_at"] != nil {
		t.Fatalf("null due_at must clear, got %v", cleared["due_at"])
	}
	if _, err := store.Get("", id); err != nil {
		t.Fatalf("task vanished: %v", err)
	}

	if resp := post(srv, "DELETE", "/api/tasks/"+id, ""); resp.StatusCode != http.StatusOK {
		t.Fatalf("delete status = %d, want 200", resp.StatusCode)
	}
	if resp := post(srv, "GET", "/api/tasks/"+id, ""); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("get after delete status = %d, want 404", resp.StatusCode)
	}
}

func TestTasksClosedListsAndValidation(t *testing.T) {
	srv, _ := newTestServer()
	defer srv.Close()

	if resp := post(srv, "POST", "/api/tasks", `{"title":"x","kind":"fax"}`); resp.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("invalid kind status = %d, want 422", resp.StatusCode)
	}
	if resp := post(srv, "POST", "/api/tasks", `{"title":"x","status":"archived"}`); resp.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("invalid status status = %d, want 422", resp.StatusCode)
	}
	if resp := post(srv, "POST", "/api/tasks", `{"title":"x","due_at":"not-a-time"}`); resp.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("bad due_at status = %d, want 422", resp.StatusCode)
	}
	if resp := post(srv, "POST", "/api/tasks", `{"title":"  "}`); resp.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("blank title status = %d, want 422", resp.StatusCode)
	}
	if resp := post(srv, "PATCH", "/api/tasks/x", `{"kind":"carrier-pigeon"}`); resp.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("invalid patch kind status = %d, want 422", resp.StatusCode)
	}
}

func TestTasksFiltersAndEntityList(t *testing.T) {
	srv, _ := newTestServer()
	defer srv.Close()

	post(srv, "POST", "/api/tasks", `{"title":"A","kind":"call","status":"open","entity_type":"deal","entity_id":"d-1"}`)
	post(srv, "POST", "/api/tasks", `{"title":"B","kind":"email","status":"done","entity_type":"deal","entity_id":"d-1"}`)
	post(srv, "POST", "/api/tasks", `{"title":"C","kind":"note","entity_type":"lead","entity_id":"l-1"}`)

	resp := post(srv, "GET", "/api/tasks?status=open", "")
	data := decode(t, resp)["data"].([]any)
	if len(data) != 2 {
		t.Fatalf("status=open filter = %d rows, want 2", len(data))
	}

	resp = post(srv, "GET", "/api/tasks?entity_id=d-1&entity_type=deal", "")
	data = decode(t, resp)["data"].([]any)
	if len(data) != 2 {
		t.Fatalf("entity filter = %d rows, want 2", len(data))
	}
	for _, row := range data {
		if row.(map[string]any)["entity_id"] != "d-1" {
			t.Fatalf("entity filter leaked: %v", row)
		}
	}

	resp = post(srv, "GET", "/api/tasks?entity_id=d-1&entity_type=lead", "")
	if len(decode(t, resp)["data"].([]any)) != 0 {
		t.Fatalf("entity_type mismatch must be empty")
	}
}

func TestTasksSearchAndClamps(t *testing.T) {
	srv, store := newTestServer()
	defer srv.Close()

	post(srv, "POST", "/api/tasks", `{"title":"Renewal follow-up","notes":"globex"}`)

	hits := store.Search("", "globex")
	if len(hits) != 1 {
		t.Fatalf("search = %v", hits)
	}
	due := time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)
	if _, err := store.Create(Task{TenantID: "", Title: "Due task", Kind: "call", Status: "open", DueAt: &due}); err != nil {
		t.Fatalf("create with due: %v", err)
	}

	for _, q := range []string{"?page=999999999999999999&limit=999999999999999999", "?page=-2&limit=-2"} {
		if resp := post(srv, "GET", "/api/tasks"+q, ""); resp.StatusCode != http.StatusOK {
			t.Fatalf("list %s status = %d, want 200", q, resp.StatusCode)
		}
	}
}
