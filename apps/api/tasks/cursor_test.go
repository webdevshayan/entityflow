package tasks

// Keyset (cursor) pagination contracts for the tasks/activities listing —
// issue #64: offset pagination breaks under concurrent inserts; the cursor
// mode anchors on (created_at DESC, id DESC) and stays stable, with the
// entity pair narrowing the walk to one activity feed.

import (
	"testing"
)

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
