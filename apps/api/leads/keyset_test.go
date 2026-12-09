package leads

// Keyset (cursor) listing contract: the search lead-scan walks this
// enumeration, so it must stay correct under concurrent inserts (issue #64)
// — no duplicates, no skips, regardless of insert timing.

import (
	"testing"
)

func TestListCursorWalkCoversAll(t *testing.T) {
	s := NewInMemoryStore()
	const tenant = "t1"

	const total = 7
	for i := 0; i < total; i++ {
		if _, err := s.Create(Lead{TenantID: tenant, Name: "Lead " + string(rune('A'+i)), Email: "x@example.com"}); err != nil {
			t.Fatalf("seed lead %d: %v", i, err)
		}
	}

	seen := map[string]int{}
	cursor := ""
	pages := 0
	for {
		items, next, totalRows, err := s.ListCursor(tenant, cursor, 3)
		if err != nil {
			t.Fatalf("page: %v", err)
		}
		if totalRows != total {
			t.Fatalf("total = %d, want %d", totalRows, total)
		}
		for _, lead := range items {
			seen[lead.ID]++
		}
		pages++
		if next == "" {
			break
		}
		cursor = next
		if pages > total+2 {
			t.Fatal("walk did not terminate")
		}
	}

	if len(seen) != total {
		t.Fatalf("saw %d unique rows, want %d", len(seen), total)
	}
	for id, n := range seen {
		if n != 1 {
			t.Fatalf("id %s served %d times", id, n)
		}
	}
}

func TestListCursorStableUnderInserts(t *testing.T) {
	s := NewInMemoryStore()
	const tenant = "t1"

	for i := 0; i < 4; i++ {
		if _, err := s.Create(Lead{TenantID: tenant, Name: "Original " + string(rune('A'+i))}); err != nil {
			t.Fatalf("seed: %v", err)
		}
	}

	page1, next, _, err := s.ListCursor(tenant, "", 2)
	if err != nil || len(page1) != 2 || next == "" {
		t.Fatalf("page1: len=%d next=%q err=%v", len(page1), next, err)
	}
	page1IDs := map[string]bool{page1[0].ID: true, page1[1].ID: true}

	// Concurrent inserts between pages.
	for i := 0; i < 2; i++ {
		if _, err := s.Create(Lead{TenantID: tenant, Name: "Newcomer"}); err != nil {
			t.Fatalf("insert: %v", err)
		}
	}

	page2, _, _, err := s.ListCursor(tenant, next, 10)
	if err != nil {
		t.Fatalf("page2: %v", err)
	}
	if len(page2) != 2 {
		t.Fatalf("page2 rows = %d, want 2 originals only", len(page2))
	}
	for _, lead := range page2 {
		if page1IDs[lead.ID] {
			t.Errorf("lead %s re-served after cursor — keyset broken", lead.ID)
		}
	}
}
