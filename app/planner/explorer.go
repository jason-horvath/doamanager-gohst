package planner

import (
	"errors"
	"regexp"
	"strings"
)

var cardTargetZIP = regexp.MustCompile(`^zip:[0-9]{5}$`)

// NormalizeCardQuery is shared by browsing and revisioned personal review views.
// SQL expressions belong in the repository; callers can only choose these keys.
func NormalizeCardQuery(q CardQuery) (CardQuery, error) {
	if q.Page == 0 {
		q.Page = 1
	}
	if q.Variant == "" {
		q.Variant = "primary"
	}
	if q.State == "" {
		q.State = "all"
	}
	if q.Sort == "" {
		q.Sort = "rank"
	}
	if q.Direction == "" {
		q.Direction = "auto"
	}
	if q.ZIP == "" {
		q.ZIP = "all"
	}
	if q.History == "" {
		q.History = "all"
	}
	if q.Tier == "" {
		q.Tier = "all"
	}
	q.Query = strings.TrimSpace(q.Query)
	one := func(v string, choices ...string) bool {
		for _, c := range choices {
			if v == c {
				return true
			}
		}
		return false
	}
	if e := NormalizeMapPreferences(q.Map); e != nil {
		return q, e
	}
	if q.FocusID < 0 || q.Page < 1 || q.Page > 10000 || q.MarketID < 0 || q.VendorID < 0 || len(q.Query) > 150 || len(q.Tier) > 100 || (!one(q.Tier, "all", "none") && (!strings.HasPrefix(q.Tier, "tier:") || len(q.Tier) == 5)) || q.ReviewRevision != nil && *q.ReviewRevision < 0 ||
		!one(q.Variant, "primary", "gemini") || !one(q.State, "all", "recommended", "alternatives", "eligible", "current", "blocked", "purchased", "checked", "overlap", "candidate_only", "unused") ||
		!one(q.Sort, "rank", "score", "cost", "cpm", "impressions", "distance", "unit", "market", "location", "vendor", "tier") || !one(q.Direction, "auto", "asc", "desc") ||
		!one(q.History, "all", "either", "client", "agency", "both", "none", "unknown") || !one(q.ZIP, "all", "inside", "border", "unclassified") && !cardTargetZIP.MatchString(q.ZIP) {
		return q, errors.New("invalid board exploration filters")
	}
	return q, nil
}
