package services

import (
	"context"
	"gohst/app/models"
	"gohst/app/planner"
	"sort"
	"strings"
)

func (s *PlannerService) Review(ctx context.Context, a models.StaffProfile, c, id int64) (planner.Review, error) {
	if !canBrowse(a) {
		return planner.Review{}, ErrForbidden
	}
	if c <= 0 || id <= 0 {
		return planner.Review{}, ErrNotFound
	}
	out, e := s.repo.Review(ctx, a, c, id)
	return out, notFound(e)
}
func (s *PlannerService) SaveReview(ctx context.Context, a models.StaffProfile, c, id int64, input planner.ReviewCommand) (planner.ReviewReceipt, error) {
	if !canBrowse(a) {
		return planner.ReviewReceipt{}, ErrForbidden
	}
	if c <= 0 || id <= 0 || !noteRequestKey.MatchString(input.RequestKey) || input.Revision < 0 || len(input.Fingerprint) != 64 || len(input.BoardIDs) > 2000 {
		return planner.ReviewReceipt{}, ErrInvalidFilter
	}
	seen := map[int64]bool{}
	for _, id := range input.BoardIDs {
		if id <= 0 || seen[id] {
			return planner.ReviewReceipt{}, ErrInvalidFilter
		}
		seen[id] = true
	}
	input.BoardIDs = append([]int64{}, input.BoardIDs...)
	sort.Slice(input.BoardIDs, func(i, j int) bool { return input.BoardIDs[i] < input.BoardIDs[j] })
	input.View.Page = 1
	input.View.ReviewRevision = nil
	input.View.IncludeIDs = false
	v, e := planner.NormalizeCardQuery(input.View)
	if e != nil {
		return planner.ReviewReceipt{}, ErrInvalidFilter
	}
	input.View = v
	out, e := s.repo.SaveReview(ctx, a, c, id, input)
	return out, notFound(e)
}
func (s *PlannerService) Compare(ctx context.Context, a models.StaffProfile, c, id int64, q planner.ComparisonQuery) (planner.Comparison, error) {
	if !canBrowse(a) {
		return planner.Comparison{}, ErrForbidden
	}
	if q.Basis == "" {
		q.Basis = "recommended"
	}
	if q.State == "" {
		q.State = "all"
	}
	if q.Page == 0 {
		q.Page = 1
	}
	q.Query = strings.TrimSpace(q.Query)
	if c <= 0 || id <= 0 || q.OtherRun <= 0 || id == q.OtherRun || !oneOf(q.Basis, "recommended", "review") || !oneOf(q.State, "all", "added", "removed", "retained") || q.Page < 1 || q.Page > 100000 || len(q.Query) > 120 {
		return planner.Comparison{}, ErrInvalidFilter
	}
	out, e := s.repo.Compare(ctx, a, c, id, q)
	return out, notFound(e)
}

func (s *PlannerService) EngineComparison(ctx context.Context, a models.StaffProfile, c, id int64, q planner.ComparisonQuery) (planner.Comparison, error) {
	if !canBrowse(a) {
		return planner.Comparison{}, ErrForbidden
	}
	if q.Page == 0 {
		q.Page = 1
	}
	if q.State == "" {
		q.State = "all"
	}
	if c <= 0 || id <= 0 || q.Page < 1 || q.Page > 10000 || len(q.Query) > 120 || !oneOf(q.State, "all", "added", "removed", "retained") {
		return planner.Comparison{}, ErrInvalidFilter
	}
	out, e := s.repo.EngineComparison(ctx, a, c, id, q)
	return out, notFound(e)
}
func (s *PlannerService) MapVariant(ctx context.Context, a models.StaffProfile, c, id int64, variant string) (models.CampaignMapData, error) {
	if !canBrowse(a) {
		return models.CampaignMapData{}, ErrForbidden
	}
	if variant == "" {
		variant = "primary"
	}
	if c <= 0 || id <= 0 || !oneOf(variant, "primary", "gemini") {
		return models.CampaignMapData{}, ErrInvalidFilter
	}
	out, e := s.repo.Map(ctx, a, c, id, variant)
	return out, notFound(e)
}
