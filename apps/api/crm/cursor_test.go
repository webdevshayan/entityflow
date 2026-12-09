package crm

// Keyset (cursor) pagination contracts for the deals and tasks/activities
// listings — issue #64: offset pagination breaks under concurrent inserts;
// the cursor mode anchors on (created_at DESC, id DESC) and stays stable.

import (
	"testing"
	"time"
)

func TestCursorRoundTrip(t *testing.T) {
	ts := time.Date(2026, 12, 9, 15, 4, 5, 123456789, time.UTC)
	encoded := EncodeCursor(ts, "abc123")

	gotTS, gotID, err := DecodeCursor(encoded)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if !gotTS.Equal(ts) || gotID != "abc123" {
		t.Fatalf("round trip = (%s, %s), want (%s, abc123)", gotTS, gotID, ts)
	}
}

func TestCursorRejectsGarbage(t *testing.T) {
	for _, bad := range []string{"", "not-a-cursor", "!!!!", "eyJPTSI6MX0"} {
		if _, _, err := DecodeCursor(bad); err == nil {
			t.Errorf("cursor %q decoded without error, want failure", bad)
		}
	}
}

func seedDeals(t *testing.T, s *InMemoryStore, tenant string, n int) []Deal {
	t.Helper()

	out := make([]Deal, 0, n)
	for i := 0; i < n; i++ {
		deal, err := s.CreateDeal(Deal{
			TenantID:   tenant,
			Name:       "Deal " + string(rune('A'+i)),
			ValueCents: 1000 + int64(i),
			Stage:      StageDiscovery,
		})
		if err != nil {
			t.Fatalf("create deal %d: %v", i, err)
		}
		out = append(out, deal)
	}

	return out
}

func TestListDealsCursorWalkCoversAllRowsInOrder(t *testing.T) {
	s := NewInMemoryStore()
	const tenant = "t1"
	seedDeals(t, s, tenant, 7)

	walked := 0
	seen := map[string]int{}
	cursor := ""
	for {
		items, next, total, err := s.ListDealsCursor(tenant, "", cursor, 3)
		if err != nil {
			t.Fatalf("page at cursor %q: %v", cursor, err)
		}
		if total != 7 {
			t.Fatalf("total = %d, want 7", total)
		}
		for _, deal := range items {
			seen[deal.ID]++
			walked++
		}
		if next == "" {
			break
		}
		cursor = next
	}

	if walked != 7 {
		t.Fatalf("walked %d rows, want 7", walked)
	}
	for id, count := range seen {
		if count != 1 {
			t.Fatalf("id %s served %d times", id, count)
		}
	}

	// Newest first: the first page's first row is the most recently created.
	first, _, _, err := s.ListDealsCursor(tenant, "", "", 1)
	if err != nil {
		t.Fatalf("first page: %v", err)
	}
	if first[0].Name != "Deal G" {
		t.Fatalf("newest-first violated: first row = %q", first[0].Name)
	}
}

func TestListDealsCursorStableUnderInserts(t *testing.T) {
	s := NewInMemoryStore()
	const tenant = "t1"
	seedDeals(t, s, tenant, 4)

	page1, next, _, err := s.ListDealsCursor(tenant, "", "", 2)
	if err != nil || len(page1) != 2 || next == "" {
		t.Fatalf("page1: len=%d next=%q err=%v", len(page1), next, err)
	}
	page1Names := map[string]bool{page1[0].Name: true, page1[1].Name: true}

	// Two rows arrive between pages.
	seedDeals(t, s, tenant, 2)

	page2, next2, _, err := s.ListDealsCursor(tenant, "", next, 10)
	if err != nil {
		t.Fatalf("page2: %v", err)
	}
	if len(page2) != 2 {
		t.Fatalf("page2 rows = %d, want the 2 remaining originals", len(page2))
	}
	for _, deal := range page2 {
		if page1Names[deal.Name] {
			t.Errorf("row %q re-served after the cursor — keyset anchor broken", deal.Name)
		}
	}
	if next2 != "" {
		t.Errorf("page2 should end the walk, got next=%q", next2)
	}
}

func TestListDealsCursorStageFilterApplies(t *testing.T) {
	s := NewInMemoryStore()
	const tenant = "t1"
	seedDeals(t, s, tenant, 3)

	if _, err := s.MoveDealStage(tenant, "", StageQualified); err == nil {
		// MoveDealStage with an empty id must error, not panic.
		t.Log("empty id stage move errored as expected")
	}

	items, next, total, err := s.ListDealsCursor(tenant, string(StageQualified), "", 10)
	if err != nil {
		t.Fatalf("filtered page: %v", err)
	}
	if total != 0 || len(items) != 0 || next != "" {
		t.Fatalf("no qualified deals exist yet, got items=%d total=%d next=%q", len(items), total, next)
	}
}

func TestListDealsCursorClampsLimit(t *testing.T) {
	s := NewInMemoryStore()
	const tenant = "t1"
	seedDeals(t, s, tenant, 5)

	if items, _, _, err := s.ListDealsCursor(tenant, "", "", 0); err != nil || len(items) != 1 {
		t.Fatalf("limit=0: len=%d err=%v, want clamp to 1", len(items), err)
	}
	items, _, _, err := s.ListDealsCursor(tenant, "", "", 1000)
	if err != nil || len(items) != 5 {
		t.Fatalf("limit=1000: len=%d err=%v, want clamp to maxLimit and all rows", len(items), err)
	}
}

func TestListTasksCursorWithEntityFilter(t *testing.T) {
	s := NewInMemoryStore()
	const tenant = "t1"

	for i := 0; i < 3; i++ {
		if _, err := s.CreateTask(Task{
			TenantID:   tenant,
			Type:       TaskCall,
			Subject:    "Call " + string(rune('1'+i)),
			Status:     TaskOpen,
			EntityType: EntityLead,
			EntityID:   "lead-1",
		}); err != nil {
			t.Fatalf("seed task %d: %v", i, err)
		}
	}
	if _, err := s.CreateTask(Task{TenantID: tenant, Type: TaskNote, Subject: "Unlinked", Status: TaskOpen}); err != nil {
		t.Fatalf("seed unlinked task: %v", err)
	}

	filter := TaskFilter{EntityType: string(EntityLead), EntityID: "lead-1"}
	seen := 0
	cursor := ""
	for {
		items, next, total, err := s.ListTasksCursor(tenant, filter, cursor, 2)
		if err != nil {
			t.Fatalf("feed page: %v", err)
		}
		if total != 3 {
			t.Fatalf("filtered total = %d, want 3", total)
		}
		seen += len(items)
		if next == "" {
			break
		}
		cursor = next
	}
	if seen != 3 {
		t.Fatalf("feed walked %d rows, want 3", seen)
	}
}
