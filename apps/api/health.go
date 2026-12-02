package main

import (
	"encoding/json"
	"net/http"
)

// writeJSON sends v as JSON with the given status code. One envelope for the
// whole API so clients get a consistent Content-Type everywhere.
func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

// HealthHandler serves GET /api/health — liveness for the quality gate and
// uptime checks. It stays outside auth middleware on purpose: it must answer
// before anything else is configured.
func HealthHandler(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}
