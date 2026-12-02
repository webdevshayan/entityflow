package main

import "testing"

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
