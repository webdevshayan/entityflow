// Package limiter provides a fixed-window rate limiter used to blunt
// brute-force attempts on authentication endpoints (issue #13).
package limiter

import (
	"testing"
	"time"
)

// TestAllowWithinBudgetThenBlocked: after `limit` attempts the key is
// blocked for the rest of the window, with a Retry-After hint.
func TestAllowWithinBudgetThenBlocked(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	l := New(3, time.Hour)
	l.now = func() time.Time { return now }

	for i := 0; i < 3; i++ {
		allowed, retry := l.Allow("1.2.3.4")
		if !allowed {
			t.Fatalf("attempt %d rejected before the limit", i+1)
		}
		if retry != 0 {
			t.Fatalf("attempt %d returned retryAfter %d, want 0", i+1, retry)
		}
	}

	allowed, retry := l.Allow("1.2.3.4")
	if allowed {
		t.Fatal("attempt 4 allowed after the limit was exhausted")
	}
	if retry < 1 || retry > 3600 {
		t.Fatalf("retryAfter = %d, want 1..3600", retry)
	}

	// A different key has its own budget.
	if allowed, _ := l.Allow("5.6.7.8"); !allowed {
		t.Fatal("second key wrongly shares the first key's budget")
	}
}

// TestWindowResetRestoresBudget: once the window slides past its start the
// key's budget is fully restored.
func TestWindowResetRestoresBudget(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	l := New(1, time.Minute)
	l.now = func() time.Time { return now }

	if allowed, _ := l.Allow("k"); !allowed {
		t.Fatal("first attempt rejected")
	}
	if allowed, _ := l.Allow("k"); allowed {
		t.Fatal("second attempt allowed within the same window")
	}

	now = now.Add(time.Minute + time.Second)
	if allowed, _ := l.Allow("k"); !allowed {
		t.Fatal("budget not restored after the window elapsed")
	}
}
