package services

import (
	"context"
	"fmt"
	"gohst/app/locations"
	"gohst/app/models"
	"strings"
	"time"
)

type GeocodingProvider interface {
	Config(context.Context) (locations.GeoConfig, error)
	Lookup(context.Context, locations.GeoConfig, []locations.GeoQuery) []locations.GeoAnswer
}
type GeocodingRepository interface {
	Page(context.Context, models.StaffProfile, int64, int64, int64, int, locations.GeoConfig, []int64) (locations.GeoPage, error)
	Job(context.Context, models.StaffProfile, int64, int64, int, string, locations.GeoConfig) (locations.GeoJob, error)
	Command(context.Context, models.StaffProfile, int64, locations.GeoCommand, locations.GeoConfig) (locations.Result, error)
	Pending(context.Context) (bool, error)
	Claim(context.Context, locations.GeoConfig) (locations.GeoWork, error)
	Alive(context.Context, locations.GeoWork) error
	Finish(context.Context, locations.GeoWork, []locations.GeoAnswer) error
}
type GeocodingService struct {
	repo     GeocodingRepository
	provider GeocodingProvider
}

func NewGeocodingService(r GeocodingRepository, p GeocodingProvider) *GeocodingService {
	return &GeocodingService{r, p}
}
func (s *GeocodingService) Page(ctx context.Context, a models.StaffProfile, c, list, point int64, page int, selected ...int64) (locations.GeoPage, error) {
	if !canBrowse(a) {
		return locations.GeoPage{}, ErrForbidden
	}
	if c <= 0 || list <= 0 || point < 0 || page < 1 || page > 10000 || len(selected) > 500 || point > 0 && len(selected) > 0 {
		return locations.GeoPage{}, ErrInvalidFilter
	}
	cfg, e := s.provider.Config(ctx)
	if e != nil {
		return locations.GeoPage{}, rfpProblem(e.Error())
	}
	seen := map[int64]bool{}
	for _, id := range selected {
		if id <= 0 || seen[id] {
			return locations.GeoPage{}, ErrInvalidFilter
		}
		seen[id] = true
	}
	d, e := s.repo.Page(ctx, a, c, list, point, page, cfg, selected)
	return d, notFound(e)
}
func (s *GeocodingService) Job(ctx context.Context, a models.StaffProfile, c, id int64, page int, filter string) (locations.GeoJob, error) {
	if !canBrowse(a) {
		return locations.GeoJob{}, ErrForbidden
	}
	if filter == "" {
		filter = "all"
	}
	if c <= 0 || id <= 0 || page < 1 || page > 10000 || !oneOf(filter, "all", "matched", "no_match", "failed", "uncertain", "stale", "applied", "skipped", "pending") {
		return locations.GeoJob{}, ErrInvalidFilter
	}
	cfg, e := s.provider.Config(ctx)
	if e != nil {
		return locations.GeoJob{}, rfpProblem(e.Error())
	}
	d, e := s.repo.Job(ctx, a, c, id, page, filter, cfg)
	return d, notFound(e)
}
func (s *GeocodingService) Command(ctx context.Context, a models.StaffProfile, c int64, cmd locations.GeoCommand) (locations.Result, error) {
	if e := locationCommandValid(a, c, cmd.Receipt()); e != nil {
		return locations.Result{}, e
	}
	if cmd.ListID <= 0 || len(cmd.Choices) > 100 || len(cmd.Selection) > 500 || !oneOf(cmd.Action, "prepare", "start", "cancel", "retry", "apply", "skip") {
		return locations.Result{}, ErrInvalidFilter
	}
	if cmd.Action == "prepare" {
		cmd.Country = strings.ToUpper(strings.TrimSpace(cmd.Country))
		if !oneOf(cmd.Mode, "missing", "selected") || !oneOf(cmd.Country, "US", "CA") {
			return locations.Result{}, rfpProblem("Choose missing/selected locations and an explicit default country")
		}
	}
	cfg, e := s.provider.Config(ctx)
	if e != nil {
		return locations.Result{}, rfpProblem(e.Error())
	}
	if oneOf(cmd.Action, "start", "retry") && !cfg.Ready {
		return locations.Result{}, rfpProblem("Configure the Geocodio geocoding key in Integration Settings before starting requests")
	}
	d, e := s.repo.Command(ctx, a, c, cmd, cfg)
	return d, notFound(e)
}
func (s *GeocodingService) Run(ctx context.Context) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.ProcessOnce(ctx)
		}
	}
}
func (s *GeocodingService) ProcessOnce(ctx context.Context) error {
	pending, e := s.repo.Pending(ctx)
	if e != nil || !pending {
		return e
	}
	cfg, e := s.provider.Config(ctx)
	if e != nil {
		return e
	}
	work, e := s.repo.Claim(ctx, cfg)
	if e != nil || work.Job.ID == 0 {
		return e
	}
	callCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		tick := time.NewTicker(500 * time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-callCtx.Done():
				return
			case <-tick.C:
				if s.repo.Alive(callCtx, work) != nil {
					cancel()
					return
				}
			}
		}
	}()
	out := s.provider.Lookup(callCtx, cfg, work.Queries)
	cancel()
	<-done
	finishCtx, finishCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer finishCancel()
	if e = s.repo.Finish(finishCtx, work, out); e != nil {
		return fmt.Errorf("Geocoding result persistence did not complete: %w", e)
	}
	return nil
}

func (s *GeocodingService) Status(ctx context.Context, a models.StaffProfile, c, id int64) (locations.GeoJob, error) {
	if !canBrowse(a) {
		return locations.GeoJob{}, ErrForbidden
	}
	if c <= 0 || id <= 0 {
		return locations.GeoJob{}, ErrInvalidFilter
	}
	d, e := s.repo.Job(ctx, a, c, id, 0, "all", locations.GeoConfig{})
	return d, notFound(e)
}
