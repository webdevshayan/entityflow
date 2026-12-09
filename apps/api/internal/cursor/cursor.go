// Package cursor is the shared keyset-pagination helper: every store that
// serves a walkable listing encodes its (created_at, id) anchors through
// here so the wire contract is one opaque token everywhere. Offset
// pagination serves duplicates or skips rows when inserts land between
// pages; a keyset anchored on the last row's (created_at, id) pair never
// does, because concurrent inserts are always "newer than the anchor"
// (issue #64).
package cursor

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"time"
)

// token is the decoded wire shape. TS is RFC3339Nano inside the JSON so
// round-tripping is exact.
type token struct {
	TS time.Time `json:"ts"`
	ID string    `json:"id"`
}

// Encode serializes one anchor point to the opaque wire token.
func Encode(createdAt time.Time, id string) string {
	payload, err := json.Marshal(token{TS: createdAt.UTC(), ID: id})
	if err != nil {
		// time.Time + string always marshal; unreachable, but honest.
		return ""
	}

	return base64.RawURLEncoding.EncodeToString(payload)
}

// Decode parses an opaque wire token back to its anchor point. Malformed
// tokens are an error — callers answer 422, never a silent first page.
func Decode(cursor string) (time.Time, string, error) {
	payload, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil {
		return time.Time{}, "", fmt.Errorf("cursor: %w", err)
	}

	var tok token
	if err := json.Unmarshal(payload, &tok); err != nil {
		return time.Time{}, "", fmt.Errorf("cursor: %w", err)
	}
	if tok.ID == "" || tok.TS.IsZero() {
		return time.Time{}, "", fmt.Errorf("cursor: incomplete anchor")
	}

	return tok.TS, tok.ID, nil
}

// KeyLess reports whether row (ts, id) is strictly after the anchor
// (anchorTS, anchorID) in the walk order (created_at DESC, id DESC).
func KeyLess(ts time.Time, id string, anchorTS time.Time, anchorID string) bool {
	if ts.Before(anchorTS) {
		return true
	}
	if ts.Equal(anchorTS) {
		return id < anchorID
	}

	return false
}
