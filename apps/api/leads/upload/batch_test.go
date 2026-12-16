package upload_test

// batch_test.go — issue #39 fold-in: a store-level failure during a CSV
// import must leave ZERO rows behind. The handler is required to import
// through the atomic CreateBatch seam; the failing store in this file
// errors on every batch call and counts every per-row Create it still
// sees, so a handler stuck on the per-row path fails this test with a
// measurable partial import (1 row persisted past a 500).

import (
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/webdevshayan/entityflow/apps/api/auth"
	"github.com/webdevshayan/entityflow/apps/api/leads"
	"github.com/webdevshayan/entityflow/apps/api/leads/upload"
)

// failingStore wraps a real in-memory store. Create delegates except at
// the injected failure point (failAt, 1-based); CreateBatch always fails,
// so any handler path that still writes row by row persists a partial
// import and the in-memory inner store proves it.
type failingStore struct {
	inner  *leads.InMemoryStore
	failAt int
	calls  int
}

func newFailingStore(failAt int) *failingStore {
	return &failingStore{inner: leads.NewInMemoryStore(), failAt: failAt}
}

func (f *failingStore) Create(lead leads.Lead) (leads.Lead, error) {
	f.calls++
	if f.calls == f.failAt {
		return leads.Lead{}, errors.New("forced per-row store failure")
	}

	return f.inner.Create(lead)
}

func (f *failingStore) CreateBatch(_ []leads.Lead) ([]leads.Lead, error) {
	return nil, errors.New("forced batch store failure")
}

func (f *failingStore) List(tenantID string, page, limit int) ([]leads.Lead, int, error) {
	return f.inner.List(tenantID, page, limit)
}

func (f *failingStore) ListCursor(tenantID, cursor string, limit int) ([]leads.Lead, string, int, error) {
	return f.inner.ListCursor(tenantID, cursor, limit)
}

func (f *failingStore) Get(tenantID, id string) (leads.Lead, error) {
	return f.inner.Get(tenantID, id)
}

func (f *failingStore) Update(tenantID, id string, patch leads.LeadPatch) (leads.Lead, error) {
	return f.inner.Update(tenantID, id, patch)
}

func (f *failingStore) Delete(tenantID, id string) error {
	return f.inner.Delete(tenantID, id)
}

func (f *failingStore) total(tenant string) int {
	_, total, _ := f.inner.List(tenant, 1, 10)

	return total
}

func TestUploadStoreFailureLeavesNothingBehind(t *testing.T) {
	store := newFailingStore(2) // the second per-row Create fails
	handler := auth.RequireAuth(testUsers, testSecret)(upload.NewHandler(store, nil))
	token := signToken(t, "tenant-atomic")

	csv := "name,company,email\n" +
		"Alpha,Alpha Ltd,alpha@atomic.local\n" +
		"Beta,Beta Ltd,beta@atomic.local\n" +
		"Gamma,Gamma Ltd,gamma@atomic.local\n"
	rec := uploadCSV(t, handler, token, []byte(csv))

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500: %s", rec.Code, rec.Body.String())
	}
	if got := store.total("tenant-atomic"); got != 0 {
		t.Errorf("rows persisted past the 500 = %d, want 0 (imports must be atomic)", got)
	}
	if !strings.Contains(rec.Body.String(), "store_error") {
		t.Errorf("body = %s, want the store_error envelope", rec.Body.String())
	}
}
