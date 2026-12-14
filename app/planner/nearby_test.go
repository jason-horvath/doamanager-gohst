package planner

import (
	"math"
	"testing"
)

func TestNearbyAudienceAndSeparateSampleStatistics(t *testing.T) {
	ptr := func(v float64) *float64 { return &v }
	for _, v := range []struct {
		tab, daily *float64
		want       *float64
		source     string
	}{
		{ptr(12000.5), ptr(800), ptr(12000.5), "tab18_plus"}, {ptr(0), ptr(500.25), ptr(14007), "dec_28"}, {nil, nil, nil, "unknown"}, {ptr(math.NaN()), ptr(math.Inf(1)), nil, "unknown"}, {ptr(-1), ptr(-2), nil, "unknown"}, {nil, ptr(math.MaxFloat64), nil, "unknown"},
	} {
		got, source := NearbyAudience(v.tab, v.daily)
		if source != v.source || (got == nil) != (v.want == nil) || got != nil && *got != *v.want {
			t.Fatal(got, source, v)
		}
	}
	stats := NearbyStats([]NearbyBoard{{Impressions: ptr(100), AudienceSource: "tab18_plus"}, {Impressions: ptr(300), AudienceSource: "tab18_plus"}, {Impressions: ptr(1000), AudienceSource: "dec_28"}, {AudienceSource: "unknown"}})
	if stats.Measured != 2 || stats.Estimated != 1 || stats.Unknown != 1 || *stats.MeasuredMedian != 200 || *stats.EstimatedMedian != 1000 {
		t.Fatal(stats)
	}
	empty := NearbyStats(nil)
	if empty.MeasuredMedian != nil || empty.EstimatedMedian != nil {
		t.Fatal(empty)
	}
}
