package mailarchive

import (
	"testing"
	"time"
)

func TestMySQLSourceTimestampProjection(t *testing.T) {
	for _, raw := range []string{"2020-05-01 07:50:05", "2020-05-01 07:50:05.000000", "2020-05-01 07:50:05.123456"} {
		v := date(raw)
		if v == nil {
			t.Fatal("Valid MySQL timestamp lost", raw)
		}
		if v.(time.Time).Hour() != 7 {
			t.Fatal("Source clock changed")
		}
	}
	if date("2020-05-01 07:50:05.123456").(time.Time).Nanosecond() != 123456000 {
		t.Fatal("Microseconds lost")
	}
	for _, raw := range []string{"0000-00-00 00:00:00.000000", "2020-02-31 12:00:00.000000", "2026-03-08 02:30:00.000000", "2020-01-01 12:00:00.bad"} {
		if date(raw) != nil {
			t.Fatal("Invalid source timestamp fabricated", raw)
		}
	}
}
