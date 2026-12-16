package plugins

import (
	"testing"
	"time"
)

func TestParseDurationExpr(t *testing.T) {
	cases := []struct {
		in   string
		want time.Duration
	}{
		{"45s", 45 * time.Second},
		{"30m", 30 * time.Minute},
		{"2h", 2 * time.Hour},
		{"2h30m", 2*time.Hour + 30*time.Minute},
		{"1d12h", 36 * time.Hour},
		{"1w", 7 * 24 * time.Hour},
	}
	for _, tc := range cases {
		got, err := parseDurationExpr(tc.in)
		if err != nil {
			t.Fatalf("parseDurationExpr(%q) unexpected error: %v", tc.in, err)
		}
		if got != tc.want {
			t.Fatalf("parseDurationExpr(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}

	for _, bad := range []string{"", "0m", "-5m", "10", "2x", "abc", "h30"} {
		if got, err := parseDurationExpr(bad); err == nil {
			t.Fatalf("parseDurationExpr(%q) expected error, got %v", bad, got)
		}
	}
}

func TestFormatDurationShort(t *testing.T) {
	if got := formatDurationShort(2*time.Hour + 30*time.Minute); got != "2h 30m" {
		t.Fatalf("expected %q, got %q", "2h 30m", got)
	}
	if got := formatDurationShort(7 * 24 * time.Hour); got != "1w" {
		t.Fatalf("expected %q, got %q", "1w", got)
	}
}
