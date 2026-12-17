package search

// Hit is one search result row: a lightweight projection ({id, name,
// subtitle}) so the results page can link through to the owning entity.
type Hit struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Subtitle string `json:"subtitle"`
	Href     string `json:"href"`
}

// Results is the grouped search payload over the CRM collections.
// Each group carries at most maxSearchPerGroup hits so one broad query
// cannot balloon the response. Lead hits are merged in by the handler,
// which owns the leads-store composition.
type Results struct {
	Leads     []Hit `json:"leads"`
	Companies []Hit `json:"companies"`
	Contacts  []Hit `json:"contacts"`
	Deals     []Hit `json:"deals"`
	Tasks     []Hit `json:"tasks"`
	Total     int   `json:"total"`
}
