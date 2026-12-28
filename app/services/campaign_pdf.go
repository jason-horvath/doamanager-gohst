package services

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"gohst/app/models"
	"gohst/app/proximity"
	"io"
	"math"
	"strings"
	"time"
)

type CampaignPDFRepository interface {
	Snapshot(context.Context, models.StaffProfile, int64, models.CampaignPDFOptions) (models.CampaignPDFSnapshot, error)
	SetFormat(context.Context, models.StaffProfile, int64, string, int64) error
	Enqueue(context.Context, models.StaffProfile, models.CampaignPDFPayload) (models.CampaignPDFJob, error)
	Jobs(context.Context, models.StaffProfile, int64, int) ([]models.CampaignPDFJob, int64, error)
	Job(context.Context, models.StaffProfile, int64, int64) (models.CampaignPDFJob, error)
	Cancel(context.Context, models.StaffProfile, int64, int64) error
	Claim(context.Context, string) (models.CampaignPDFJob, error)
	Progress(context.Context, models.CampaignPDFJob, int) error
	Alive(context.Context, models.CampaignPDFJob) error
	Finish(context.Context, models.CampaignPDFJob, models.FlightAsset, []byte, string) error
}
type CampaignPDFRenderer interface {
	Render(context.Context, models.CampaignPDFSnapshot) ([]byte, []byte, error)
	StreetMapsReady() bool
}
type CampaignPDFInspector interface {
	Inspect(context.Context, *models.CampaignPDFSnapshot)
}
type CampaignPDFArtifacts interface {
	Put(context.Context, string, []byte) (models.FlightAsset, error)
	Open(context.Context, string) (ActivityAsset, ActivityAssetInfo, error)
}
type CampaignPDFService struct {
	repository CampaignPDFRepository
	renderer   CampaignPDFRenderer
	artifacts  CampaignPDFArtifacts
}

