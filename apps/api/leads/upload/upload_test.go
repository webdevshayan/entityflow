package upload_test

import (
	"golang.org/x/crypto/bcrypt"

	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/webdevshayan/entityflow/apps/api/auth"
	"github.com/webdevshayan/entityflow/apps/api/leads"
	"github.com/webdevshayan/entityflow/apps/api/leads/upload"
)

const testSecret = "test-signing-secret"

// mounted returns the handler under test: the real auth middleware in front
// of the real upload handler, sharing one store the tests can inspect.
func mounted(t *testing.T) (http.Handler, *leads.InMemoryStore) {
	t.Helper()

	store := leads.NewInMemoryStore()

	return auth.RequireAuth(testUsers, testSecret)(upload.NewHandler(store, nil)), store
}

// testUsers backs RequireAuth in this package's tests: the middleware
// re-loads the identity per request, so every synthetic subject signs its
// token only after a matching user row exists.
var testUsers = auth.NewInMemoryUserStore()

// seededTestHash is generated at init — no credential literal lives in
// this file (gosec G101), and these seeded users never log in through it.
var seededTestHash = func() string {
	h, _ := bcrypt.GenerateFromPassword([]byte("seed-only-password"), bcrypt.MinCost)
	return string(h)
}()

// ensureTestUser seeds the user a test token names (lazy, idempotent).
func ensureTestUser(t *testing.T, subject string) {
	t.Helper()

	if _, ok := testUsers.UserByID(subject); ok {
		return
	}
	if err := testUsers.AddUser(auth.User{
		ID: subject, Email: subject + "@test.local", PasswordHash: seededTestHash, Role: auth.RoleMember,
	}); err != nil {
		t.Fatalf("seed test user %s: %v", subject, err)
	}
}

func signToken(t *testing.T, subject string) string {
	t.Helper()
	ensureTestUser(t, subject)

	claims := jwt.RegisteredClaims{
		Subject:   subject,
		ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour)),
	}
	signed, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte(testSecret))
	if err != nil {
		t.Fatalf("sign token: %v", err)
	}

	return signed
}

// uploadCSV posts a multipart request with the payload as the "file" part.
func uploadCSV(t *testing.T, handler http.Handler, token string, payload []byte) *httptest.ResponseRecorder {
	t.Helper()

	var buf bytes.Buffer
	writer := multipart.NewWriter(&buf)
	part, err := writer.CreateFormFile("file", "leads.csv")
	if err != nil {
		t.Fatalf("create form file: %v", err)
	}
	if _, err := part.Write(payload); err != nil {
		t.Fatalf("write payload: %v", err)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("close multipart writer: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/api/leads/upload", &buf)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	return rec
}

// importReport mirrors the 201 response envelope.
type importReport struct {
	Imported int `json:"imported"`
	Skipped  []struct {
		Row    int    `json:"row"`
		Reason string `json:"reason"`
	} `json:"skipped"`
}

func decodeReport(t *testing.T, rec *httptest.ResponseRecorder) importReport {
	t.Helper()

	var report importReport
	if err := json.Unmarshal(rec.Body.Bytes(), &report); err != nil {
		t.Fatalf("response is not an import report: %v (%s)", err, rec.Body.String())
	}

	return report
}

func totalFor(t *testing.T, store *leads.InMemoryStore, tenant string) int {
	t.Helper()

	_, total, err := store.List(tenant, 1, 100)
	if err != nil {
		t.Fatalf("list store: %v", err)
	}

	return total
}

// TestUploadRequireAuth: without a JWT the route answers 401 invalid_token.
func TestUploadRequireAuth(t *testing.T) {
	handler, _ := mounted(t)

	rec := uploadCSV(t, handler, "", []byte("name,email\nA,a@x.com\n"))

	if rec.Code != http.StatusUnauthorized {
		t.Errorf("status = %d, want 401", rec.Code)
	}
	if got := strings.TrimSpace(rec.Body.String()); got != `{"error":"invalid_token"}` {
		t.Errorf("body = %q, want {\"error\":\"invalid_token\"}", got)
	}
}

// TestUploadImportsValidCSVAndScopesTenant: 201 with the import report, rows
// persisted as leads owned by the JWT subject.
func TestUploadImportsValidCSVAndScopesTenant(t *testing.T) {
	handler, store := mounted(t)
	token := signToken(t, "tenant-a")

	csv := "name,email,company,notes\n" +
		"Alice,alice@x.com,Acme,q1 renewal\n" +
		"Bob,bob@x.com,Bob Co,webinar signup\n"
	rec := uploadCSV(t, handler, token, []byte(csv))

	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201 (body: %s)", rec.Code, rec.Body.String())
	}
	report := decodeReport(t, rec)
	if report.Imported != 2 {
		t.Errorf("imported = %d, want 2", report.Imported)
	}
	if len(report.Skipped) != 0 {
		t.Errorf("skipped = %v, want empty", report.Skipped)
	}

	items, total, err := store.List("tenant-a", 1, 100)
	if err != nil {
		t.Fatalf("list store: %v", err)
	}
	if total != 2 {
		t.Fatalf("stored rows = %d, want 2", total)
	}
	first := leads.Lead{}
	for _, item := range items {
		if item.Name == "Alice" {
			first = item
			break
		}
	}
	if first.Name != "Alice" {
		t.Fatalf("Alice row not stored: %+v", items)
	}
	if first.TenantID != "tenant-a" {
		t.Errorf("TenantID = %q, want tenant-a (the JWT sub)", first.TenantID)
	}
	if first.Name != "Alice" || first.Company != "Acme" || first.Email != "alice@x.com" || first.Notes != "q1 renewal" {
		t.Errorf("stored lead = %+v, want the Alice row", first)
	}
	if got := totalFor(t, store, "tenant-b"); got != 0 {
		t.Errorf("tenant-b rows = %d, want 0 — upload leaked across tenants", got)
	}
}

