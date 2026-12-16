// Package upload implements the tenant-scoped CSV bulk import of leads:
// POST /api/leads/upload, with the CSV as the "file" part of a multipart
// request. The 5 MB cap is enforced on the stream before any parsing, and
// header failures roll back to zero writes.
package upload

import (
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"strings"

	"github.com/webdevshayan/entityflow/apps/api/audit"
	"github.com/webdevshayan/entityflow/apps/api/auth"
	"github.com/webdevshayan/entityflow/apps/api/internal/httputil"
	"github.com/webdevshayan/entityflow/apps/api/leads"
)

// MaxBytes caps the accepted CSV size. Oversize files are rejected on the
// stream, before the CSV reader ever sees a byte.
const MaxBytes = 5 << 20 // 5 MB

// uploadHandler carries the dependencies shared by the upload endpoints.
type uploadHandler struct {
	store   leads.Store
	auditor audit.Sink
}

// NewHandler mounts POST /api/leads/upload. It must sit behind
// auth.RequireAuth: the handler reads the verified JWT sub as the tenant.
// The auditor receives ONE bounded ledger row per accepted import
// (lead.imported, with the report as the after-snapshot): the import is one
// request producing N creations, and per-lead rows would let a single CSV
// retire the tenant's whole 1000-row in-memory ledger. Rejected imports
// write nothing, so they append nothing.
func NewHandler(store leads.Store, auditor audit.Sink) http.Handler {
	h := &uploadHandler{store: store, auditor: auditor}

	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/leads/upload", h.handleUpload)

	return mux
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

	audit.RecordMutation(h.auditor, r, "lead.imported", "lead_import", "",
		nil, map[string]any{"imported": report.Imported, "skipped": len(report.Skipped)})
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

// importRows validates every row, then persists the valid ones in one
// atomic CreateBatch call (issue #39 fold-in). Header failures never reach
// here, so a rejected upload writes nothing; row-level problems land in
// the skip report and their neighbors still import; a store-level failure
// rolls back to zero rows instead of leaving a partial import behind.
func (h *uploadHandler) importRows(tenant string, header []string, rows []csvRow) (importReport, error) {
	report := importReport{Skipped: []skip{}}
	column := map[string]int{}
	for i, name := range header {
		column[name] = i
	}
	seen := map[string]bool{}

	valid := make([]leads.Lead, 0, len(rows))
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

		valid = append(valid, lead)
	}

	if len(valid) == 0 {
		return report, nil
	}

	persisted, err := h.store.CreateBatch(valid)
	if err != nil {
		return importReport{}, err
	}
	report.Imported = len(persisted)

	return report, nil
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
