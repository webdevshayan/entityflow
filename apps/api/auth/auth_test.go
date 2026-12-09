package auth

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"golang.org/x/crypto/bcrypt"

	"github.com/webdevshayan/entityflow/apps/api/internal/limiter"
)

const testSecret = "test-signing-secret"

func postJSON(t *testing.T, handler http.Handler, target, body string) *httptest.ResponseRecorder {
	t.Helper()

	req := httptest.NewRequest(http.MethodPost, target, strings.NewReader(body))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	return rec
}

func seedUser(t *testing.T, store UserStore, email, password string) User {
	t.Helper()

	hash, err := bcrypt.GenerateFromPassword([]byte(password), 10)
	if err != nil {
		t.Fatalf("hash password: %v", err)
	}

	user, err := store.CreateUser(email, string(hash))
	if err != nil {
		t.Fatalf("seed user: %v", err)
	}

	return user
}

func signToken(t *testing.T, secret, subject string, expiresIn time.Duration) string {
	t.Helper()

	claims := jwt.RegisteredClaims{
		Subject:   subject,
		ExpiresAt: jwt.NewNumericDate(time.Now().Add(expiresIn)),
	}
	signed, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte(secret))
	if err != nil {
		t.Fatalf("sign token: %v", err)
	}

	return signed
}

// TestAuthRegisterGenericSuccess: 201 with exactly {"status":"created"} —
// no id, no email echo, no plaintext and no hash fields. Keeping the success
// response minimal lets the duplicate-email path below answer identically
// (security flaw #19).
func TestAuthRegisterGenericSuccess(t *testing.T) {
	handler := NewAuthHandler(NewInMemoryUserStore(), testSecret)

	rec := postJSON(t, handler, "/api/auth/register", `{"email":"ada@example.com","password":"correct horse battery"}`)

	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201", rec.Code)
	}
	if got, want := strings.TrimSpace(rec.Body.String()), `{"status":"created"}`; got != want {
		t.Errorf("body = %q, want %q", got, want)
	}
	if strings.Contains(rec.Body.String(), "correct horse battery") {
		t.Error("response leaks the plaintext password")
	}
}

// TestAuthRegisterStoresBcryptHash: the stored value is not the plaintext and
// verifies as a bcrypt hash of it.
func TestAuthRegisterStoresBcryptHash(t *testing.T) {
	store := NewInMemoryUserStore()
	handler := NewAuthHandler(store, testSecret)

	rec := postJSON(t, handler, "/api/auth/register", `{"email":"ada@example.com","password":"correct horse battery"}`)

	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201", rec.Code)
	}
	user, found := store.UserByEmail("ada@example.com")
	if !found {
		t.Fatal("user was not stored")
	}
	if user.PasswordHash == "" {
		t.Fatal("no password hash stored")
	}
	if user.PasswordHash == "correct horse battery" {
		t.Fatal("plaintext password was stored")
	}
	if err := bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte("correct horse battery")); err != nil {
		t.Errorf("stored value is not a bcrypt hash of the password: %v", err)
	}
}

// TestAuthRegisterDuplicateEmail: a second registration with the same email
// is INDISTINGUISHABLE from the first — same 201, same body — so an attacker
// cannot enumerate registered addresses (security flaw #19).
func TestAuthRegisterDuplicateEmail(t *testing.T) {
	store := NewInMemoryUserStore()
	seedUser(t, store, "ada@example.com", "correct horse battery")
	handler := NewAuthHandler(store, testSecret)

	recFresh := postJSON(t, handler, "/api/auth/register", `{"email":"grace@example.com","password":"another good password"}`)
	recDup := postJSON(t, handler, "/api/auth/register", `{"email":"ada@example.com","password":"another good password"}`)

	if recFresh.Code != http.StatusCreated {
		t.Fatalf("fresh registration status = %d, want 201", recFresh.Code)
	}
	if recDup.Code != recFresh.Code {
		t.Errorf("duplicate registration status = %d, want %d — enumeration leak", recDup.Code, recFresh.Code)
	}
	if got := strings.TrimSpace(recDup.Body.String()); got != strings.TrimSpace(recFresh.Body.String()) {
		t.Errorf("duplicate body = %q, want identical %q — enumeration leak", got, strings.TrimSpace(recFresh.Body.String()))
	}
	if strings.Contains(recDup.Body.String(), "email_taken") {
		t.Error("duplicate registration reveals email_taken — enumeration leak")
	}
}

