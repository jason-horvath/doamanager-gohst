package services

import (
	"context"
	"gohst/app/models"
	"math"
	"strings"
)

type RFPCoverageRepository interface {
	Coverage(context.Context, models.StaffProfile, int64, models.RFPCoverageFilter) (models.RFPCoverage, error)
	Map(context.Context, models.StaffProfile, int64, models.RFPCoverageFilter, bool) (models.RFPCoverageMap, error)
	Evidence(context.Context, models.StaffProfile, int64, int64, int) (models.RFPCoverageHistory, error)
}
type RFPCoverageService struct{ repository RFPCoverageRepository }

func NewRFPCoverageService(r RFPCoverageRepository) *RFPCoverageService {
	return &RFPCoverageService{r}
}
func coverageFilter(a models.StaffProfile, campaign int64, f models.RFPCoverageFilter) (models.RFPCoverageFilter, error) {
	if !canBrowse(a) {
		return f, ErrForbidden
	}
	if campaign <= 0 {
		return f, ErrNotFound
	}
	f.Query = strings.TrimSpace(f.Query)
	if f.Page == 0 {
		f.Page = 1
	}
	if f.State == "" {
		f.State = "all"
	}
	if !rfpText(f.Query, 200) || f.Page < 1 || f.Page > 1000000 || f.CompanyID < 0 || f.MarketID < 0 || !oneOf(f.State, "all", "waiting", "answered", "yes", "no", "unknown") {
		return f, ErrInvalidFilter
	}
	return f, nil
}
func (s *RFPCoverageService) Coverage(ctx context.Context, a models.StaffProfile, c int64, f models.RFPCoverageFilter) (models.RFPCoverage, error) {
	f, e := coverageFilter(a, c, f)
	if e != nil {
		return models.RFPCoverage{}, e
	}
	d, e := s.repository.Coverage(ctx, a, c, f)
	return d, notFound(e)
}
func (s *RFPCoverageService) Map(ctx context.Context, a models.StaffProfile, c int64, f models.RFPCoverageFilter, targets bool) (models.RFPCoverageMap, error) {
	f, e := coverageFilter(a, c, f)
	if e != nil {
		return models.RFPCoverageMap{}, e
	}
	d, e := s.repository.Map(ctx, a, c, f, targets)
	return d, notFound(e)
}
func (s *RFPCoverageService) Evidence(ctx context.Context, a models.StaffProfile, c, id int64, page int) (models.RFPCoverageHistory, error) {
	_, e := coverageFilter(a, c, models.RFPCoverageFilter{Page: page})
	if e != nil {
		return models.RFPCoverageHistory{}, e
	}
	if id <= 0 {
		return models.RFPCoverageHistory{}, ErrNotFound
	}
	d, e := s.repository.Evidence(ctx, a, c, id, page)
	return d, notFound(e)
}
func ValidCoverageCoordinate(lat, lon *float64) bool {
	return lat != nil && lon != nil && !math.IsNaN(*lat) && !math.IsNaN(*lon) && !math.IsInf(*lat, 0) && !math.IsInf(*lon, 0) && math.Abs(*lat) <= 90 && math.Abs(*lon) <= 180 && (*lat != 0 || *lon != 0)
}
