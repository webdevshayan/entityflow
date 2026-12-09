package activities

import (
        "encoding/json"
        "net/http/httptest"
        "testing"
)

func TestActivitiesFeed(t *testing.T) {
        store := NewInMemoryStore()

        a1 := store.Record(Activity{TenantID: "", Kind: string(KindStageChange),
                Message: "Globex renewal: qualified -> proposal", EntityType: "deal", EntityID: "d-1"})
        store.Record(Activity{TenantID: "", Kind: string(KindTaskDone),
                Message: "Call Globex completed", EntityType: "task", EntityID: "t-1"})
        a3 := store.Record(Activity{TenantID: "other", Kind: string(KindTaskDone),
                Message: "foreign tenant row", EntityType: "task", EntityID: "t-x"})
        store.Record(Activity{TenantID: "", Kind: "bogus-kind", Message: "normalized"})

        // Newest first, tenant-scoped.
        feed, total, err := store.List("", 1, 50)
        if err != nil || total != 3 || len(feed) != 3 {
                t.Fatalf("feed = %d rows (total %d, err %v), want 3", len(feed), total, err)
        }
        if feed[0].ID == a3.ID || feed[2].ID != a1.ID {
                t.Fatalf("feed order must be newest first: [%v]", feed)
        }
        if feed[0].Kind != string(KindNote) {
                t.Fatalf("bogus kind must normalize to note, got %v", feed[0].Kind)
        }

        // Entity filter with type disambiguation.
        if rows := store.ListByEntity("", "deal", "d-1"); len(rows) != 1 || rows[0].ID != a1.ID {
                t.Fatalf("entity feed = %v", rows)
        }
        if rows := store.ListByEntity("", "", "d-1"); len(rows) != 1 {
                t.Fatalf("entity feed without type = %d rows, want 1", len(rows))
        }
        if rows := store.ListByEntity("other", "", "d-1"); len(rows) != 0 {
                t.Fatalf("entity feed must be tenant-scoped, got %v", rows)
        }
}

func TestActivitiesHandler(t *testing.T) {
        store := NewInMemoryStore()
        store.Record(Activity{TenantID: "", Kind: string(KindCreated), Message: "Globex created", EntityType: "company", EntityID: "c-1"})
        srv := httptest.NewServer(NewActivitiesHandler(store))
        defer srv.Close()

        do := func(target string) map[string]any {
                resp, err := srv.Client().Get(srv.URL + target)
                if err != nil {
                        t.Fatalf("GET %s: %v", target, err)
                }
                defer resp.Body.Close()

                var out map[string]any
                if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
                        t.Fatalf("decode: %v", err)
                }

                return out
        }

        feed := do("/api/activities?page=1&limit=50")
        if data, ok := feed["data"].([]any); !ok || len(data) != 1 {
                t.Fatalf("feed = %v", feed)
        }
        if meta := feed["meta"].(map[string]any); meta["total"].(float64) != 1 {
                t.Fatalf("feed meta = %v", meta)
        }

        byEntity := do("/api/activities/entity/c-1?entity_type=company")
        if data := byEntity["data"].([]any); len(data) != 1 {
                t.Fatalf("entity feed = %v", byEntity)
        }

        none := do("/api/activities/entity/unknown")
        if data := none["data"].([]any); len(data) != 0 {
                t.Fatalf("unknown entity must be empty, got %v", none)
        }

        // Clamped attacker params must never panic.
        for _, q := range []string{"?page=999999999999999999&limit=999999999999999999", "?page=-1&limit=-1"} {
                out := do("/api/activities" + q)
                if _, ok := out["data"]; !ok {
                        t.Fatalf("clamped list broken: %v", out)
                }
        }
}
