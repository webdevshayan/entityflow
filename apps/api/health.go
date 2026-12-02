package main

import (
	"net/http"

	"github.com/webdevshayan/entityflow/apps/api/internal/httputil"
)

// HealthHandler serves GET /api/health — liveness for the quality gate and
// uptime checks. It stays outside auth middleware on purpose: it must answer
// before anything else is configured.
func HealthHandler(w http.ResponseWriter, _ *http.Request) {
	httputil.WriteJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}