// TestUploadHeaderValidationRollsBack: a missing or misspelled required
// column is a 422 naming the missing headers, and nothing is persisted.
func TestUploadHeaderValidationRollsBack(t *testing.T) {
	token := signToken(t, "tenant-a")

	tests := []struct {
		name    string
		headers string
		want    string
	}{
		{name: "missing email column", headers: "name,company", want: "email"},
		{name: "misspelled name column", headers: "naem,email", want: "name"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			handler, store := mounted(t)
			if _, err := store.Create(leads.Lead{TenantID: "tenant-a", Name: "Seed", Email: "seed@x.com"}); err != nil {
				t.Fatalf("seed store: %v", err)
			}
			before := totalFor(t, store, "tenant-a")

			rec := uploadCSV(t, handler, token, []byte(tt.headers+"\nX,x@x.com\n"))

			if rec.Code != http.StatusUnprocessableEntity {
				t.Fatalf("status = %d, want 422 (body: %s)", rec.Code, rec.Body.String())
			}
			var body struct {
				Error   string   `json:"error"`
				Missing []string `json:"missing"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatalf("response is not a JSON object: %v", err)
			}
			if body.Error != "missing_headers" {
				t.Errorf("error = %q, want missing_headers", body.Error)
			}
			found := false
			for _, m := range body.Missing {
				if m == tt.want {
					found = true
				}
			}
			if !found {
				t.Errorf("missing = %v, want it to contain %q", body.Missing, tt.want)
			}
			if after := totalFor(t, store, "tenant-a"); after != before {
				t.Errorf("rows after failed upload = %d, want %d — rollback failed", after, before)
			}
		})
	}
}

// TestUploadSizeCapRejectedBeforeParse: a file over the 5 MB cap is a 413
// even when its content is not valid CSV at all — size is checked on the
// stream before any parsing.
func TestUploadSizeCapRejectedBeforeParse(t *testing.T) {
	handler, store := mounted(t)
	token := signToken(t, "tenant-a")

	oversize := bytes.Repeat([]byte("x"), 5<<20+1) // 5 MB + 1 of non-CSV garbage

	rec := uploadCSV(t, handler, token, oversize)

	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d, want 413", rec.Code)
	}
	if got := strings.TrimSpace(rec.Body.String()); got != `{"error":"file_too_large"}` {
		t.Errorf("body = %q, want {\"error\":\"file_too_large\"}", got)
	}
	if got := totalFor(t, store, "tenant-a"); got != 0 {
		t.Errorf("rows after oversize upload = %d, want 0", got)
	}
}

// TestUploadEmptyFileRejected: a zero-byte file and a header-only file are
// both 422 with nothing persisted.
func TestUploadEmptyFileRejected(t *testing.T) {
	token := signToken(t, "tenant-a")

	tests := []struct {
		name    string
		payload string
	}{
		{name: "zero bytes", payload: ""},
		{name: "headers only", payload: "name,email\n"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			handler, store := mounted(t)

			rec := uploadCSV(t, handler, token, []byte(tt.payload))

			if rec.Code != http.StatusUnprocessableEntity {
				t.Fatalf("status = %d, want 422 (body: %s)", rec.Code, rec.Body.String())
			}
			var body struct {
				Error string `json:"error"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatalf("response is not a JSON object: %v", err)
			}
			if body.Error != "empty_file" {
				t.Errorf("error = %q, want empty_file", body.Error)
			}
			if got := totalFor(t, store, "tenant-a"); got != 0 {
				t.Errorf("rows after empty upload = %d, want 0", got)
			}
		})
	}
}