func NewCampaignPDFService(r CampaignPDFRepository, p CampaignPDFRenderer, f CampaignPDFArtifacts) *CampaignPDFService {
	return &CampaignPDFService{r, p, f}
}
func pdfOptions(o models.CampaignPDFOptions) error {
	if o.EntryID < 0 || o.MarketID < 0 || !oneOf(o.Format, "", "both", "id", "unitNumber") || !oneOf(o.MapStyle, "", "overview", "street") {
		return ErrInvalidFilter
	}
	return nil
}
func (s *CampaignPDFService) Page(ctx context.Context, a models.StaffProfile, c int64, o models.CampaignPDFOptions, page int) (models.CampaignPDFPage, error) {
	d := models.CampaignPDFPage{Page: page}
	if !canBrowse(a) {
		return d, ErrForbidden
	}
	if c <= 0 || page < 1 || page > 1000000 {
		return d, ErrInvalidFilter
	}
	if e := pdfOptions(o); e != nil {
		return d, e
	}
	var e error
	d.Snapshot, e = s.repository.Snapshot(ctx, a, c, o)
	if e != nil {
		return d, notFound(e)
	}
	if inspector, ok := s.renderer.(CampaignPDFInspector); ok {
		inspector.Inspect(ctx, &d.Snapshot)
	}
	d.Jobs, d.Total, e = s.repository.Jobs(ctx, a, c, page)
	d.MapReady = s.renderer != nil && s.renderer.StreetMapsReady()
	return d, notFound(e)
}
func (s *CampaignPDFService) Request(ctx context.Context, a models.StaffProfile, c int64, o models.CampaignPDFOptions) (models.CampaignPDFJob, error) {
	var j models.CampaignPDFJob
	if !canBrowse(a) {
		return j, ErrForbidden
	}
	if c <= 0 {
		return j, ErrNotFound
	}
	if e := pdfOptions(o); e != nil {
		return j, e
	}
	if !noteRequestKey.MatchString(o.RequestKey) {
		return j, rfpProblem("Reload this form before generating a document.")
	}
	if o.MapStyle == "" {
		o.MapStyle = "overview"
	}
	if o.MapStyle == "overview" && !o.Draft {
		return j, rfpProblem("Coordinate overview is a layout draft. Choose street maps for a final PDF.")
	}
	if o.MapStyle == "street" && (s.renderer == nil || !s.renderer.StreetMapsReady()) {
		return j, rfpProblem("Street-map rendering is not configured for this application.")
	}
	d, e := s.repository.Snapshot(ctx, a, c, o)
	if e != nil {
		return j, notFound(e)
	}
	if d.SourceIncomplete && !o.Draft {
		return j, rfpProblem("Required campaign source data is unavailable. Refresh the import or generate a labelled layout draft.")
	}
	if d.Campaign.RowStatus != 1 {
		return j, ErrDeleted
	}
	if d.Selected == 0 {
		return j, rfpProblem("Select campaign media before generating a PDF.")
	}
	if d.Selected > 1500 {
		return j, rfpProblem("Choose an individual market for campaigns with more than 1,500 selected entries.")
	}
	p := models.CampaignPDFPayload{Document: d}
	p.CollectImages()
	j, e = s.repository.Enqueue(ctx, a, p)
	return j, notFound(e)
}
func (s *CampaignPDFService) Job(ctx context.Context, a models.StaffProfile, c, id int64) (models.CampaignPDFJob, error) {
	if !canBrowse(a) {
		return models.CampaignPDFJob{}, ErrForbidden
	}
	if c <= 0 || id <= 0 {
		return models.CampaignPDFJob{}, ErrNotFound
	}
	j, e := s.repository.Job(ctx, a, c, id)
	return j, notFound(e)
}
func (s *CampaignPDFService) Cancel(ctx context.Context, a models.StaffProfile, c, id int64) error {
	if !canBrowse(a) {
		return ErrForbidden
	}
	return notFound(s.repository.Cancel(ctx, a, c, id))
}
func (s *CampaignPDFService) Retry(ctx context.Context, a models.StaffProfile, c, id int64, key string) (models.CampaignPDFJob, error) {
	j, e := s.Job(ctx, a, c, id)
	if e != nil {
		return j, e
	}
	if !oneOf(j.State, "failed", "cancelled") {
		return j, ErrConflict
	}
	if !noteRequestKey.MatchString(key) {
		return j, ErrInvalidFilter
	}
	var p models.CampaignPDFPayload
	if e = json.Unmarshal(j.Payload, &p); e != nil {
		return j, e
	}
	p.RetryOf = j.ID
	p.Document.Options.RequestKey = key
	p.Document.CapturedAt = j.Document.CapturedAt
	j, e = s.repository.Enqueue(ctx, a, p)
	return j, notFound(e)
}
func (s *CampaignPDFService) SetFormat(ctx context.Context, a models.StaffProfile, c int64, f string, revision int64) error {
	if !canBrowse(a) {
		return ErrForbidden
	}
	if c <= 0 || revision < 0 || !oneOf(f, "both", "id", "unitNumber") {
		return ErrInvalidFilter
	}
	return notFound(s.repository.SetFormat(ctx, a, c, f, revision))
}
func (s *CampaignPDFService) Download(ctx context.Context, a models.StaffProfile, c, id int64) (models.CampaignPDFJob, ActivityAsset, ActivityAssetInfo, error) {
	j, e := s.Job(ctx, a, c, id)
	if e != nil {
		return j, nil, ActivityAssetInfo{}, e
	}
	if j.State != "ready" {
		return j, nil, ActivityAssetInfo{}, ErrConflict
	}
	f, info, e := s.artifacts.Open(ctx, j.StorageKey)
	if e != nil {
		return j, nil, info, ErrNotFound
	}
	if info.Size != j.Size {
		f.Close()
		return j, nil, info, errors.New("Stored PDF size does not match its retained version")
	}
	hash := sha256.New()
	_, e = io.Copy(hash, io.LimitReader(f, j.Size+1))
	if e != nil || hex.EncodeToString(hash.Sum(nil)) != j.Digest {
		f.Close()
		return j, nil, info, errors.New("stored PDF integrity check failed")
	}
	if _, e = f.Seek(0, io.SeekStart); e != nil {
		f.Close()
		return j, nil, info, e
	}
	return j, f, info, nil
}
func (s *CampaignPDFService) Run(ctx context.Context) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			_ = s.ProcessOne(ctx)
		}
	}
}
func (s *CampaignPDFService) ProcessOne(ctx context.Context) (result error) {
	var key [24]byte
	if _, e := rand.Read(key[:]); e != nil {
		return e
	}
	j, e := s.repository.Claim(ctx, hex.EncodeToString(key[:]))
	if e != nil {
		return e
	}
	defer func() {
		if recover() != nil {
			_ = s.repository.Finish(ctx, j, models.FlightAsset{}, []byte("[]"), "The document renderer stopped unexpectedly. Retry this snapshot.")
			result = errors.New("campaign PDF worker panic")
		}
	}()
	work, cancel := context.WithTimeout(ctx, 8*time.Minute)
	defer cancel()
	if e = s.repository.Alive(work, j); e != nil {
		_ = s.repository.Finish(ctx, j, models.FlightAsset{}, []byte("[]"), "The requesting account is no longer authorized.")
		return e
	}
	var p models.CampaignPDFPayload
	if e = json.Unmarshal(j.Payload, &p); e != nil {
		_ = s.repository.Finish(ctx, j, models.FlightAsset{}, []byte("[]"), "This document snapshot could not be read. Generate a new PDF.")
		return e
	}
	p.RestoreImages()
	if s.renderer == nil || s.artifacts == nil {
		_ = s.repository.Finish(ctx, j, models.FlightAsset{}, []byte("[]"), "Document generation is unavailable. Retry when the service is configured.")
		return errors.New("PDF adapters unavailable")
	}
	if e = s.repository.Progress(work, j, 10); e != nil {
		return e
	}
	monitorDone := make(chan struct{})
	defer close(monitorDone)
	go func() {
		tick := time.NewTicker(time.Second)
		defer tick.Stop()
		for {
			select {
			case <-monitorDone:
				return
			case <-work.Done():
				return
			case <-tick.C:
				err := s.repository.Alive(work, j)
				if err != nil {
					cancel()
					return
				}
			}
		}
	}()
	bytes, manifest, e := s.renderer.Render(work, p.Document)
	if e != nil {
		msg := "Document generation failed. Review missing assets or retry this snapshot."
		var safe *CampaignPDFError
		if errors.As(e, &safe) {
			msg = safe.Message
		}
		_ = s.repository.Finish(ctx, j, models.FlightAsset{}, []byte("[]"), msg)
		return e
	}
	if e = s.repository.Progress(work, j, 90); e != nil {
		return e
	}
	name := fmt.Sprintf("campaign-%d-%s-v%d.pdf", j.CampaignID, strings.ReplaceAll(p.Document.Options.MapStyle, "/", ""), j.ID)
	asset, e := s.artifacts.Put(work, name, bytes)
	if e != nil {
		_ = s.repository.Finish(ctx, j, models.FlightAsset{}, []byte("[]"), "The PDF could not be saved. Retry this snapshot.")
		return e
	}
	if e = s.repository.Alive(work, j); e != nil {
		_ = s.repository.Finish(ctx, j, models.FlightAsset{}, []byte("[]"), "The requesting account is no longer authorized.")
		return e
	}
	return s.repository.Finish(work, j, asset, manifest, "")
}

