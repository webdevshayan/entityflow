package contacts

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const seedContact = `{"name":"Priya Rao","email":"priya@globex.com","title":"VP Sales","company_id":"c-123","notes":"met at SaaStr"}`

func newTestServer() (*httptest.Server, *InMemoryStore) {
	store := NewInMemoryStore()
	srv := httptest.NewServer(NewContactsHandler(store))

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

func TestContactsCRUDHappyPath(t *testing.T) {
	srv, _ := newTestServer()
	defer srv.Close()

	resp := post(srv, "POST", "/api/contacts", seedContact)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create status = %d, want 201", resp.StatusCode)
	}
	created := decode(t, resp)
	if created["name"] != "Priya Rao" || created["email"] != "priya@globex.com" {
		t.Fatalf("create body = %v", created)
	}
	if created["id"] == "" {
		t.Fatalf("create must stamp id, got %v", created)
	}
	id := created["id"].(string)

	resp = post(srv, "GET", "/api/contacts?page=1&limit=25", "")
	list := decode(t, resp)
	if data, ok := list["data"].([]any); !ok || len(data) != 1 {
		t.Fatalf("list data = %v", list)
	}

	resp = post(srv, "GET", "/api/contacts/"+id, "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("get status = %d, want 200", resp.StatusCode)
	}

	// Patch semantics: absent untouched, present clears.
	resp = post(srv, "PATCH", "/api/contacts/"+id, `{"title":"","company_id":"c-9"}`)
	got := decode(t, resp)
	if got["title"] != "" || got["company_id"] != "c-9" {
		t.Fatalf("patch applied = %v", got)
	}
	if got["name"] != "Priya Rao" || got["email"] != "priya@globex.com" {
		t.Fatalf("patch must not touch absent fields, got %v", got)
	}

	if resp := post(srv, "DELETE", "/api/contacts/"+id, ""); resp.StatusCode != http.StatusOK {
		t.Fatalf("delete status = %d, want 200", resp.StatusCode)
	}
	if resp := post(srv, "GET", "/api/contacts/"+id, ""); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("get after delete status = %d, want 404", resp.StatusCode)
	}
}

func TestContactsValidation(t *testing.T) {
	srv, _ := newTestServer()
	defer srv.Close()

	if resp := post(srv, "POST", "/api/contacts", `{"name":"  "}`); resp.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("blank name status = %d, want 422", resp.StatusCode)
	}
	if resp := post(srv, "POST", "/api/contacts", `{bad`); resp.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("malformed body status = %d, want 422", resp.StatusCode)
	}
	if resp := post(srv, "PATCH", "/api/contacts/x", `{"name":""}`); resp.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("blank-name patch status = %d, want 422", resp.StatusCode)
	}
	long := strings.Repeat("x", maxEmailLen+1)
	if resp := post(srv, "POST", "/api/contacts", `{"name":"ok","email":"`+long+`"}`); resp.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("overlong email status = %d, want 422", resp.StatusCode)
	}
}

func TestContactsCompanyFilter(t *testing.T) {
	srv, _ := newTestServer()
	defer srv.Close()

	post(srv, "POST", "/api/contacts", seedContact)
	post(srv, "POST", "/api/contacts", `{"name":"Lee Park","company_id":"c-123"}`)
	post(srv, "POST", "/api/contacts", `{"name":"Unattached"}`)

	resp := post(srv, "GET", "/api/contacts?company_id=c-123", "")
	got := decode(t, resp)
	data := got["data"].([]any)
	if len(data) != 2 {
		t.Fatalf("company filter = %d rows, want 2 (%v)", len(data), got)
	}
	for _, row := range data {
		if row.(map[string]any)["company_id"] != "c-123" {
			t.Fatalf("filter leaked a non-member row: %v", row)
		}
	}
}

func TestContactsSearch(t *testing.T) {
	srv, store := newTestServer()
	defer srv.Close()

	post(srv, "POST", "/api/contacts", seedContact)
	post(srv, "POST", "/api/contacts", `{"name":"Lee Park","email":"lee@initech.io"}`)

	hits := store.Search("", "priya")
	if len(hits) != 1 || hits[0].Email != "priya@globex.com" {
		t.Fatalf("search(priya) = %v", hits)
	}
	if hits := store.Search("", "initech.io"); len(hits) != 1 {
		t.Fatalf("search(domain) = %v", hits)
	}
	if hits := store.Search("", ""); len(hits) != 0 {
		t.Fatalf("search(empty) = %v, want none", hits)
	}
	if hits := store.Search("other-tenant", "priya"); len(hits) != 0 {
		t.Fatalf("search must be tenant-scoped, got %v", hits)
	}
}

func TestContactsListClamps(t *testing.T) {
	srv, _ := newTestServer()
	defer srv.Close()

	for _, q := range []string{
		"?page=999999999999999999&limit=999999999999999999", "?page=-5&limit=-5",
	} {
		if resp := post(srv, "GET", "/api/contacts"+q, ""); resp.StatusCode != http.StatusOK {
			t.Fatalf("list %s status = %d, want 200", q, resp.StatusCode)
		}
	}
}
