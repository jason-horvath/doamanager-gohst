package services

import (
	"context"
	"gohst/app/models"
	"gohst/app/planner"
	"math"
	"strings"
)

func (s *PlannerService) Discovery(ctx context.Context, a models.StaffProfile, c, id int64, q planner.DiscoveryQuery) (planner.Discovery, error) {
	if !canBrowse(a) {
		return planner.Discovery{}, ErrForbidden
	}
	if q.Status == "" {
		q.Status = "all"
	}
	if q.Reference == "" {
		q.Reference = "all"
	}
	if q.Scope == "" {
		q.Scope = "all"
	}
	if q.Sort == "" {
		q.Sort = "distance"
	}
	if q.Page == 0 {
		q.Page = 1
	}
	q.Query = strings.TrimSpace(q.Query)
	validStatus := q.Status == "all"
	for _, s := range planner.DiscoveryStatuses {
		validStatus = validStatus || q.Status == s.Key
	}
	if c <= 0 || id <= 0 || !validStatus || q.Page < 1 || q.Page > 10000 || q.MarketID < 0 || q.VendorID < 0 || q.Anchor < -2 || q.Anchor >= 2000 || math.IsNaN(q.RadiusMiles) || math.IsInf(q.RadiusMiles, 0) || q.RadiusMiles < .1 || q.RadiusMiles > 150 || len(q.Query) > 150 || q.Fingerprint != "" && len(q.Fingerprint) != 64 || !oneOf(q.Reference, "all", "only", "exclude") || !oneOf(q.Scope, "all", "basic", "outside", "captured", "baseline") || !oneOf(q.Sort, "distance", "unit", "vendor", "status") {
		return planner.Discovery{}, ErrInvalidFilter
	}
	out, e := s.repo.Discovery(ctx, a, c, id, q)
	return out, notFound(e)
}

func (s *PlannerService) DiscoveryNearby(ctx context.Context, a models.StaffProfile, c, id int64, scope planner.DiscoveryQuery, q planner.NearbyQuery) (planner.Nearby, error) {
	if !canBrowse(a) {
		return planner.Nearby{}, ErrForbidden
	}
	if c <= 0 || id <= 0 || q.BoardID <= 0 || q.RadiusMiles < .1 || q.RadiusMiles > 25 || math.IsNaN(q.RadiusMiles) || math.IsInf(q.RadiusMiles, 0) || q.Limit < 1 || q.Limit > 50 || scope.Anchor < -2 || scope.Anchor >= 2000 || scope.MarketID < 0 || scope.VendorID < 0 || scope.RadiusMiles < .1 || scope.RadiusMiles > 150 || math.IsNaN(scope.RadiusMiles) || math.IsInf(scope.RadiusMiles, 0) || len(scope.Fingerprint) != 64 {
		return planner.Nearby{}, ErrInvalidFilter
	}
	out, e := s.repo.DiscoveryNearby(ctx, a, c, id, scope, q)
	return out, notFound(e)
}
