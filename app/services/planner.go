package services

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"gohst/app/models"
	"gohst/app/planner"
	"gohst/app/purchases"
	"gohst/app/recordaudit"
	"log/slog"
	"strings"
	"time"
)

type PlannerRepository interface {
	MapWorkbench(context.Context, models.StaffProfile, int64, int64, string) (planner.MapWorkbench, error)
	DiscoveryNearby(context.Context, models.StaffProfile, int64, int64, planner.DiscoveryQuery, planner.NearbyQuery) (planner.Nearby, error)
	Discovery(context.Context, models.StaffProfile, int64, int64, planner.DiscoveryQuery) (planner.Discovery, error)
	Coverage(context.Context, models.StaffProfile, int64, int64, planner.CoverageQuery) (planner.PlanImpact, error)
	Nearby(context.Context, models.StaffProfile, int64, int64, planner.NearbyQuery) (planner.Nearby, error)
	EngineComparison(context.Context, models.StaffProfile, int64, int64, planner.ComparisonQuery) (planner.Comparison, error)
	GeminiCall(context.Context, planner.Run, planner.GeminiRequest) (*planner.GeminiResult, error)
	FinishGeminiCall(context.Context, planner.Run, planner.GeminiResult) error
	Review(context.Context, models.StaffProfile, int64, int64) (planner.Review, error)
	SaveReview(context.Context, models.StaffProfile, int64, int64, planner.ReviewCommand) (planner.ReviewReceipt, error)
	Compare(context.Context, models.StaffProfile, int64, int64, planner.ComparisonQuery) (planner.Comparison, error)
	Baseline(context.Context, models.StaffProfile, int64, int64) ([]planner.BaselineEntry, error)
	Map(context.Context, models.StaffProfile, int64, int64, string) (models.CampaignMapData, error)
	Page(context.Context, models.StaffProfile, int64, int) (planner.Page, error)
	Enqueue(context.Context, models.StaffProfile, int64, planner.Request) (planner.Run, error)
	Job(context.Context, models.StaffProfile, int64, int64) (planner.Run, error)
	Cards(context.Context, models.StaffProfile, int64, int64, planner.CardQuery) (planner.Cards, error)
	Cancel(context.Context, models.StaffProfile, int64, int64, bool) error
	Claim(context.Context, string) (planner.Run, error)
	Alive(context.Context, planner.Run) error
	Finish(context.Context, planner.Run, planner.Summary, []planner.Candidate, string) error
	Apply(context.Context, models.StaffProfile, int64, int64, planner.Command) (planner.Receipt, error)
}
type BoardRanker interface {
	Configured() bool
	Health(context.Context) bool
	Rank(context.Context, int64, []planner.RankCandidate) (planner.RankResponse, error)
}
type GeminiRanker interface {
	Configured() bool
	Rank(context.Context, planner.GeminiRequest) planner.GeminiResult
}
type PlannerService struct {
	gemini    GeminiRanker
	repo      PlannerRepository
	ranker    BoardRanker
	geography *GeographyService
}

