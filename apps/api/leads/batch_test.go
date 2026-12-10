package leads

// batch_test.go — issue #39 fold-in: the atomic batch contract both store
// implementations must satisfy. Either every row lands or none does: a
// quota overflow fails with ErrTenantFull and writes nothing, a mid-batch
// store failure rolls back to zero rows, and a batch carrying rows from
// more than one tenant is refused outright.

import (
	"errors"
	"testing"
)

func TestInMemoryCreateBatchPersistsAllInOrder(t *testing.T) {
	store := NewInMemoryStore()

	batch := []Lead{
		{TenantID: "t1", Name: "Alpha", Email: "alpha@t1.local"},
		{TenantID: "t1", Name: "Beta", Email: "beta@t1.local"},
		{TenantID: "t1", Name: "Gamma", Email: "gamma@t1.local"},
	}
	persisted, err := store.CreateBatch(batch)
	if err != nil {
		t.Fatalf("CreateBatch() error = %v", err)
	}
	if len(persisted) != len(batch) {
		t.Fatalf("persisted %d rows, want %d", len(persisted), len(batch))
	}

	items, total, err := store.List("t1", 1, 50)
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	if total != 3 {
		t.Fatalf("total = %d, want 3", total)
	}

	byName := map[string]Lead{}
	for _, lead := range items {
		byName[lead.Name] = lead
	}
	if len(byName) != 3 {
		t.Fatalf("distinct stored names = %d, want 3", len(byName))
	}
	for i, want := range batch {
		got := byName[want.Name]
		if got.ID == "" {
			t.Errorf("row %d minted no id", i)
		}
		if got.CreatedAt.IsZero() || got.UpdatedAt.IsZero() {
			t.Errorf("row %d missing timestamps", i)
		}
	}
	for i, p := range persisted {
		if p.Name != batch[i].Name {
			t.Errorf("persisted[%d] = %q, want %q (input order)", i, p.Name, batch[i].Name)
		}
	}
}

func TestInMemoryCreateBatchAtomicOnQuota(t *testing.T) {
	store := NewInMemoryStore()

	for i := 0; i < maxLeadsPerTenant-1; i++ {
		if _, err := store.Create(Lead{TenantID: "t1", Name: "filler", Email: "filler@t1.local"}); err != nil {
			t.Fatalf("filler Create() error = %v", err)
		}
	}

	// A batch of 3 overflows the quota by 2: the whole batch must fail and
	// the store must stay untouched, not absorb the rows that would fit.
	batch := []Lead{
		{TenantID: "t1", Name: "A"}, {TenantID: "t1", Name: "B"}, {TenantID: "t1", Name: "C"},
	}
	if _, err := store.CreateBatch(batch); !errors.Is(err, ErrTenantFull) {
		t.Fatalf("CreateBatch() error = %v, want ErrTenantFull", err)
	}

	_, total, err := store.List("t1", 1, 10)
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	if total != maxLeadsPerTenant-1 {
		t.Fatalf("total = %d, want %d (quota overflow wrote nothing)", total, maxLeadsPerTenant-1)
	}
}

func TestInMemoryCreateBatchRejectsMixedTenants(t *testing.T) {
	store := NewInMemoryStore()

	batch := []Lead{
		{TenantID: "t1", Name: "A"},
		{TenantID: "t2", Name: "B"},
	}
	if _, err := store.CreateBatch(batch); !errors.Is(err, ErrMixedTenantBatch) {
		t.Fatalf("CreateBatch() error = %v, want ErrMixedTenantBatch", err)
	}

	_, t1Total, _ := store.List("t1", 1, 10)
	_, t2Total, _ := store.List("t2", 1, 10)
	if t1Total != 0 || t2Total != 0 {
		t.Fatalf("mixed batch persisted rows (t1=%d t2=%d), want none", t1Total, t2Total)
	}
}

func TestSQLCreateBatchPersistsAllInOrder(t *testing.T) {
	store := newTestSQLStore(t)

	batch := []Lead{
		{TenantID: "t1", Name: "Alpha", Email: "alpha@t1.local"},
		{TenantID: "t1", Name: "Beta", Email: "beta@t1.local"},
		{TenantID: "t1", Name: "Gamma", Email: "gamma@t1.local"},
	}
	persisted, err := store.CreateBatch(batch)
	if err != nil {
		t.Fatalf("CreateBatch() error = %v", err)
	}
	if len(persisted) != 3 {
		t.Fatalf("persisted %d rows, want 3", len(persisted))
	}
	for i, p := range persisted {
		if p.ID == "" || p.CreatedAt.IsZero() || p.UpdatedAt.IsZero() {
			t.Errorf("persisted[%d] missing id or timestamps", i)
		}
		if p.Name != batch[i].Name {
			t.Errorf("persisted[%d] = %q, want %q (input order)", i, p.Name, batch[i].Name)
		}
	}

	_, total, err := store.List("t1", 1, 50)
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	if total != 3 {
		t.Fatalf("total = %d, want 3", total)
	}
}

func TestSQLCreateBatchRollsBackMidBatchFailure(t *testing.T) {
	store := newTestSQLStore(t)

	// A trigger forces the second insert of the batch to abort, the same
	// way a real constraint or storage failure would mid-batch.
	_, err := store.db.Exec(
		"CREATE TRIGGER batch_fail_trigger BEFORE INSERT ON leads " +
			"WHEN new.name = 'fail-me' BEGIN SELECT RAISE(ABORT, 'forced batch failure'); END",
	)
	if err != nil {
		t.Fatalf("create trigger: %v", err)
	}

	batch := []Lead{
		{TenantID: "t1", Name: "Alpha"},
		{TenantID: "t1", Name: "fail-me"},
		{TenantID: "t1", Name: "Gamma"},
	}
	if _, err := store.CreateBatch(batch); err == nil {
		t.Fatal("CreateBatch() error = nil, want the forced mid-batch failure")
	}

	// The rollback must leave zero rows: row 1 must not survive.
	_, total, err := store.List("t1", 1, 50)
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	if total != 0 {
		t.Fatalf("total = %d, want 0 (mid-batch failure rolled back everything)", total)
	}
}

func TestSQLCreateBatchRejectsMixedTenants(t *testing.T) {
	store := newTestSQLStore(t)

	batch := []Lead{
		{TenantID: "t1", Name: "A"},
		{TenantID: "t2", Name: "B"},
	}
	if _, err := store.CreateBatch(batch); !errors.Is(err, ErrMixedTenantBatch) {
		t.Fatalf("CreateBatch() error = %v, want ErrMixedTenantBatch", err)
	}

	_, total, err := store.List("t1", 1, 10)
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	if total != 0 {
		t.Fatalf("total = %d, want 0", total)
	}
}