// TestAuthRegisterInvalidRequests: malformed or missing bodies, invalid
// emails, weak passwords and over-cap inputs are all 422.
func TestAuthRegisterInvalidRequests(t *testing.T) {
	tests := []struct {
		name string
		body string
	}{
		{name: "malformed json", body: `{"email":`},
		{name: "missing email", body: `{"password":"correct horse battery"}`},
		{name: "missing password", body: `{"email":"ada@example.com"}`},
		{name: "invalid email", body: `{"email":"not-an-email","password":"correct horse battery"}`},
		{name: "short password", body: `{"email":"ada@example.com","password":"123"}`},
		{name: "oversize password", body: `{"email":"ada@example.com","password":"` + strings.Repeat("a", 73) + `"}`},
		{name: "oversize email", body: `{"email":"` + strings.Repeat("a", 400) + `@example.com","password":"correct horse battery"}`},
	}

	handler := NewAuthHandler(NewInMemoryUserStore(), testSecret)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := postJSON(t, handler, "/api/auth/register", tt.body)
			if rec.Code != http.StatusUnprocessableEntity {
				t.Errorf("status = %d, want 422", rec.Code)
			}
		})
	}
}

// TestAuthLoginReturnsVerifiableJWT: 200 + an HS256 token that verifies with
// the secret, whose sub is the user id and whose exp is set and in the future.
func TestAuthLoginReturnsVerifiableJWT(t *testing.T) {
	store := NewInMemoryUserStore()
	user := seedUser(t, store, "ada@example.com", "correct horse battery")
	handler := NewAuthHandler(store, testSecret)

	rec := postJSON(t, handler, "/api/auth/login", `{"email":"ada@example.com","password":"correct horse battery"}`)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	var body map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("response is not a JSON object: %v", err)
	}
	if body["token"] == "" {
		t.Fatal("response is missing the token")
	}

	parsed, err := jwt.Parse(body["token"], func(*jwt.Token) (any, error) { return []byte(testSecret), nil },
		jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}))
	if err != nil || !parsed.Valid {
		t.Fatalf("token does not verify with JWT_SECRET: %v", err)
	}
	claims, ok := parsed.Claims.(jwt.MapClaims)
	if !ok {
		t.Fatal("token claims are not MapClaims")
	}
	sub, err := claims.GetSubject()
	if err != nil || sub != user.ID {
		t.Errorf("token sub = %q, want user id %q", sub, user.ID)
	}
	exp, err := claims.GetExpirationTime()
	if err != nil || exp == nil {
		t.Fatal("token exp is not set")
	}
	if !exp.After(time.Now()) {
		t.Error("token exp is not in the future")
	}
}

// TestAuthLoginGenericErrors: wrong password and unknown email both yield the
// exact same 401 body — no user enumeration.
func TestAuthLoginGenericErrors(t *testing.T) {
	store := NewInMemoryUserStore()
	seedUser(t, store, "ada@example.com", "correct horse battery")
	handler := NewAuthHandler(store, testSecret)

	recWrongPassword := postJSON(t, handler, "/api/auth/login", `{"email":"ada@example.com","password":"not the password"}`)
	recUnknownEmail := postJSON(t, handler, "/api/auth/login", `{"email":"nobody@example.com","password":"correct horse battery"}`)

	if recWrongPassword.Code != http.StatusUnauthorized {
		t.Errorf("wrong password status = %d, want 401", recWrongPassword.Code)
	}
	if recUnknownEmail.Code != http.StatusUnauthorized {
		t.Errorf("unknown email status = %d, want 401", recUnknownEmail.Code)
	}
	if got, want := strings.TrimSpace(recWrongPassword.Body.String()), `{"error":"invalid_credentials"}`; got != want {
		t.Errorf("wrong password body = %q, want %q", got, want)
	}
	if recWrongPassword.Body.String() != recUnknownEmail.Body.String() {
		t.Error("unknown email body differs from wrong password body — user enumeration leak")
	}
}

// seededTestHash is generated at init — no credential literal lives in
// this file (gosec G101), and these seeded users never log in through it.
var seededTestHash = func() string {
	h, _ := bcrypt.GenerateFromPassword([]byte("seed-only-password"), bcrypt.MinCost)
	return string(h)
}()

