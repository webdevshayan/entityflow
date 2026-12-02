// Package upload implements the tenant-scoped CSV bulk import of leads:
// POST /api/leads/upload, with the CSV as the "file" part of a multipart
// request. The 5 MB cap is enforced on the stream before any parsing, and
// header failures roll back to zero writes.
package upload

import (
	"bytes"
	"encoding/csv"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"strings"

	"github.com/webdevshayan/entityflow/apps/api/auth"
	"github.com/webdevshayan/entityflow/apps/api/internal/httputil"
	"github.com/webdevshayan/entityflow/apps/api/leads"
)

// MaxBytes caps the accepted CSV size. Oversize files are rejected on the
// stream, before the CSV reader ever sees a byte.
const MaxBytes = 5 << 20 // 5 MB

// requiredHeaders are the columns every upload must carry; other columns are
// accepted and ignored.
var requiredHeaders = []string{"name", "email"}

// uploadHandler carries the dependencies shared by the upload endpoints.
type uploadHandler struct {
	store leads.Store
}

// NewHandler mounts POST /api/leads/upload. It must sit behind
// auth.RequireAuth: the handler reads the verified JWT sub as the tenant.
func NewHandler(store leads.Store) http.Handler {
	h := &uploadHandler{store: store}

	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/leads/upload", h.handleUpload)

	return mux
}

// csvRow is one data row from the upload, with its 1-based file line (the
// header is line 1). err carries a CSV-level parse failure for the skip
// report.
type csvRow struct {
	line   int
	fields []string
	err    error
}

// skip is one entry of the import report.
type skip struct {
	Row    int    `json:"row"`
	Reason string `json:"reason"`
}

// importReport is the 201 response envelope.
type importReport struct {
	Imported int    `json:"imported"`
	Skipped  []skip `json:"skipped"`
}

// handleUpload imports a CSV of leads for the current tenant.
//
// Response shapes:
//
//	201 {"imported":N,"skipped":[{"row":7,"reason":"..."}]}
//	    — row is the 1-based file line (the header is row 1)
//	413 {"error":"file_too_large"}
//	422 {"error":"empty_file"}                        — no data rows
//	422 {"error":"missing_headers","missing":["email"]} — nothing persisted
//	422 {"error":"validation_failed"}                 — not multipart / no file part
//	500 {"error":"store_error"}
func (h *uploadHandler) handleUpload(w http.ResponseWriter, r *http.Request) {
	payload, ok := readPayload(w, r)
	if !ok {
		return
	}

	header, rows, err := parseCSV(payload)
	if err != nil {
		writeValidation(w)
		return
	}
	if len(rows) == 0 {
		writeEmpty(w)
		return
	}
	missing := missingHeaders(header)
	if len(missing) > 0 {
		writeMissingHeaders(w, missing)
		return
	}

	report, err := h.importRows(auth.Subject(r.Context()), header, rows)
	if err != nil {
		writeStoreError(w)
		return
	}

	httputil.WriteJSON(w, http.StatusCreated, report)
}

// readPayload returns the capped bytes of the "file" multipart part, writing
// the 413/422 itself when the request shape or size is wrong.
func readPayload(w http.ResponseWriter, r *http.Request) ([]byte, bool) {
	mr, err := r.MultipartReader()
	if err != nil {
		writeValidation(w)
		return nil, false
	}
	part, err := filePart(mr)
	if err != nil {
		writeValidation(w)
		return nil, false
	}

	payload, err := io.ReadAll(io.LimitReader(part, MaxBytes+1))
	if err != nil {
		writeValidation(w)
		return nil, false
	}
	if len(payload) > MaxBytes {
		writeTooLarge(w)
		return nil, false
	}

	return payload, true
}

// filePart returns the "file" part of a multipart reader, discarding any
// other parts on the way.
func filePart(mr *multipart.Reader) (*multipart.Part, error) {
	for {
		part, err := mr.NextPart()
		if err != nil {
			return nil, err
		}
		if part.FormName() == "file" {
			return part, nil
		}
		if _, err := io.Copy(io.Discard, part); err != nil {
			return nil, err
		}
	}
}

