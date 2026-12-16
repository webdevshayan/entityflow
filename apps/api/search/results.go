package search

// SearchHit is one search result row: a lightweight projection ({id, name,
// subtitle}) so the results page can link through to the owning entity.
type SearchHit struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Subtitle string `json:"subtitle"`
	Href     string `json:"href"`
}

// SearchResults is the grouped search payload over the CRM collections.
// Each group carries at most maxSearchPerGroup hits so one broad query
// cannot balloon the response. Lead hits are merged in by the handler,
// which owns the leads-store composition.
type SearchResults struct {
	Leads     []SearchHit `json:"leads"`
	Companies []SearchHit `json:"companies"`
	Contacts  []SearchHit `json:"contacts"`
	Deals     []SearchHit `json:"deals"`
	Tasks     []SearchHit `json:"tasks"`
	Total     int         `json:"total"`
}