type CampaignPDFError struct{ Message string }

func (e *CampaignPDFError) Error() string { return e.Message }
func PDFMiles(a, b, c, d float64) float64 {
	r := math.Pi / 180
	lat := math.Sin((c - a) * r / 2)
	lon := math.Sin((d - b) * r / 2)
	h := lat*lat + math.Cos(a*r)*math.Cos(c*r)*lon*lon
	return (60 * 1.1515 * 180 / math.Pi) * 2 * math.Asin(math.Sqrt(min(1, max(0, h))))
}
func AssignPDFTargets(d *models.CampaignPDFSnapshot, targets []models.CampaignPDFTarget) {
	type boardRef struct {
		market int
		board  *models.CampaignPDFBoard
	}
	refs := []boardRef{}
	points := []proximity.Point{}
	for mi := range d.Markets {
		for bi := range d.Markets[mi].Boards {
			b := &d.Markets[mi].Boards[bi]
			if MapEligibleBoard(*b) {
				refs = append(refs, boardRef{mi, b})
				points = append(points, proximity.Point{Latitude: *b.Latitude, Longitude: *b.Longitude})
			}
		}
	}
	tree := proximity.New(points)
	eligible := []models.CampaignPDFTarget{}
	for _, t := range targets {
		if !ValidCoverageCoordinate(t.Latitude, t.Longitude) {
			d.Warnings = append(d.Warnings, fmt.Sprintf("Target %s has no usable coordinates.", t.Name))
			continue
		}
		i, ok := tree.Nearest(proximity.Point{Latitude: *t.Latitude, Longitude: *t.Longitude})
		if !ok {
			continue
		}
		b := refs[i].board
		if PDFMiles(*b.Latitude, *b.Longitude, *t.Latitude, *t.Longitude) < d.MaxProximity {
			eligible = append(eligible, t)
			mi := refs[i].market
			t.MarketID = d.Markets[mi].ID
			d.Markets[mi].Targets = append(d.Markets[mi].Targets, t)
		}
	}
	targetPoints := make([]proximity.Point, len(eligible))
	for i, t := range eligible {
		targetPoints[i] = proximity.Point{Latitude: *t.Latitude, Longitude: *t.Longitude}
	}
	targetTree := proximity.New(targetPoints)
	const radiusMiles = 60 * 1.1515 * 180 / math.Pi
	for mi := range d.Markets {
		for ti := range d.Markets[mi].Targets {
			d.Markets[mi].Targets[ti].Pin = fmt.Sprintf("T%d", ti+1)
		}
		for bi := range d.Markets[mi].Boards {
			b := &d.Markets[mi].Boards[bi]
			if !MapEligibleBoard(*b) {
				continue
			}
			q := proximity.Point{Latitude: *b.Latitude, Longitude: *b.Longitude}
			if i, ok := targetTree.Nearest(q); ok {
				t := eligible[i]
				b.Closest = fmt.Sprintf("%.2f miles", PDFMiles(q.Latitude, q.Longitude, *t.Latitude, *t.Longitude))
			}
			targetTree.Within(q, d.Radius/radiusMiles, func(i int) {
				t := eligible[i]
				if PDFMiles(q.Latitude, q.Longitude, *t.Latitude, *t.Longitude) <= d.Radius {
					b.InRange++
				}
			})
		}
	}
}
func PlanPDFPins(d *models.CampaignPDFSnapshot) {
	label := 0
	for mi := range d.Markets {
		seen := map[string]string{}
		for bi := range d.Markets[mi].Boards {
			b := &d.Markets[mi].Boards[bi]
			if !MapEligibleBoard(*b) {
				continue
			}
			key := fmt.Sprintf("%.7f,%.7f", *b.Latitude, *b.Longitude)
			if seen[key] == "" {
				n := label
				name := ""
				for {
					name = string(rune('A'+n%26)) + name
					n = n/26 - 1
					if n < 0 {
						break
					}
				}
				seen[key] = name
				label++
			}
			b.Pin = seen[key]
		}
	}
}

// MapEligibleBoard is shared by map pins and target-distance calculations.
func MapEligibleBoard(b models.CampaignPDFBoard) bool {
	return b.Found && !b.Archived && b.ShowMap && ValidCoverageCoordinate(b.Latitude, b.Longitude)
}
