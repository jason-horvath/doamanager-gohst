package maildelivery

import (
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"gohst/app/confirmation"
	"strconv"
	"time"
)

// TemporaryNonAcceptance never treats unknown post-body transport outcomes as safe retries.
func TemporaryNonAcceptance(o Outcome) bool {
	if o.State != "failed" || o.Stage == "authentication" || o.Stage == "tls" || o.Stage == "starttls" {
		return false
	}
	if o.Stage == "sendgrid_api" {
		return o.Code == "http_429"
	}
	if code, e := strconv.Atoi(o.Code); e == nil {
		return code >= 400 && code < 500
	}
	if o.Code != "transport_failure" {
		return false
	}
	switch o.Stage {
	case "connect", "greeting", "sender", "recipient", "data_command":
		return true
	}
	return false
}
func RetryDelay(notice int64, attempt, used int) time.Duration {
	if used < 0 {
		used = 0
	}
	if used > 5 {
		used = 5
	}
	sum := sha256.Sum256([]byte(fmt.Sprintf("%d:%d", notice, attempt)))
	return time.Minute*time.Duration(1<<used) + time.Second*time.Duration(binary.BigEndian.Uint16(sum[:2])%31)
}
func ScheduledTime(value string) (time.Time, error) {
	if value == "" {
		return time.Time{}, nil
	}
	if t, e := time.Parse(time.RFC3339, value); e == nil {
		return t, nil
	}
	if t, ok := confirmation.LocalTime(value); ok {
		return t, nil
	}
	return time.Time{}, fmt.Errorf("Use a real scheduled date/time in Eastern time or an RFC3339 timestamp")
}
