package planner

import (
	"gohst/app/models"
	"math"
	"sort"
	"time"
)

type NearbyQuery struct {
	BoardID     int64
	RadiusMiles float64
	Limit       int
}
type NearbyBoard struct {
	Board            models.MediaBoard `json:"board"`
	DistanceMiles    float64           `json:"distance_miles"`
	Impressions      *float64          `json:"impressions"`
	AudienceSource   string            `json:"audience_source"`
	Tab18Plus        *float64          `json:"tab18_plus"`
	DailyCirculation *float64          `json:"daily_circulation"`
	Facing           string            `json:"facing"`
	Read             string            `json:"read"`
}
type NearbyFrozen struct {
	Impressions    *float64 `json:"impressions"`
	AudienceSource string   `json:"audience_source"`
	DemographicID  int64    `json:"demographic_id"`
	Eligible       bool     `json:"eligible"`
}
type NearbyStatistics struct {
	Measured        int      `json:"measured"`
	Estimated       int      `json:"estimated"`
	Unknown         int      `json:"unknown"`
	MeasuredMedian  *float64 `json:"measured_median"`
	EstimatedMedian *float64 `json:"estimated_median"`
}
type Nearby struct {
	RunID            int64            `json:"run_id"`
	SourceID         int64            `json:"source_id"`
	SourceCapturedAt time.Time        `json:"source_captured_at"`
	ObservedAt       time.Time        `json:"observed_at"`
	Fingerprint      string           `json:"fingerprint"`
	RadiusMiles      float64          `json:"radius_miles"`
	Limit            int              `json:"limit"`
	Total            int              `json:"total"`
	Truncated        bool             `json:"truncated"`
	Current          NearbyBoard      `json:"current"`
	Frozen           *NearbyFrozen    `json:"frozen,omitempty"`
	Items            []NearbyBoard    `json:"items"`
	Statistics       NearbyStatistics `json:"statistics"`
}

// NearbyAudience retains the source comparison's generic four-week basis. It
// deliberately does not substitute campaign-specific demographic observations.
func NearbyAudience(tab, daily *float64) (*float64, string) {
	positive := func(v *float64) bool { return v != nil && *v > 0 && !math.IsNaN(*v) && !math.IsInf(*v, 0) }
	if positive(tab) {
		v := *tab
		return &v, "tab18_plus"
	}
	if positive(daily) {
		v := *daily * 28
		if !math.IsInf(v, 0) {
			return &v, "dec_28"
		}
	}
	return nil, "unknown"
}
func NearbyStats(rows []NearbyBoard) NearbyStatistics {
	out := NearbyStatistics{}
	measured, estimated := []float64{}, []float64{}
	for _, b := range rows {
		if b.Impressions == nil {
			out.Unknown++
			continue
		}
		switch b.AudienceSource {
		case "tab18_plus":
			out.Measured++
			measured = append(measured, *b.Impressions)
		case "dec_28":
			out.Estimated++
			estimated = append(estimated, *b.Impressions)
		default:
			out.Unknown++
		}
	}
	median := func(values []float64) *float64 {
		if len(values) == 0 {
			return nil
		}
		sort.Float64s(values)
		v := values[len(values)/2]
		if len(values)%2 == 0 {
			v = values[len(values)/2-1]/2 + v/2
		}
		return &v
	}
	out.MeasuredMedian = median(measured)
	out.EstimatedMedian = median(estimated)
	return out
}
