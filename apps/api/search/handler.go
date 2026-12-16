// Package search implements the grouped global search across the CRM
// collections and the original leads: GET /api/search?q= fans one
// tenant-filtered query out over the per-entity stores (companies,
// contacts, deals, tasks) and pages of the leads store, merging the hits
// into one envelope ({results: {leads, companies, contacts, deals, tasks,
// total}, meta: {q, total}}). Each group carries at most maxSearchPerGroup
// hits so one broad query cannot balloon the response. Mounted behind
// auth.RequireAuth — the handler reads the verified JWT sub as the tenant
// id.
package search

import (
	"net/http"
	"strings"

	"github.com/webdevshayan/entityflow/apps/api/auth"
	"github.com/webdevshayan/entityflow/apps/api/companies"
	"github.com/webdevshayan/entityflow/apps/api/contacts"
	"github.com/webdevshayan/entityflow/apps/api/deals"
	"github.com/webdevshayan/entityflow/apps/api/internal/crmhttp"
	"github.com/webdevshayan/entityflow/apps/api/internal/httputil"
	"github.com/webdevshayan/entityflow/apps/api/leads"
	"github.com/webdevshayan/entityflow/apps/api/tasks"
)

// maxSearchPerGroup caps hits per group.
const maxSearchPerGroup = 5

// Deps carries the stores the global search fans out over. The four CRM
// families are the concrete in-memory stores: search scans them through
// their SearchScan accessors (insertion order, store lock held, capped at
// maxSearchPerGroup), which is exactly what the pre-split shared SearchCRM
// did — the Store interfaces' List methods return newest-first pages and
// cannot express that walk. Leads rides its own Store interface: the lead
// group is merged in by scanning newest-first pages.
type Deps struct {
	Leads     leads.Store
	Companies *companies.InMemoryStore
	Contacts  *contacts.InMemoryStore
	Deals     *deals.InMemoryStore
	Tasks     *tasks.InMemoryStore
}

// searchHandler serves GET /api/search?q= across the CRM collections and
// the original leads, merging the two stores' hits into one envelope.
type searchHandler struct {
	deps Deps
}

// NewSearchHandler mounts the global search route. The lead group comes
// from the leads store so the results page can link back to the original
// entity rows.
func NewSearchHandler(deps Deps) http.Handler {
	h := &searchHandler{deps: deps}

	return http.HandlerFunc(h.handleSearch)
}

func (h *searchHandler) handleSearch(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query().Get("q")
	if len(query) > crmhttp.MaxQueryLen {
		crmhttp.WriteValidation(w)

		return
	}

	tenant := auth.Subject(r.Context())
	results := h.searchCRM(tenant, query)

	// Lead hits: the leads store lists newest-first pages, so scan up to
	// maxSearchPerGroup pages until the cap is reached — bounded by the
	// store's maxListLimit, never a full-table walk in the common case.
	if needle := strings.ToLower(strings.TrimSpace(query)); needle != "" {
		for page := 1; len(results.Leads) < maxSearchPerGroup && page <= crmhttp.MaxLimit; page++ {
			items, total, err := h.deps.Leads.List(tenant, page, crmhttp.MaxLimit)
			if err != nil || len(items) == 0 {
				break
			}
			for _, lead := range items {
				if len(results.Leads) >= maxSearchPerGroup {
					break
				}
				if crmhttp.ContainsAny(needle, lead.Name, lead.Company, lead.Email, lead.Notes) {
					results.Leads = append(results.Leads, SearchHit{
						ID: lead.ID, Name: lead.Name, Subtitle: lead.Company, Href: "/leads/" + lead.ID,
					})
				}
			}
			if page*crmhttp.MaxLimit >= total {
				break
			}
		}
	}

	results.Total = len(results.Leads) + len(results.Companies) + len(results.Contacts) + len(results.Deals) + len(results.Tasks)

	httputil.WriteJSON(w, http.StatusOK, map[string]any{
		"results": results,
		"meta":    map[string]any{"q": query, "total": results.Total},
	})
}

// searchCRM runs a case-insensitive substring query across the tenant's
// companies, contacts, deals and tasks. Each group is capped at
// maxSearchPerGroup hits, scanning rows in insertion order under the
// stores' locks — the pre-split shared SearchCRM's exact semantics.
func (h *searchHandler) searchCRM(tenantID, query string) SearchResults {
	needle := strings.ToLower(strings.TrimSpace(query))
	results := SearchResults{
		Leads:     []SearchHit{},
		Companies: []SearchHit{},
		Contacts:  []SearchHit{},
		Deals:     []SearchHit{},
		Tasks:     []SearchHit{},
	}
	if needle == "" {
		return results
	}

	for _, company := range h.deps.Companies.SearchScan(tenantID, func(company companies.Company) bool {
		return crmhttp.ContainsAny(needle, company.Name, company.Domain, company.Industry)
	}, maxSearchPerGroup) {
		results.Companies = append(results.Companies, SearchHit{
			ID: company.ID, Name: company.Name, Subtitle: company.Domain, Href: "/companies/" + company.ID,
		})
	}
	for _, contact := range h.deps.Contacts.SearchScan(tenantID, func(contact contacts.Contact) bool {
		return crmhttp.ContainsAny(needle, contact.Name, contact.Email, contact.Title)
	}, maxSearchPerGroup) {
		results.Contacts = append(results.Contacts, SearchHit{
			ID: contact.ID, Name: contact.Name, Subtitle: contact.Email, Href: "/contacts/" + contact.ID,
		})
	}
	for _, deal := range h.deps.Deals.SearchScan(tenantID, func(deal deals.Deal) bool {
		return crmhttp.ContainsAny(needle, deal.Name, string(deal.Stage))
	}, maxSearchPerGroup) {
		results.Deals = append(results.Deals, SearchHit{
			ID: deal.ID, Name: deal.Name, Subtitle: string(deal.Stage), Href: "/deals?deal=" + deal.ID,
		})
	}
	for _, task := range h.deps.Tasks.SearchScan(tenantID, func(task tasks.Task) bool {
		return crmhttp.ContainsAny(needle, task.Subject, task.Notes, task.AssignedTo)
	}, maxSearchPerGroup) {
		results.Tasks = append(results.Tasks, SearchHit{
			ID: task.ID, Name: task.Subject, Subtitle: string(task.Type), Href: "/tasks",
		})
	}

	results.Total = len(results.Leads) + len(results.Companies) + len(results.Contacts) + len(results.Deals) + len(results.Tasks)

	return results
}
