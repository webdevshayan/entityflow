package main

import (
	"testing"
	"time"

	"github.com/webdevshayan/entityflow/apps/api/internal/llm"
)

// TestPortFromEnv is table-driven: one row per PORT parsing behavior.
func TestPortFromEnv(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want int
	}{
		{name: "empty falls back to 8080", raw: "", want: 8080},
		{name: "valid port passes through", raw: "3000", want: 3000},
		{name: "junk falls back to 8080", raw: "8080; rm -rf /", want: 8080},
		{name: "out of range falls back to 8080", raw: "99999", want: 8080},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := portFromEnv(tt.raw); got != tt.want {
				t.Errorf("portFromEnv(%q) = %d, want %d", tt.raw, got, tt.want)
			}
		})
	}
}

// TestServerTimeoutBudget pins the deadline invariant that keeps
// slow-but-successful chat replies deliverable: the server's write deadline
// must cover a full body read plus one provider call plus slack — otherwise
// http.Server kills valid responses mid-write — while idle connections are
// still reaped on their own schedule.
func TestServerTimeoutBudget(t *testing.T) {
	worstCase := readTimeout + llm.DefaultTimeout
	if writeTimeout <= worstCase {
		t.Fatalf("writeTimeout %s must strictly exceed the worst case (readTimeout %s + provider timeout %s) or valid chat responses are killed mid-write", writeTimeout, readTimeout, llm.DefaultTimeout)
	}
	if writeTimeout > worstCase+30*time.Second {
		t.Fatalf("writeTimeout %s far exceeds the worst case (%s) — shrink the slack so dead connections are not held open", writeTimeout, worstCase)
	}
	if idleTimeout <= writeTimeout {
		t.Fatalf("idleTimeout %s must exceed writeTimeout %s so an in-flight response is never reaped as idle", idleTimeout, writeTimeout)
	}
	if readHeaderTimeout >= readTimeout {
		t.Fatalf("readHeaderTimeout %s should stay below readTimeout %s so slowloris header dribble dies first", readHeaderTimeout, readTimeout)
	}
}
