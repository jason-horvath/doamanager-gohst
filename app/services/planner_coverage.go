package services

import (
	"context"
	"gohst/app/models"
	"gohst/app/planner"
	"strings"
)

func (s *PlannerService) Coverage(ctx context.Context, a models.StaffProfile, c, id int64, q planner.CoverageQuery) (planner.PlanImpact, error) {
	if !canBrowse(a) {
		return planner.PlanImpact{}, ErrForbidden
	}
	if q.Variant == "" {
		q.Variant = "primary"
	}
	if q.Basis == "" {
		q.Basis = "recommended"
	}
	if q.State == "" {
		q.State = "all"
	}
	if q.Eligibility == "" {
		q.Eligibility = "all"
	}
	if q.Page == 0 {
		q.Page = 1
	}
	q.Query = strings.TrimSpace(q.Query)
	if c <= 0 || id <= 0 || q.Page < 1 || q.Page > 10000 || q.MarketID < -1 || len(q.Query) > 150 || !oneOf(q.Variant, "primary", "gemini") || !oneOf(q.Basis, "recommended", "review") || !oneOf(q.State, "all", "kept", "new", "restored", "omitted", "unused", "other", "unlinked") || !oneOf(q.Eligibility, "all", "eligible", "blocked", "not_captured") {
		return planner.PlanImpact{}, ErrInvalidFilter
	}
	out, e := s.repo.Coverage(ctx, a, c, id, q)
	return out, notFound(e)
}