// TestAuthRequireAuth: requests without a valid, unexpired Bearer token
// signed with the secret never reach the wrapped handler.
func TestAuthRequireAuth(t *testing.T) {
	next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	store := NewInMemoryUserStore()
	if err := store.AddUser(User{ID: "u1", Email: "u1@test.local", PasswordHash: seededTestHash, Role: RoleMember}); err != nil {
		t.Fatalf("seed u1: %v", err)
	}
	protected := RequireAuth(store, testSecret)(next)

	tests := []struct {
		name string
		auth string
		want int
	}{
		{name: "missing header", auth: "", want: http.StatusUnauthorized},
		{name: "non-bearer scheme", auth: "Token abc", want: http.StatusUnauthorized},
		{name: "garbage token", auth: "Bearer garbage", want: http.StatusUnauthorized},
		{name: "wrong-secret token", auth: "Bearer " + signToken(t, "other-secret", "u1", time.Hour), want: http.StatusUnauthorized},
		{name: "expired token", auth: "Bearer " + signToken(t, testSecret, "u1", -time.Hour), want: http.StatusUnauthorized},
		{name: "valid token", auth: "Bearer " + signToken(t, testSecret, "u1", time.Hour), want: http.StatusOK},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/api/leads", nil)
			if tt.auth != "" {
				req.Header.Set("Authorization", tt.auth)
			}
			rec := httptest.NewRecorder()
			protected.ServeHTTP(rec, req)
			if rec.Code != tt.want {
				t.Errorf("status = %d, want %d", rec.Code, tt.want)
			}
		})
	}
}

// TestUserStoreBounded: the in-memory user store refuses to grow past
// maxUsers — unauthenticated registration must not exhaust process memory.
func TestUserStoreBounded(t *testing.T) {
	store := NewInMemoryUserStore()

	for i := 0; i < maxUsers; i++ {
		email := fmt.Sprintf("user-%d@example.com", i)
		if _, err := store.CreateUser(email, "$2a$10$dummyhashdummyhashdummyhashdummyhashdummyhashdummy"); err != nil {
			t.Fatalf("create user %d failed early: %v", i+1, err)
		}
	}

	if _, err := store.CreateUser("one-too-many@example.com", "$2a$10$dummyhashdummyhashdummyhashdummyhashdummyhashdummy"); err != ErrUserStoreFull {
		t.Errorf("over-cap create err = %v, want ErrUserStoreFull", err)
	}
}

// TestLoginLimiterKeysOnForwardedClientIP: the login limiter buckets on the
// platform-forwarded client IP, not on RemoteAddr — behind Vercel every
// request shares the proxy's RemoteAddr, so keying on it would rate limit
// the whole platform as one client (verified against vercel.com/docs/
// headers/request-headers: the platform overwrites the forwarded headers
// with the client's public IP, so they are safe to bucket on).
func TestLoginLimiterKeysOnForwardedClientIP(t *testing.T) {
	budget := limiter.NewAt(1, time.Minute, nil)
	handler := NewAuthHandlerWithLimiter(NewInMemoryUserStore(), testSecret, budget)

	login := func(forwarded string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/auth/login",
			strings.NewReader(`{"email":"ada@example.com","password":"wrong password"}`))
		if forwarded != "" {
			req.Header.Set("X-Forwarded-For", forwarded)
		}

		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)

		return rec
	}

	if rec := login("198.51.100.7"); rec.Code != http.StatusUnauthorized {
		t.Fatalf("first client status = %d, want 401", rec.Code)
	}
	// Same RemoteAddr (the httptest default), different forwarded client:
	// its own budget, not a shared 429.
	if rec := login("203.0.113.9"); rec.Code != http.StatusUnauthorized {
		t.Fatalf("second client status = %d, want 401 (own budget)", rec.Code)
	}
	if rec := login("198.51.100.7, 10.0.0.1"); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("exhausted client status = %d, want 429 (leftmost IP buckets)", rec.Code)
	}
	// No forwarded header falls back to RemoteAddr — the local-run path.
	if rec := login(""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("RemoteAddr fallback status = %d, want 401 (own budget)", rec.Code)
	}
}