// TestUploadSkipsMalformedRowsAndImportsRest: bad rows land in the skip
// report with their 1-based file line numbers (header is row 1) and a
// reason; valid rows around them still import.
func TestUploadSkipsMalformedRowsAndImportsRest(t *testing.T) {
	handler, store := mounted(t)
	token := signToken(t, "tenant-a")

	csv := "name,email,company\n" + // row 1: header
		"Alice,alice@x.com,Acme\n" + // row 2: imports
		",bob@x.com,Bob Co\n" + // row 3: missing name
		"Carol,not-an-email,Carol LLC\n" + // row 4: invalid email
		"Dave,dave@x.com\n" + // row 5: wrong field count
		"Eve,eve@x.com,Eve LLC\n" // row 6: imports
	rec := uploadCSV(t, handler, token, []byte(csv))

	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201 (body: %s)", rec.Code, rec.Body.String())
	}
	report := decodeReport(t, rec)
	if report.Imported != 2 {
		t.Errorf("imported = %d, want 2", report.Imported)
	}
	if got, want := totalFor(t, store, "tenant-a"), 2; got != want {
		t.Fatalf("stored rows = %d, want %d", got, want)
	}
	if len(report.Skipped) != 3 {
		t.Fatalf("skipped = %v, want 3 entries", report.Skipped)
	}
	wantRows := map[int]bool{3: true, 4: true, 5: true}
	for _, s := range report.Skipped {
		if !wantRows[s.Row] {
			t.Errorf("skipped row %d, want one of %v", s.Row, wantRows)
			continue
		}
		wantRows[s.Row] = false
		if s.Reason == "" {
			t.Errorf("skipped row %d has an empty reason", s.Row)
		}
	}
}

// TestUploadDuplicateEmailWithinUpload: the same email twice in one upload
// imports once and reports the later row as skipped — case-insensitively,
// never silently merged.
func TestUploadDuplicateEmailWithinUpload(t *testing.T) {
	handler, store := mounted(t)
	token := signToken(t, "tenant-a")

	csv := "name,email,company\n" +
		"Frank,frank@x.com,Frank Co\n" +
		"Frankie,FRANK@X.COM,Other Co\n"
	rec := uploadCSV(t, handler, token, []byte(csv))

	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201 (body: %s)", rec.Code, rec.Body.String())
	}
	report := decodeReport(t, rec)
	if report.Imported != 1 {
		t.Errorf("imported = %d, want 1", report.Imported)
	}
	if len(report.Skipped) != 1 {
		t.Fatalf("skipped = %v, want exactly one entry", report.Skipped)
	}
	if report.Skipped[0].Row != 3 {
		t.Errorf("skipped row = %d, want 3", report.Skipped[0].Row)
	}
	if !strings.Contains(report.Skipped[0].Reason, "duplicate") {
		t.Errorf("reason = %q, want it to mention duplicate", report.Skipped[0].Reason)
	}
	if got := totalFor(t, store, "tenant-a"); got != 1 {
		t.Errorf("stored rows = %d, want 1", got)
	}
}
