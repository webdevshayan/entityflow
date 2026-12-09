// Package search implements the grouped global search across the CRM entity
// families (leads, companies, contacts, deals, tasks): one tenant-filtered
// query fans out to each store and returns capped, grouped results.
package search

import (
	"net/http"
	"strings"

	"github.com/webdevshayan/entityflow/apps/api/auth"
	"github.com/webdevshayan/entityflow/apps/api/companies"
	"github.com/webdevshayan/entityflow/apps/api/contacts"
	"github.com/webdevshayan/entityflow/apps/api/deals"
	"github.com/webdevshayan/entityflow/apps/api/internal/httputil"
	"github.com/webdevshayan/entityflow/apps/api/leads"
	"github.com/webdevshayan/entityflow/apps/api/tasks"
)

// maxPerType caps each entity family in the grouped response — the search
// page renders a "top hits per type" view, not an unbounded dump.
const maxPerType = 10

// Deps carries the stores the global search fans out over. All four are
// tenant-scoped; the JWT sub is the tenant id.
type Deps struct {
	Leads     leads.Store
	Companies companies.Store
	Contacts  contacts.Store
	Deals     deals.Store
	Tasks     tasks.Store
}

type searchHandler struct {
	deps Deps
}

// NewSearchHandler mounts GET /api/search?q=... Must sit behind
// auth.RequireAuth: the handler reads the verified JWT sub as the tenant id.
func NewSearchHandler(deps Deps) http.Handler {
	h := &searchHandler{deps: deps}

	return http.HandlerFunc(h.handleSearch)
}

// handleSearch fans the query out over every CRM entity family and returns
// the grouped results. An empty/blank query is a 200 with empty groups —
// the client renders the "type to search" state — and a query longer than
// the stored-field caps cannot match anything, so it short-circuits.
func (h *searchHandler) handleSearch(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query().Get("q")
	if strings.TrimSpace(query) == "" {
		httputil.WriteJSON(w, http.StatusOK, map[string]any{
			"results": emptyGroups(),
			"meta":    map[string]any{"query": query, "total": 0},
		})

		return
	}

	tenant := auth.Subject(r.Context())

	leadHits := h.deps.Leads.Search(tenant, query)
	companyHits := h.deps.Companies.Search(tenant, query)
	contactHits := h.deps.Contacts.Search(tenant, query)
	dealHits := h.deps.Deals.Search(tenant, query)
	taskHits := h.deps.Tasks.Search(tenant, query)

	leadRows := make([]leads.Lead, 0, min(len(leadHits), maxPerType))
	for i, hit := range leadHits {
		if i >= maxPerType {
			break
		}
		leadRows = append(leadRows, hit)
	}

	companyRows := make([]companies.Company, 0, min(len(companyHits), maxPerType))
	for i, hit := range companyHits {
		if i >= maxPerType {
			break
		}
		companyRows = append(companyRows, hit)
	}

	contactRows := make([]contacts.Contact, 0, min(len(contactHits), maxPerType))
	for i, hit := range contactHits {
		if i >= maxPerType {
			break
		}
		contactRows = append(contactRows, hit)
	}

	dealRows := make([]deals.Deal, 0, min(len(dealHits), maxPerType))
	for i, hit := range dealHits {
		if i >= maxPerType {
			break
		}
		dealRows = append(dealRows, hit)
	}

	taskRows := make([]tasks.Task, 0, min(len(taskHits), maxPerType))
	for i, hit := range taskHits {
		if i >= maxPerType {
			break
		}
		taskRows = append(taskRows, hit)
	}

	total := len(leadRows) + len(companyRows) + len(contactRows) + len(dealRows) + len(taskRows)

	httputil.WriteJSON(w, http.StatusOK, map[string]any{
		"results": map[string]any{
			"leads":     leadRows,
			"companies": companyRows,
			"contacts":  contactRows,
			"deals":     dealRows,
			"tasks":     taskRows,
		},
		"meta": map[string]any{"query": query, "total": total},
	})
}

func emptyGroups() map[string]any {
	return map[string]any{
		"leads":     []leads.Lead{},
		"companies": []companies.Company{},
		"contacts":  []contacts.Contact{},
		"deals":     []deals.Deal{},
		"tasks":     []tasks.Task{},
	}
}
