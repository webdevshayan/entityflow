// Package crmhttp is the shared transport plumbing for the CRM entity
// packages (companies, contacts, deals, tasks, search): request-body
// decoding and page parameters, the common response envelopes, the stored
// field-length caps, the audit-recording seam (issue #64) and the sentinel
// store errors the entity packages re-export under their own names. The
// entity-specific error mapping (deals' terminal-stage conflict, tasks'
// invalid type/status) stays in the entity packages — only plumbing shared
// by more than one entity lives here.
package crmhttp

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/webdevshayan/entityflow/apps/api/audit"
	"github.com/webdevshayan/entityflow/apps/api/auth"
	"github.com/webdevshayan/entityflow/apps/api/internal/httputil"
)

// maxBodyBytes caps every CRM request body read (matches auth/leads).
const maxBodyBytes = 1 << 20

// MaxLimit caps page size so one request can never pull unbounded pages.
// PageParams clamps against it; the search handler also uses it as the
// leads-store page size for its bounded scan.
const MaxLimit = 100

// Field caps bound every stored string so one record — and one tenant's
// whole collection — has a deterministic memory footprint (#24).
const (
	MaxNameLen        = 200
	MaxDomainLen      = 200
	MaxIndustryLen    = 100
	MaxNotesLen       = 10000
	MaxEmailLen       = 320
	MaxPhoneLen       = 40
	MaxTitleLen       = 200
	MaxSubjectLen     = 200
	MaxAssignedLen    = 200
	MaxQueryLen       = 200
	MaxDealValueCents = 1 << 48 // ~281 trillion minor units; guards int64 overflow downstream
)

// maxDateLen bounds date-field strings (close_date, due_date). Reserved
// alongside the other caps; the actual date acceptance rule is ValidDate.
const maxDateLen = 10

// MaxRefIDLen bounds foreign-reference ids (company_id, contact_id,
// entity_id, lead_id): they are opaque random hex ids, so anything longer
// is junk.
const MaxRefIDLen = 64

// WriteNotFound answers the id-hiding 404: unknown ids and other tenants'
// ids are indistinguishable on the wire.
func WriteNotFound(w http.ResponseWriter) {
	httputil.WriteJSON(w, http.StatusNotFound, map[string]string{"error": "not_found"})
}

// WriteValidation answers the shared 422 validation envelope.
func WriteValidation(w http.ResponseWriter) {
	httputil.WriteJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": "validation_failed"})
}

// WriteStoreError answers the generic 500 store envelope.
func WriteStoreError(w http.ResponseWriter) {
	httputil.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "store_error"})
}

// WriteStoreErrorOrNotFound maps ErrNotFound to the id-hiding 404 and
// anything else to a 500, so callers never leak which ids exist.
func WriteStoreErrorOrNotFound(w http.ResponseWriter, err error) {
	if !errors.Is(err, ErrNotFound) {
		WriteStoreError(w)

		return
	}

	WriteNotFound(w)
}

// WriteCreateError maps the create-path store errors: a full tenant quota
// is a 409 the client can act on; anything else stays a generic 500.
func WriteCreateError(w http.ResponseWriter, err error) {
	if errors.Is(err, ErrTenantFull) {
		httputil.WriteJSON(w, http.StatusConflict, map[string]string{"error": "tenant_limit_reached"})

		return
	}

	WriteStoreError(w)
}

// DecodeBody reads and bounds a JSON body into v.
func DecodeBody(w http.ResponseWriter, r *http.Request, v any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		WriteValidation(w)

		return false
	}

	return true
}

// PageParams reads ?page=&limit= with the leads contract's defaults (1 and
// 25), clamped to sane bounds; junk values fall back to the defaults.
func PageParams(r *http.Request) (int, int) {
	const (
		defaultPage  = 1
		defaultLimit = 25
		maxPage      = 1_000_000
	)

	page := intParam(r, "page", defaultPage)
	limit := intParam(r, "limit", defaultLimit)
	if page < 1 {
		page = 1
	}
	if page > maxPage {
		page = maxPage
	}
	if limit < 1 {
		limit = defaultLimit
	}
	if limit > MaxLimit {
		limit = MaxLimit
	}

	return page, limit
}

