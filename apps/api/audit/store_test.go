package audit

import (
	"errors"
	"testing"
)

// failingStore fails every Append so the Recorder's advisory-ledger policy
// becomes observable: the mutation path must never break because the ledger
// is not transactional, but a swallowed failure must not disappear silently
// — the counter makes ledger gaps measurable (review round 2, minor #2).
type failingStore struct {
	Store
}

func (f *failingStore) Append(entry Entry) (Entry, error) {
	return Entry{}, errors.New("append unavailable")
}

func TestRecorderCountsAppendFailures(t *testing.T) {
	good := NewRecorder(NewInMemoryStore())
	good.Record(Entry{TenantID: "tenant-1", Action: "crm.company.updated"})
	if good.AppendFailures() != 0 {
		t.Fatalf("healthy store must record zero failures, got %d", good.AppendFailures())
	}

	bad := NewRecorder(&failingStore{Store: NewInMemoryStore()})
	bad.Record(Entry{TenantID: "tenant-1", Action: "crm.company.updated"})
	if bad.AppendFailures() != 1 {
		t.Fatalf("first failed append must be counted, got %d", bad.AppendFailures())
	}

	bad.Record(Entry{TenantID: "tenant-1", Action: "crm.company.updated"})
	if bad.AppendFailures() != 2 {
		t.Fatalf("failures must accumulate, got %d", bad.AppendFailures())
	}

	var nilRecorder *Recorder
	if nilRecorder.AppendFailures() != 0 {
		t.Fatal("nil recorder must stay nil-safe and report zero")
	}
}
