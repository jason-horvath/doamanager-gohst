package creative

import (
	"strconv"
	"strings"
	"time"
)

// Countdown follows the source's New York clock and token/rounding rules.
func CountdownDate(raw string) (time.Time, bool) {
	zone, e := time.LoadLocation("America/New_York")
	if e != nil {
		return time.Time{}, false
	}
	for _, layout := range []string{"2006-01-02T15:04", "2006-01-02 15:04:05", "2006-01-02 15:04", "2006-01-02"} {
		if t, e := time.ParseInLocation(layout, raw, zone); e == nil {
			return t, true
		}
	}
	return time.Time{}, false
}
func Countdown(raw, format string, now time.Time) string {
	target, ok := CountdownDate(raw)
	if !ok {
		return "Countdown"
	}
	seconds := target.Unix() - now.Unix()
	if seconds <= 0 {
		return "0"
	}
	days := seconds / 86400
	if !strings.Contains(format, "HH") {
		days++
	}
	return strings.NewReplacer("DD", strconv.FormatInt(days, 10), "HH", strconv.FormatInt(seconds%86400/3600, 10), "MM", strconv.FormatInt(seconds%3600/60, 10), "SS", strconv.FormatInt(seconds%60, 10)).Replace(format)
}
