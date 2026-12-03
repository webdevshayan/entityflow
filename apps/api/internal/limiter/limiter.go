// Package limiter provides a fixed-window rate limiter used to blunt
// brute-force attempts on authentication endpoints (issue #13).
package limiter

import (
	"sync"
	"time"
)

// Limiter allows at most limit attempts per window per key. Once the budget
// is exhausted the key is blocked until its window elapses.
type Limiter struct {
	limit     int
	window    time.Duration
	now       func() time.Time
	mu        sync.Mutex
	counts    map[string]int
	windows   map[string]time.Time
	lastSweep time.Time
}

// New builds a limiter with the given per-key budget and window length.
func New(limit int, window time.Duration) *Limiter {
	return NewAt(limit, window, time.Now)
}

// NewAt builds a limiter driven by a caller-supplied clock. Production uses
// time.Now (see New); tests inject a fake clock so window resets are
// verified deterministically, with no sleeps.
func NewAt(limit int, window time.Duration, now func() time.Time) *Limiter {
	if now == nil {
		now = time.Now
	}

	return &Limiter{
		limit:     limit,
		window:    window,
		now:       now,
		counts:    make(map[string]int),
		windows:   make(map[string]time.Time),
		lastSweep: now(),
	}
}

// Allow records one attempt for key. It reports whether the attempt is
// within budget and, when rejected, how many seconds until the window
// resets (for the Retry-After header).
func (l *Limiter) Allow(key string) (bool, int) {
	l.mu.Lock()
	defer l.mu.Unlock()

	now := l.now()
	if now.Sub(l.lastSweep) >= l.window {
		l.sweep(now)
		l.lastSweep = now
	}

	if start, active := l.windows[key]; active && now.Sub(start) >= l.window {
		delete(l.counts, key)
		delete(l.windows, key)
	}

	if _, active := l.windows[key]; !active {
		l.windows[key] = now
		l.counts[key] = 0
	}

	l.counts[key]++
	if l.counts[key] > l.limit {
		remaining := l.window - now.Sub(l.windows[key])
		seconds := int(remaining.Seconds())
		if seconds < 1 {
			seconds = 1
		}

		return false, seconds
	}

	return true, 0
}

// sweep drops every expired window in one pass. Keys that stop arriving
// would otherwise stay in the maps forever: the login limiter is keyed on
// unauthenticated client addresses, so without the sweep an attacker (or
// ordinary IPv6 churn) grows the maps without bound. Sweep runs at most
// once per window, so the amortized cost is O(live keys) per window.
func (l *Limiter) sweep(now time.Time) {
	for key, start := range l.windows {
		if now.Sub(start) >= l.window {
			delete(l.counts, key)
			delete(l.windows, key)
		}
	}
}
