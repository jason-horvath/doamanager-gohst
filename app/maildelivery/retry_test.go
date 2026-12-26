package maildelivery

import (
	"testing"
	"time"
)

func TestTemporaryFailurePolicy(t *testing.T) {
	for _, v := range []struct {
		state, code, stage string
		retry              bool
	}{{"failed", "451", "final_acknowledgment", true}, {"failed", "421", "recipient", true}, {"failed", "550", "recipient", false}, {"failed", "451", "authentication", false}, {"failed", "transport_failure", "connect", true}, {"failed", "transport_failure", "tls", false}, {"uncertain", "transport_failure", "body", false}, {"blocked", "preflight_changed", "preflight", false}, {"accepted", "250", "final_acknowledgment", false}} {
		if TemporaryNonAcceptance(Outcome{State: v.state, Code: v.code, Stage: v.stage}) != v.retry {
			t.Fatal(v)
		}
	}
	previous := time.Duration(0)
	for used := 0; used <= 5; used++ {
		d := RetryDelay(17, used+1, used)
		if d < time.Minute*time.Duration(1<<used) || d > time.Minute*time.Duration(1<<used)+30*time.Second || d <= previous {
			t.Fatal("unbounded or non-increasing backoff", d)
		}
		previous = d
	}
	if _, e := ScheduledTime("2026-03-08T02:30"); e == nil {
		t.Fatal("nonexistent Eastern clock time")
	}
	if _, e := ScheduledTime("2030-01-01T12:30"); e != nil {
		t.Fatal(e)
	}
}
