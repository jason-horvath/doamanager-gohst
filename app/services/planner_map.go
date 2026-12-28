package services

import (
	"context"
	"gohst/app/models"
	"gohst/app/planner"
)

func (s *PlannerService) MapWorkbench(ctx context.Context, a models.StaffProfile, c, id int64, variant string) (planner.MapWorkbench, error) {
	if !canBrowse(a) {
		return planner.MapWorkbench{}, ErrForbidden
	}
	if variant == "" {
		variant = "primary"
	}
	if c <= 0 || id <= 0 || !oneOf(variant, "primary", "gemini") {
		return planner.MapWorkbench{}, ErrInvalidFilter
	}
	v, e := s.repo.MapWorkbench(ctx, a, c, id, variant)
	return v, notFound(e)
}