func NewPlannerService(r PlannerRepository, ranker BoardRanker, geo *GeographyService) *PlannerService {
	return &PlannerService{repo: r, ranker: ranker, geography: geo}
}
func (s *PlannerService) WithGemini(g GeminiRanker) *PlannerService { s.gemini = g; return s }
func (s *PlannerService) Page(ctx context.Context, a models.StaffProfile, c int64, page int) (planner.Page, error) {
	if !canBrowse(a) {
		return planner.Page{}, ErrForbidden
	}
	if c <= 0 || page < 1 || page > 100000 {
		return planner.Page{}, ErrInvalidFilter
	}
	d, e := s.repo.Page(ctx, a, c, page)
	if e != nil {
		return d, notFound(e)
	}
	d.GeminiConfigured = s.gemini != nil && s.gemini.Configured()
	d.SignalConfigured = s.ranker != nil && s.ranker.Configured()
	if d.SignalConfigured {
		d.SignalHealthy = s.ranker.Health(ctx)
	}
	if s.geography != nil {
		d.Geography, e = s.geography.Status(ctx, a, c)
		if e != nil {
			return d, e
		}
		d.Defaults.GeographySnapshot = d.Geography.SnapshotID
		d.Defaults.GeographyDataset = d.Geography.DatasetID
	}
	return d, nil
}
func (s *PlannerService) Request(ctx context.Context, a models.StaffProfile, c int64, input planner.Request) (planner.Run, error) {
	if !canBrowse(a) {
		return planner.Run{}, ErrForbidden
	}
	if c <= 0 || !noteRequestKey.MatchString(input.RequestKey) || input.RetryOf < 0 {
		return planner.Run{}, ErrInvalidFilter
	}
	if input.RetryOf == 0 {
		v, e := planner.Validate(input.Criteria)
		if e != nil {
			return planner.Run{}, rfpProblem(e.Error())
		}
		input.Criteria = v
		if (v.Engine == "gemini" || v.Engine == "both") && (s.gemini == nil || !s.gemini.Configured()) {
			return planner.Run{}, rfpProblem("Configure a Gemini API key and model in Integration settings before choosing this engine.")
		}
		if (v.Engine == "signal" || v.Engine == "both") && (s.ranker == nil || !s.ranker.Configured()) {
			return planner.Run{}, rfpProblem("DOA Signal is not configured. Choose Solver only or configure the service URL.")
		}
	}
	r, e := s.repo.Enqueue(ctx, a, c, input)
	return r, notFound(e)
}
func (s *PlannerService) Job(ctx context.Context, a models.StaffProfile, c, id int64) (planner.Run, error) {
	if !canBrowse(a) {
		return planner.Run{}, ErrForbidden
	}
	if c <= 0 || id <= 0 {
		return planner.Run{}, ErrNotFound
	}
	r, e := s.repo.Job(ctx, a, c, id)
	return r, notFound(e)
}
func (s *PlannerService) Cards(ctx context.Context, a models.StaffProfile, c, id int64, q planner.CardQuery) (planner.Cards, error) {
	if !canBrowse(a) {
		return planner.Cards{}, ErrForbidden
	}
	var e error
	q, e = planner.NormalizeCardQuery(q)
	if e != nil || c <= 0 || id <= 0 {
		return planner.Cards{}, ErrInvalidFilter
	}
	r, e := s.repo.Cards(ctx, a, c, id, q)
	return r, notFound(e)
}
func (s *PlannerService) Cancel(ctx context.Context, a models.StaffProfile, c, id int64, archive bool) error {
	if !canBrowse(a) {
		return ErrForbidden
	}
	if c <= 0 || id <= 0 {
		return ErrNotFound
	}
	return notFound(s.repo.Cancel(ctx, a, c, id, archive))
}
func (s *PlannerService) Apply(ctx context.Context, a models.StaffProfile, c, id int64, input planner.Command) (planner.Receipt, error) {
	if !canBrowse(a) {
		return planner.Receipt{}, ErrForbidden
	}
	if c <= 0 || id <= 0 || !noteRequestKey.MatchString(input.RequestKey) || !oneOf(input.Action, "add", "synchronize", "remove_invalid") || len(input.Fingerprint) != 64 || len(input.Reason) < 3 || len(input.Reason) > 1000 || len(input.BoardIDs) > 250 {
		return planner.Receipt{}, ErrInvalidFilter
	}
	seen := map[int64]bool{}
	for _, bid := range input.BoardIDs {
		if bid <= 0 || seen[bid] {
			return planner.Receipt{}, ErrInvalidFilter
		}
		seen[bid] = true
	}
	if input.Action != "remove_invalid" && len(input.BoardIDs) == 0 {
		return planner.Receipt{}, rfpProblem("Choose at least one board before applying a plan.")
	}
	input.BoardIDs = append([]int64{}, input.BoardIDs...)
	r, e := s.repo.Apply(ctx, a, c, id, input)
	return r, notFound(e)
}
func (s *PlannerService) Run(ctx context.Context) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if e := s.ProcessOne(ctx); e != nil && !errors.Is(e, sql.ErrNoRows) && !errors.Is(e, context.Canceled) {
				slog.Warn("planner worker request failed", "error", e)
			}
		}
	}
}
func (s *PlannerService) ProcessOne(ctx context.Context) (result error) {
	var token [24]byte
	if _, e := rand.Read(token[:]); e != nil {
		return e
	}
	j, e := s.repo.Claim(ctx, hex.EncodeToString(token[:]))
	if e != nil {
		return e
	}
	if j.State != "running" {
		return nil
	}
	ctx = recordaudit.WithSystem(ctx, "planner.worker", j.ActorID)
	work, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	defer func() {
		if recover() != nil {
			_ = s.repo.Finish(ctx, j, planner.Summary{}, nil, "The planning worker stopped unexpectedly. Retry the frozen run.")
			result = errors.New("planner worker panic")
		}
	}()
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		t := time.NewTicker(time.Second)
		defer t.Stop()
		for {
			select {
			case <-stop:
				return
			case <-work.Done():
				return
			case <-t.C:
				if s.repo.Alive(work, j) != nil {
					cancel()
					return
				}
			}
		}
	}()
	fail := func(message string, e error) error {
		_ = s.repo.Finish(ctx, j, planner.Summary{}, nil, message)
		return e
	}
	if e = s.repo.Alive(work, j); e != nil {
		return fail("The requesting account or campaign is no longer authorized.", e)
	}
	var input planner.Snapshot
	if e = json.Unmarshal(j.Payload, &input); e != nil {
		return fail("The frozen planning input could not be read.", e)
	}
	if input.PurchaseHistoryVersion < purchases.PolicyVersion {
		return fail("Create a fresh planning run to capture the corrected won-Media purchase history.", errors.New("old purchase history capture"))
	}
	if input.QuotePolicyVersion < planner.QuotePolicyVersion {
		return fail("Create a fresh planning run to capture hidden/draft quote flags, vendor-wide declines and reference-inventory exclusions.", errors.New("old quote policy capture"))
	}
	a := models.StaffProfile{ID: j.ActorID, AuthVersion: j.AuthVersion, Role: "admin"}
	for i := range input.Candidates {
		input.Candidates[i].ZIPMatchVersion = 1
	}
	if len(input.Criteria.ZIPs) > 0 && input.Criteria.ZIPMode != "legacy" {
		if s.geography == nil {
			return fail("Geography classification is unavailable.", errors.New("missing geography service"))
		}
		points := []models.GeographyPoint{}
		for _, b := range input.Candidates {
			if planner.Coordinates(b) {
				points = append(points, models.GeographyPoint{ID: b.Board.ID, Latitude: *b.Board.Latitude, Longitude: *b.Board.Longitude})
			}
		}
		if len(points) > 0 {
			matches, err := s.geography.Classify(work, a, j.CampaignID, models.GeographyBatch{SnapshotID: input.Criteria.GeographySnapshot, DatasetID: input.Criteria.GeographyDataset, Codes: input.Criteria.ZIPs, BorderMiles: input.Criteria.BorderMiles, Points: points})
			if err != nil {
				return fail("ZIP classification failed. Review geography availability before retrying.", err)
			}
			if len(matches.Missing) > 0 {
				return fail("A requested ZIP has no validated polygon: "+strings.Join(matches.Missing, ", ")+". Choose a valid release or explicitly use legacy ZIP targeting.", errors.New("missing target polygon"))
			}
			byID := map[int64]models.GeographyPointMatch{}
			for _, m := range matches.Points {
				byID[m.ID] = m
			}
			for i := range input.Candidates {
				m := byID[input.Candidates[i].Board.ID]
				input.Candidates[i].ZIPClass = m.Class
				input.Candidates[i].MatchedZIPs = append(append([]string{}, m.InsideCodes...), m.BorderCodes...)
				input.Candidates[i].BoundaryDistance = m.DistanceMiles
			}
		}
	}
	if e = planner.BuildFeatures(&input); e != nil {
		return fail(e.Error(), e)
	}
	if input.Criteria.ZIPMode == "legacy" && len(input.Criteria.ZIPs) > 0 {
		input.Warnings = append(input.Warnings, "Legacy ZIP targeting uses the inventory ZIP label and centroid features, without polygon enforcement.")
		for i := range input.Candidates {
			for _, zip := range input.Criteria.ZIPs {
				if strings.TrimSpace(input.Candidates[i].Board.ZIP) == zip {
					input.Candidates[i].ZIPClass = "inside"
					input.Candidates[i].MatchedZIPs = []string{zip}
				}
			}
		}
	}
	var ranked planner.RankResponse
	latency := int64(0)
	if input.Criteria.Engine == "signal" || input.Criteria.Engine == "both" {
		if s.ranker == nil {
			return fail("DOA Signal is not configured. Explicitly choose Solver only for a native calculation.", errors.New("no signal adapter"))
		}
		rows := []planner.RankCandidate{}
		for _, b := range input.Candidates {
			if !b.Eligible {
				continue
			}
			availability := b.Quote.ID
			label := ""
			if b.NearestAnchor != nil {
				label = input.Anchors[*b.NearestAnchor].Name
			}
			rows = append(rows, planner.RankCandidate{BillboardID: b.Board.ID, AvailabilityID: &availability, Features: b.Features, Metadata: planner.RankMetadata{Latitude: b.Board.Latitude, Longitude: b.Board.Longitude, NearestAnchorIndex: b.NearestAnchor, NearestAnchorLabel: label}})
		}
		if len(rows) > 0 {
			start := time.Now()
			ranked, e = s.ranker.Rank(work, j.CampaignID, rows)
			latency = time.Since(start).Milliseconds()
			if e != nil {
				return fail("DOA Signal could not return a complete valid ranking. No recommendations were applied. Retry this run or explicitly choose Solver only.", e)
			}
			byID := map[int64]planner.Ranked{}
			for _, row := range ranked.Ranked {
				byID[row.BillboardID] = row
			}
			for i := range input.Candidates {
				if row, ok := byID[input.Candidates[i].Board.ID]; ok {
					input.Candidates[i].Ranked = &row
				}
			}
		}
	}
	requestedEngine := input.Criteria.Engine
	if requestedEngine == "gemini" {
		input.Criteria.Engine = "solver"
	}
	summary := planner.Select(&input)
	input.Criteria.Engine = requestedEngine
	summary.Engine = requestedEngine
	summary.ModelKey = ranked.ModelKey
	summary.ModelVersion = ranked.ModelVersion
	summary.ProviderMilliseconds = latency
	for _, row := range ranked.Ranked {
		if row.ModelUsed == "deterministic-fallback" {
			summary.Warnings = append(summary.Warnings, "DOA Signal used its deterministic fallback because a trained model was not available. This is not trained-model inference.")
			break
		}
	}
	if input.Criteria.Engine == "solver" {
		summary.ModelVersion = "native-constraints-v2"
	}
	return s.finishRankedRun(work, j, input, summary)
}

func (s *PlannerService) Map(ctx context.Context, a models.StaffProfile, c, id int64) (models.CampaignMapData, error) {
	if !canBrowse(a) {
		return models.CampaignMapData{}, ErrForbidden
	}
	if c <= 0 || id <= 0 {
		return models.CampaignMapData{}, ErrNotFound
	}
	r, e := s.repo.Map(ctx, a, c, id, "primary")
	return r, notFound(e)
}

func (s *PlannerService) Baseline(ctx context.Context, a models.StaffProfile, c, id int64) ([]planner.BaselineEntry, error) {
	if !canBrowse(a) {
		return nil, ErrForbidden
	}
	if c <= 0 || id <= 0 {
		return nil, ErrNotFound
	}
	v, e := s.repo.Baseline(ctx, a, c, id)
	return v, notFound(e)
}
