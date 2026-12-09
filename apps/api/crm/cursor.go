package crm

// Package-local aliases over the shared keyset helper (internal/cursor) so
// the crm store's cursor API reads as one vocabulary on both sides of the
// interface: EncodeCursor/DecodeCursor/cursorKeyLess. The wire format is an
// opaque base64url token; clients only ever echo next_cursor back. See
// docs/api-pagination.md for the contract.

import (
	"time"

	"github.com/webdevshayan/entityflow/apps/api/internal/cursor"
)

// EncodeCursor serializes one anchor point to the opaque wire token.
func EncodeCursor(createdAt time.Time, id string) string {
	return cursor.Encode(createdAt, id)
}

// DecodeCursor parses an opaque wire token back to its anchor point.
// Malformed tokens are an error — the handler answers 422, never a silent
// first page.
func DecodeCursor(token string) (time.Time, string, error) {
	return cursor.Decode(token)
}

// cursorKeyLess reports whether row (ts, id) is strictly after the anchor
// (anchorTS, anchorID) in the walk order (created_at DESC, id DESC).
func cursorKeyLess(ts time.Time, id string, anchorTS time.Time, anchorID string) bool {
	return cursor.KeyLess(ts, id, anchorTS, anchorID)
}
