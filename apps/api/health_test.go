package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/webdevshayan/entityflow/apps/api/leads"
)

// TestHealthHandler is table-driven: one row per behavior of /api/health.
func TestHealthHandler(t *testing.T) {
	tests := []struct {
		name     string
		method   string
		target   string
		wantCode int
		wantBody string
	}{
		{
			name:     "GET /api/health returns 200 ok",
			method:   http.MethodGet,
			target:   "/api/health",
			wantCode: http.StatusOK,
			wantBody: `{"status":"ok"}`,
		},
		{
			name:     "POST /api/health is method not allowed",
			method:   http.MethodPost,
			target:   "/api/health",
			wantCode: http.StatusMethodNotAllowed,
		},
		{
			name:     "GET unknown api path is not found",
			method:   http.MethodGet,
			target:   "/api/nope",
			wantCode: http.StatusNotFound,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(tt.method, tt.target, nil)
			rec := httptest.NewRecorder()

			NewMux(nil, leads.NewInMemoryStore(), nil, nil, nil, nil, nil, nil, nil, "test-secret").ServeHTTP(rec, req)

			if rec.Code != tt.wantCode {
				t.Errorf("status = %d, want %d", rec.Code, tt.wantCode)
			}
			if tt.wantBody != "" && !strings.Contains(rec.Body.String(), tt.wantBody) {
				t.Errorf("body = %q, want it to contain %q", rec.Body.String(), tt.wantBody)
			}
		})
	}
}
