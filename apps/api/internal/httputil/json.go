// Package httputil holds small shared HTTP helpers for the EntityFlow API.
package httputil

import (
	"encoding/json"
	"net/http"
)

// WriteJSON sends v as JSON with the given status code. One envelope for the
// whole API so clients get a consistent Content-Type everywhere.
func WriteJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}
