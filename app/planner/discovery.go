package planner

import (
	"gohst/app/media"
	"gohst/app/models"
	"strings"
	"time"
)

const DiscoveryLimit = 20000

func ReferenceBrand(id int64, name string) string {
	name = strings.ToLower(strings.TrimSpace(name))
	switch id {
	case 2399, 1341, 2460:
		return "clear_channel"
	case 2400, 9159, 9067, 2466, 2461:
		return "lamar"
	case 2401, 1342, 2467, 2465, 8643, 6407:
		return "outfront"
	}
	for _, v := range []struct{ prefix, brand string }{{"clear channel", "clear_channel"}, {"lamar", "lamar"}, {"outfront", "outfront"}} {
		if strings.HasPrefix(name, v.prefix) {
			return v.brand
		}
	}
	return ""
}

type DiscoveryQuery struct {
	BoardID     int64
	Status      string
	Reference   string
	Scope       string
	MarketID    int64
	VendorID    int64
	Anchor      int
	RadiusMiles float64
	Query       string
	Sort        string
	Page        int
	Fingerprint string
}
type DiscoveryRow struct {
	ResponseStatus       string             `json:"response_status"`
	VendorRequestState   string             `json:"vendor_request_state"`
	Board                models.MediaBoard  `json:"board"`
	Status               string             `json:"status"`
	ReferenceBrand       string             `json:"reference_brand"`
	Quote                *models.MediaQuote `json:"quote,omitempty"`
	Hidden               bool               `json:"hidden"`
	Generated            bool               `json:"generated"`
	DistanceMiles        *float64           `json:"distance_miles"`
	Anchor               *int               `json:"anchor"`
	MarketMatch          bool               `json:"market_match"`
	FormatMatch          bool               `json:"format_match"`
	Blacklisted          bool               `json:"blacklisted"`
	ExcludedLocation     bool               `json:"excluded_location"`
	Captured             bool               `json:"captured"`
	CapturedEligible     bool               `json:"captured_eligible"`
	CapturedReason       string             `json:"captured_reason"`
	CapturedQuoteChanged bool               `json:"captured_quote_changed"`
	Baseline             bool               `json:"baseline"`
	Impressions          *float64           `json:"impressions"`
	AudienceSource       string             `json:"audience_source"`
	Facing               string             `json:"facing"`
	Read                 string             `json:"read"`
}
type DiscoveryCount struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	Count int    `json:"count"`
}
type Discovery struct {
	MarketID         int64                 `json:"market_id"`
	VendorID         int64                 `json:"vendor_id"`
	Anchor           int                   `json:"anchor"`
	FlightStart      string                `json:"flight_start"`
	FlightEnd        string                `json:"flight_end"`
	RunID            int64                 `json:"run_id"`
	SourceID         int64                 `json:"source_id"`
	SourceCapturedAt time.Time             `json:"source_captured_at"`
	ObservedAt       time.Time             `json:"observed_at"`
	Fingerprint      string                `json:"fingerprint"`
	RadiusMiles      float64               `json:"radius_miles"`
	Anchors          []Anchor              `json:"anchors"`
	ScopeTotal       int                   `json:"scope_total"`
	ReferenceTotal   int                   `json:"reference_total"`
	StatusCounts     []DiscoveryCount      `json:"status_counts"`
	Markets          []models.FlightOption `json:"markets"`
	Vendors          []models.FlightOption `json:"vendors"`
	Items            []DiscoveryRow        `json:"items"`
	Total            int                   `json:"total"`
	Page             int                   `json:"page"`
	Warnings         []string              `json:"warnings"`
}

func DiscoveryStatus(r DiscoveryRow, from, until string) string {
	if r.VendorRequestState == "declined" {
		return "vendor_declined"
	}
	if r.Quote == nil {
		return "missing"
	}
	if r.Hidden {
		return "hidden"
	}
	if r.Generated {
		return "generated"
	}
	q := r.Quote
	if q.Available == 2 {
		return "declined"
	}
	if q.Available != 1 {
		return "unanswered"
	}
	if !media.ValidMoney(q.Rate) || media.Zero(q.Rate).Sign() <= 0 {
		return "invalid_price"
	}
	a, e := time.Parse("2006-01-02", from)
	b, f := time.Parse("2006-01-02", until)
	if e != nil || f != nil {
		return "dates"
	}
	for _, d := range []struct {
		v     string
		start bool
	}{{q.Start, true}, {q.End, false}} {
		if d.v == "" || d.v == "0000-00-00" {
			continue
		}
		v, ok := quoteDate(d.v)
		if !ok || d.start && v.After(a) || !d.start && v.Before(b) {
			return "dates"
		}
	}
	return "available"
}

var DiscoveryStatuses = []DiscoveryCount{{Key: "vendor_declined", Label: "Vendor declined the RFP"}, {Key: "missing", Label: "No current response"}, {Key: "declined", Label: "Board declined"}, {Key: "hidden", Label: "Hidden response"}, {Key: "generated", Label: "AI-generated draft only"}, {Key: "invalid_price", Label: "Unusable price"}, {Key: "dates", Label: "Flight dates not covered"}, {Key: "unanswered", Label: "Unanswered / other response"}, {Key: "available", Label: "Available vendor response"}}

func DiscoveryBasicScope(r DiscoveryRow) bool {
	return r.MarketMatch && r.FormatMatch && !r.Blacklisted && !r.ExcludedLocation
}
func DiscoveryQuoteEqual(a, b models.MediaQuote) bool { a.Notes = ""; b.Notes = ""; return a == b }

func ReferenceIDs() []int64 {
	return []int64{2399, 2400, 2401, 1341, 2460, 9159, 9067, 2466, 2461, 1342, 2467, 2465, 8643, 6407}
}
