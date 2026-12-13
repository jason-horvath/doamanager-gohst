package creative

import (
	"testing"
	"time"
)

func TestCountdownPreservesSourceClockAndTokens(t *testing.T) {
	now := time.Date(2027, 1, 1, 5, 0, 0, 0, time.UTC)
	if got := Countdown("2027-01-02T01:02", "DD days HH hours MM minutes SS seconds", now); got != "1 days 1 hours 2 minutes 0 seconds" {
		t.Fatal(got)
	}
	if got := Countdown("2027-01-02T01:02", "DD days", now); got != "2 days" {
		t.Fatal(got)
	}
	if got := Countdown("2026-12-31T12:00", "DD days", now); got != "0" {
		t.Fatal(got)
	}
}