// parseCSV splits the payload into the normalized header and the data rows.
// Parse failures are recorded per row, not fatal, so one broken line cannot
// hide the rest of the file.
func parseCSV(payload []byte) ([]string, []csvRow, error) {
	reader := csv.NewReader(bytes.NewReader(payload))
	reader.FieldsPerRecord = -1 // field counts are checked against the header

	var (
		header []string
		rows   []csvRow
		line   int
	)
	for {
		record, err := reader.Read()
		line++
		if err == io.EOF {
			break
		}
		if err != nil {
			rows = append(rows, csvRow{line: line, err: err})
			continue
		}
		if header == nil {
			header = normalizeHeaders(record)
			continue
		}
		rows = append(rows, csvRow{line: line, fields: record})
	}

	return header, rows, nil
}

// normalizeHeaders trims and lowercases the column names once, so lookups
// are case-insensitive without per-row work.
func normalizeHeaders(record []string) []string {
	header := make([]string, len(record))
	for i, name := range record {
		header[i] = strings.ToLower(strings.TrimSpace(name))
	}

	return header
}

// missingHeaders returns the required columns absent from the header.
func missingHeaders(header []string) []string {
	present := map[string]bool{}
	for _, name := range header {
		present[name] = true
	}

	missing := []string{}
	for _, name := range requiredHeaders {
		if !present[name] {
			missing = append(missing, name)
		}
	}

	return missing
}

// importRows validates and stores each row for the tenant. Header failures
// never reach here, so a rejected upload writes nothing; row-level problems
// land in the skip report and their neighbors still import.
func (h *uploadHandler) importRows(tenant string, header []string, rows []csvRow) (importReport, error) {
	report := importReport{Skipped: []skip{}}
	column := map[string]int{}
	for i, name := range header {
		column[name] = i
	}
	seen := map[string]bool{}

	for _, row := range rows {
		if row.err != nil {
			report.skip(row.line, fmt.Sprintf("unreadable row: %v", row.err))
			continue
		}
		if len(row.fields) != len(header) {
			report.skip(row.line, fmt.Sprintf("expected %d fields, got %d", len(header), len(row.fields)))
			continue
		}

		lead := leads.Lead{TenantID: tenant}
		lead.Name = field(row.fields, column, "name")
		lead.Company = field(row.fields, column, "company")
		lead.Email = field(row.fields, column, "email")
		lead.Notes = field(row.fields, column, "notes")

		if lead.Name == "" {
			report.skip(row.line, "missing name")
			continue
		}
		if !validEmail(lead.Email) {
			report.skip(row.line, "invalid email")
			continue
		}
		key := strings.ToLower(lead.Email)
		if seen[key] {
			report.skip(row.line, "duplicate email")
			continue
		}
		seen[key] = true

		if _, err := h.store.Create(lead); err != nil {
			return importReport{}, err
		}
		report.Imported++
	}

	return report, nil
}

// field reads one named column out of a record, trimmed.
func field(record []string, column map[string]int, name string) string {
	i, ok := column[name]
	if !ok || i >= len(record) {
		return ""
	}

	return strings.TrimSpace(record[i])
}

// validEmail checks the minimal shape the import relies on: one @, non-empty
// local part, dotted domain.
func validEmail(s string) bool {
	local, domain, ok := strings.Cut(s, "@")
	if !ok || local == "" || domain == "" {
		return false
	}

	return strings.Contains(domain, ".") && !strings.ContainsAny(s, " \t")
}

// skip records one skipped row in the report.
func (r *importReport) skip(line int, reason string) {
	r.Skipped = append(r.Skipped, skip{Row: line, Reason: reason})
}

func writeTooLarge(w http.ResponseWriter) {
	httputil.WriteJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": "file_too_large"})
}

func writeEmpty(w http.ResponseWriter) {
	httputil.WriteJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": "empty_file"})
}

func writeMissingHeaders(w http.ResponseWriter, missing []string) {
	httputil.WriteJSON(w, http.StatusUnprocessableEntity, map[string]any{"error": "missing_headers", "missing": missing})
}

func writeValidation(w http.ResponseWriter) {
	httputil.WriteJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": "validation_failed"})
}

func writeStoreError(w http.ResponseWriter) {
	httputil.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "store_error"})
}
