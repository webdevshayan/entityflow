package audit

import (
	"encoding/json"
	"net/http"

	"github.com/webdevshayan/entityflow/apps/api/auth"
)

// Sink receives one audit row per successful mutation. It is the narrow
// seam handlers depend on (crm.Auditor has the same single-method shape);
// a nil Sink — or a nil *Recorder inside the interface — turns every write
// below into a no-op so token-less local runs and focused package tests
// keep working without a ledger.
type Sink interface {
	Record(entry Entry)
}

// RecordMutation marshals the snapshots and writes one ledger row: who (the
// verified tenant/actor from the request context), what (action + entity),
// when (the store stamps it) and the before/after payloads. Ledger failures
// never break the mutation path — the ledger is advisory, not transactional
// (counted on the Recorder instead, review round 2 minor #2).
//
// It is the shared implementation behind the per-package recordMutation
// helpers: crm delegates to it, and the surfaces the #64 round-2 remainder
// added (teams, leads, upload, resolve) call it directly.
func RecordMutation(sink Sink, r *http.Request, action, entityType, entityID string, before, after any) {
	if sink == nil {
		return
	}

	subject := auth.Subject(r.Context())
	entry := Entry{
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

	sink.Record(entry)
}

// RecordBeforeMissing writes the ledger row when the pre-mutation snapshot
// read failed but the mutation itself succeeded (review round 2, minor #3):
// silence would hide a real change, so the row carries an empty before
// snapshot and a .before-missing action flag that keeps the row queryable
// by the base action prefix.
func RecordBeforeMissing(sink Sink, r *http.Request, action, entityType, entityID string, after any) {
	RecordMutation(sink, r, action+".before-missing", entityType, entityID, map[string]any{}, after)
}
