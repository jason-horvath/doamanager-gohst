package services

import (
	"context"
	"gohst/app/models"
	"gohst/app/planner"
	"math"
)

func (s *PlannerService) Nearby(ctx context.Context, a models.StaffProfile, c, id int64, q planner.NearbyQuery) (planner.Nearby, error) {
	if !canBrowse(a) {
		return planner.Nearby{}, ErrForbidden
	}
	if c <= 0 || id <= 0 || q.BoardID <= 0 || math.IsNaN(q.RadiusMiles) || math.IsInf(q.RadiusMiles, 0) || q.RadiusMiles < 0.1 || q.RadiusMiles > 25 || q.Limit < 1 || q.Limit > 50 {
		return planner.Nearby{}, ErrInvalidFilter
	}
	out, e := s.repo.Nearby(ctx, a, c, id, q)
	return out, notFound(e)
}
