package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"golang.org/x/crypto/bcrypt"

	"github.com/webdevshayan/entityflow/apps/api/auth"
	"github.com/webdevshayan/entityflow/apps/api/internal/llm"
	"github.com/webdevshayan/entityflow/apps/api/leads"
)

const wiringSecret = "wiring-test-secret"

func signHS256(t *testing.T, secret, subject string) string {
	t.Helper()

	claims := jwt.RegisteredClaims{
		Subject:   subject,
		ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour)),
	}
	signed, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte(secret))
	if err != nil {
		t.Fatalf("sign token: %v", err)
	}

	return signed
}

// stubProvider keeps the wiring test honest without any real LLM call: the
// protection cases below never reach the chat handler.
type stubProvider struct{}

func (stubProvider) Complete(_ context.Context, _ []llm.Message, _ string) (string, error) {
	return "ok", nil
}

// TestAuthMiddlewareRoutes: /api/health and /api/auth/* are public; every
// other /api route requires a valid JWT.
func TestAuthMiddlewareRoutes(t *testing.T) {
	store := auth.NewInMemoryUserStore()

	hash, err := bcrypt.GenerateFromPassword([]byte("correct horse battery"), 10)
	if err != nil {
		t.Fatalf("hash password: %v", err)
	}
	user, err := store.CreateUser("ada@example.com", string(hash))
	if err != nil {
		t.Fatalf("seed user: %v", err)
	}

	handler := NewMux(store, leads.NewInMemoryStore(), stubProvider{}, wiringSecret)

	tests := []struct {
		name   string
		method string
		target string
		token  string
		body   string
		want   int
	}{
		{
			name: "health is public", method: http.MethodGet, target: "/api/health",
			want: http.StatusOK,
		},
		{
			name: "register is public", method: http.MethodPost, target: "/api/auth/register",
			body: `{"email":"new@example.com","password":"correct horse battery"}`,
			want: http.StatusCreated,
		},
		{
			name: "login is public", method: http.MethodPost, target: "/api/auth/login",
			body: `{"email":"ada@example.com","password":"correct horse battery"}`,
			want: http.StatusOK,
		},
		{
			name: "protected route rejects missing token", method: http.MethodGet, target: "/api/leads",
			want: http.StatusUnauthorized,
		},
		{
			name: "protected route rejects garbage token", method: http.MethodGet, target: "/api/leads",
			token: "Bearer garbage", want: http.StatusUnauthorized,
		},
		{
			name: "protected route rejects wrong-secret token", method: http.MethodGet, target: "/api/leads",
			token: "Bearer " + signHS256(t, "another-secret", user.ID), want: http.StatusUnauthorized,
		},
		{
			name: "protected route accepts valid token", method: http.MethodGet, target: "/api/leads",
			token: "Bearer " + signHS256(t, wiringSecret, user.ID), want: http.StatusOK,
		},
		{
			name: "upload route rejects missing token", method: http.MethodPost, target: "/api/leads/upload",
			want: http.StatusUnauthorized,
		},
		{
			name: "resolve route rejects missing token", method: http.MethodPost, target: "/api/resolve",
			want: http.StatusUnauthorized,
		},
		{
			name: "chat rejects missing token", method: http.MethodPost, target: "/api/chat",
			body: `{"message":"hello"}`,
			want: http.StatusUnauthorized,
		},
		{
			name: "chat rejects garbage token", method: http.MethodPost, target: "/api/chat",
			body: `{"message":"hello"}`, token: "Bearer garbage",
			want: http.StatusUnauthorized,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(tt.method, tt.target, strings.NewReader(tt.body))
			if tt.token != "" {
				req.Header.Set("Authorization", tt.token)
			}
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if rec.Code != tt.want {
				t.Errorf("status = %d, want %d", rec.Code, tt.want)
			}
		})
	}
}

// TestExpensiveRoutesRateLimited: the CSV upload endpoint and the LLM resolve
// endpoint are per-client rate limited — the issue #13 hardening must cover
// the expensive routes too, not just login. The budget comes from env so the
// test can pin it at one request per window.
func TestExpensiveRoutesRateLimited(t *testing.T) {
	t.Setenv("UPLOAD_RATE_LIMIT", "1")
	t.Setenv("UPLOAD_RATE_LIMIT_WINDOW", "1m")
	t.Setenv("RESOLVE_RATE_LIMIT", "1")
	t.Setenv("RESOLVE_RATE_LIMIT_WINDOW", "1m")

	store := auth.NewInMemoryUserStore()
	hash, err := bcrypt.GenerateFromPassword([]byte("correct horse battery"), 10)
	if err != nil {
		t.Fatalf("hash password: %v", err)
	}
	user, err := store.CreateUser("ada@example.com", string(hash))
	if err != nil {
		t.Fatalf("seed user: %v", err)
	}

	handler := NewMux(store, leads.NewInMemoryStore(), stubProvider{}, wiringSecret)
	token := "Bearer " + signHS256(t, wiringSecret, user.ID)

	for _, path := range []string{"/api/resolve", "/api/leads/upload"} {
		t.Run(path, func(t *testing.T) {
			doPost := func() *httptest.ResponseRecorder {
				req := httptest.NewRequest(http.MethodPost, path, strings.NewReader("{}"))
				req.Header.Set("Authorization", token)
				req.Header.Set("Content-Type", "application/json")
				req.Header.Set("X-Forwarded-For", "203.0.113.7")
				rec := httptest.NewRecorder()
				handler.ServeHTTP(rec, req)
				return rec
			}

			first := doPost()
			if first.Code == http.StatusTooManyRequests {
				t.Fatalf("first request to %s must be within budget, got 429", path)
			}

			second := doPost()
			if second.Code != http.StatusTooManyRequests {
				t.Fatalf("second request to %s must be 429 once the budget is exhausted, got %d", path, second.Code)
			}
			if second.Header().Get("Retry-After") == "" {
				t.Fatal("the 429 response must carry a Retry-After hint")
			}
		})
	}
}