// intParam reads one integer query parameter, falling back on absence or junk.
func intParam(r *http.Request, name string, fallback int) int {
	raw := r.URL.Query().Get(name)
	if raw == "" {
		return fallback
	}

	n, err := strconv.Atoi(raw)
	if err != nil {
		return fallback
	}

	return n
}

// ValidRefID reports whether a foreign-reference id is shaped like an id.
func ValidRefID(id string) bool {
	return id == "" || len(id) <= MaxRefIDLen
}

// NonEmpty reports whether s has visible content.
func NonEmpty(s string) bool {
	return strings.TrimSpace(s) != ""
}

// Auditor receives one row per successful mutation (issue #64). Handlers
// receive it as an interface; a nil Auditor (or a nil *audit.Recorder)
// silently skips recording so token-less local runs and focused package
// tests keep working unchanged.
type Auditor interface {
	Record(entry audit.Entry)
}

// RecordMutation marshals the snapshots and writes one audit row: who (the
// verified tenant/actor id), what (action + entity), when (the store
// stamps it) and the before/after payloads. Ledger failures never break
// the mutation path — the ledger is advisory, not transactional.
func RecordMutation(auditor Auditor, r *http.Request, action, entityType, entityID string, before, after any) {
	if auditor == nil {
		return
	}

	subject := auth.Subject(r.Context())
	entry := audit.Entry{
		TenantID: subject, ActorID: subject,
		Action: action, EntityType: entityType, EntityID: entityID,
	}
	if before != nil {
		if b, err := json.Marshal(before); err == nil {
			entry.Before = b
		}
	}
	if after != nil {
		if a, err := json.Marshal(after); err == nil {
			entry.After = a
		}
	}

	auditor.Record(entry)
}

// RecordBeforeMissing writes the ledger row when the pre-mutation snapshot
// read failed but the mutation itself succeeded (review round 2, minor #3):
// silence would hide a real change, so the row carries an empty before
// snapshot and a .before-missing action flag that keeps the row queryable
// by the base action prefix.
func RecordBeforeMissing(auditor Auditor, r *http.Request, action, entityType, entityID string, after any) {
	RecordMutation(auditor, r, action+".before-missing", entityType, entityID, map[string]any{}, after)
}

// Sentinel store errors shared across the CRM entity families. ErrNotFound
// and ErrTenantFull are re-exported by every entity package under its own
// name; ErrInvalidDate (deals' close_date and tasks' due_date) and
// ErrInvalidCursor (both keyset listings) are shared by exactly two, so
// they live here rather than being duplicated per package. Unknown ids and
// other tenants' ids return the same ErrNotFound so ids stay non-enumerable.
var (
	ErrNotFound      = errors.New("record not found")
	ErrTenantFull    = errors.New("tenant record limit reached")
	ErrInvalidDate   = errors.New("invalid date")
	ErrInvalidCursor = errors.New("invalid cursor")
)

// dateLayout is the strict calendar-date format accepted for close_date
// and due_date fields.
const dateLayout = "2006-01-02"

// ValidDate reports whether s is a YYYY-MM-DD calendar date (or empty, for
// optional date fields).
func ValidDate(s string) bool {
	if s == "" {
		return true
	}
	_, err := time.Parse(dateLayout, s)

	return err == nil
}

// Paginate clamps page/limit and returns the newest-first page plus total,
// sharing the leads store's arithmetic invariants (defensive clamps so
// attacker-controlled integers can never slice out of bounds).
func Paginate[T any](items []T, page, limit int) ([]T, int) {
	const maxLimit = 1000

	total := len(items)
	if limit < 1 {
		limit = 1
	}
	if limit > maxLimit {
		limit = maxLimit
	}
	if page < 1 {
		page = 1
	}
	if page > total/limit+2 {
		page = total/limit + 2
	}

	lo := (page - 1) * limit
	if lo > total {
		lo = total
	}
	hi := lo + limit
	if hi > total {
		hi = total
	}

	out := make([]T, 0, hi-lo)
	for i := total - 1 - lo; i >= total-hi; i-- {
		out = append(out, items[i])
	}

	return out, total
}

// ContainsAny reports whether any candidate contains the lowercased needle.
func ContainsAny(needle string, candidates ...string) bool {
	for _, candidate := range candidates {
		if strings.Contains(strings.ToLower(candidate), needle) {
			return true
		}
	}

	return false
}
