package services

import (
	"context"
	"gohst/app/models"
	"math"
	"regexp"
	"sort"
	"strings"
)

type GeographyRepository interface {
	Classify(context.Context, models.StaffProfile, int64, models.GeographyBatch) (models.GeographyBatchResult, error)
	Status(context.Context, models.StaffProfile, int64) (models.GeographyStatus, error)
	Query(context.Context, models.StaffProfile, int64, models.GeographyQuery) (models.GeographyResult, error)
}
type GeographyService struct{ repo GeographyRepository }

func NewGeographyService(r GeographyRepository) *GeographyService { return &GeographyService{r} }
func (s *GeographyService) Status(ctx context.Context, a models.StaffProfile, campaign int64) (models.GeographyStatus, error) {
	if !canBrowse(a) {
		return models.GeographyStatus{}, ErrForbidden
	}
	if campaign <= 0 {
		return models.GeographyStatus{}, ErrNotFound
	}
	d, e := s.repo.Status(ctx, a, campaign)
	return d, notFound(e)
}

var geographyZIP = regexp.MustCompile(`^[0-9]{5}$`)

func geographyQuery(q models.GeographyQuery) (models.GeographyQuery, error) {
	if q.Kind == "" {
		q.Kind = "zip"
	}
	if q.Mode == "" {
		q.Mode = "shapes"
	}
	if q.SnapshotID <= 0 || q.DatasetID <= 0 || !oneOf(q.Mode, "shapes", "neighbors", "union", "classify", "issues", "memberships", "facts", "catalog") || !oneOf(q.Kind, "zip", "county", "market") || q.Offset < 0 || q.Offset > 1000000 || math.IsNaN(q.BorderMiles) || math.IsInf(q.BorderMiles, 0) || q.BorderMiles < 0 || q.BorderMiles > 10 || len(q.Codes) > 100 {
		return q, ErrInvalidFilter
	}
	unique := map[string]bool{}
	codes := []string{}
	for _, code := range q.Codes {
		code = strings.TrimSpace(code)
		if code == "" || len(code) > 100 || strings.ContainsAny(code, "\x00\r\n") || (q.Kind == "zip" && !geographyZIP.MatchString(code)) {
			return q, ErrInvalidFilter
		}
		if !unique[code] {
			unique[code] = true
			codes = append(codes, code)
		}
	}
	sort.Strings(codes)
	q.Codes = codes
	if q.Bounds != nil {
		b := q.Bounds
		for _, v := range []float64{b.West, b.South, b.East, b.North} {
			if math.IsNaN(v) || math.IsInf(v, 0) {
				return q, ErrInvalidFilter
			}
		}
		if b.West < -180 || b.West > 180 || b.East < -180 || b.East > 180 || b.South < -90 || b.North > 90 || b.South >= b.North {
			return q, ErrInvalidFilter
		}
	}
	if oneOf(q.Mode, "neighbors", "union", "classify", "facts") && (q.Kind != "zip" || len(codes) == 0) {
		return q, ErrInvalidFilter
	}
	if q.Mode == "shapes" && len(codes) == 0 && q.Bounds == nil {
		return q, ErrInvalidFilter
	}
	if q.Mode == "memberships" && (q.Kind != "market" || len(codes) == 0) {
		return q, ErrInvalidFilter
	}
	if q.Mode == "classify" {
		if q.Latitude == nil || q.Longitude == nil || math.IsNaN(*q.Latitude) || math.IsNaN(*q.Longitude) || math.IsInf(*q.Latitude, 0) || math.IsInf(*q.Longitude, 0) || math.Abs(*q.Latitude) > 90 || math.Abs(*q.Longitude) > 180 {
			return q, ErrInvalidFilter
		}
	}
	return q, nil
}
func (s *GeographyService) Query(ctx context.Context, a models.StaffProfile, campaign int64, q models.GeographyQuery) (models.GeographyResult, error) {
	if !canBrowse(a) {
		return models.GeographyResult{}, ErrForbidden
	}
	if campaign <= 0 {
		return models.GeographyResult{}, ErrNotFound
	}
	q, e := geographyQuery(q)
	if e != nil {
		return models.GeographyResult{}, e
	}
	d, e := s.repo.Query(ctx, a, campaign, q)
	return d, notFound(e)
}

func (s *GeographyService) Classify(ctx context.Context, a models.StaffProfile, campaign int64, b models.GeographyBatch) (models.GeographyBatchResult, error) {
	if !canBrowse(a) {
		return models.GeographyBatchResult{}, ErrForbidden
	}
	if campaign <= 0 {
		return models.GeographyBatchResult{}, ErrNotFound
	}
	q, e := geographyQuery(models.GeographyQuery{SnapshotID: b.SnapshotID, DatasetID: b.DatasetID, Mode: "shapes", Kind: "zip", Codes: b.Codes, BorderMiles: b.BorderMiles})
	if e != nil || len(b.Points) == 0 || len(b.Points) > 2000 {
		return models.GeographyBatchResult{}, ErrInvalidFilter
	}
	seen := map[int64]bool{}
	for _, p := range b.Points {
		if p.ID <= 0 || seen[p.ID] || math.IsNaN(p.Latitude) || math.IsNaN(p.Longitude) || math.IsInf(p.Latitude, 0) || math.IsInf(p.Longitude, 0) || math.Abs(p.Latitude) > 90 || math.Abs(p.Longitude) > 180 {
			return models.GeographyBatchResult{}, ErrInvalidFilter
		}
		seen[p.ID] = true
	}
	b.Codes = q.Codes
	d, e := s.repo.Classify(ctx, a, campaign, b)
	return d, notFound(e)
}
