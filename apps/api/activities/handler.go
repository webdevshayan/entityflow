package activities

import (
	"net/http"
	"strconv"

	"github.com/webdevshayan/entityflow/apps/api/auth"
	"github.com/webdevshayan/entityflow/apps/api/internal/httputil"
)

// maxLimit caps page size.
const maxLimit = 100

type activitiesHandler struct {
	store Store
}

// NewActivitiesHandler mounts the read-only tenant-scoped activity feed.
// Must sit behind auth.RequireAuth: the handler reads the verified JWT sub
// as the tenant id.
func NewActivitiesHandler(store Store) http.Handler {
	h := &activitiesHandler{store: store}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/activities", h.handleList)
	mux.HandleFunc("GET /api/activities/entity/{entity_id}", h.handleListByEntity)

	return mux
}

// handleList returns one page of the tenant's feed, newest first.
func (h *activitiesHandler) handleList(w http.ResponseWriter, r *http.Request) {
	page, limit := pageParams(r)

	items, total, err := h.store.List(auth.Subject(r.Context()), page, limit)
	if err != nil {
		httputil.WriteJSON(w, http.StatusInternalServerError,
			map[string]string{"error": "internal_error"})
		return
	}

	httputil.WriteJSON(w, http.StatusOK, map[string]any{
		"data": items,
		"meta": map[string]int{"page": page, "limit": limit, "total": total},
	})
}

// handleListByEntity returns the feed for one entity; the optional
// ?entity_type query disambiguates id collisions across entity families.
func (h *activitiesHandler) handleListByEntity(w http.ResponseWriter, r *http.Request) {
	entityID := r.PathValue("entity_id")
	entityType := r.URL.Query().Get("entity_type")

	items := h.store.ListByEntity(auth.Subject(r.Context()), entityType, entityID)
	if items == nil {
		items = []Activity{}
	}

	httputil.WriteJSON(w, http.StatusOK, map[string]any{
		"data": items,
		"meta": map[string]int{"page": 1, "limit": maxLimit, "total": len(items)},
	})
}

func pageParams(r *http.Request) (page, limit int) {
	page, _ = strconv.Atoi(r.URL.Query().Get("page"))
	limit, _ = strconv.Atoi(r.URL.Query().Get("limit"))
	if page < 1 {
		page = 1
	}
	if limit < 1 || limit > maxLimit {
		limit = 50
	}

	return page, limit
}
