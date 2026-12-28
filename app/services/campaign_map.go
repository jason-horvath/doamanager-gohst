package services

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"gohst/app/models"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

type CampaignMapRepository interface {
	Input(context.Context, models.StaffProfile, int64, models.CampaignMapFilter) (models.CampaignMapInput, error)
}
type CampaignMapService struct{ repo CampaignMapRepository }

func NewCampaignMapService(r CampaignMapRepository) *CampaignMapService {
	return &CampaignMapService{r}
}
func mapFilter(f models.CampaignMapFilter) (models.CampaignMapFilter, error) {
	if f.Page == 0 {
		f.Page = 1
	}
	if f.TargetPage == 0 {
		f.TargetPage = 1
	}
	if f.State == "" {
		f.State = "all"
	}
	if f.Type == "" {
		f.Type = "all"
	}
	if f.Vendors == "" {
		f.Vendors = "default"
	}
	f.Query = strings.TrimSpace(f.Query)
	if f.Page < 1 || f.Page > 100000 || f.TargetPage < 1 || f.TargetPage > 100000 || f.MarketID < 0 || len(f.Query) > 180 || !utf8.ValidString(f.Query) || strings.ContainsRune(f.Query, 0) || !oneOf(f.State, "all", "selected", "map_only") || !oneOf(f.Type, "all", "digital", "print") || !oneOf(f.Format, "", "both", "id", "unitNumber") || !oneOf(f.Vendors, "default", "show", "hide") {
		return f, ErrInvalidFilter
	}
	return f, nil
}
func (s *CampaignMapService) calculate(ctx context.Context, a models.StaffProfile, id int64, f models.CampaignMapFilter) (models.CampaignMapPage, models.CampaignMapData, []models.CampaignMapBoard, []models.CampaignMapTarget, error) {
	d := models.CampaignMapPage{Boards: []models.CampaignMapBoard{}, Targets: []models.CampaignMapTarget{}, Markets: []models.FlightOption{}, Warnings: []string{}, CalculatedAt: time.Now().UTC()}
	points := models.CampaignMapData{Points: []models.CampaignMapPoint{}}
	if !canBrowse(a) {
		return d, points, nil, nil, ErrForbidden
	}
	if id <= 0 {
		return d, points, nil, nil, ErrNotFound
	}
	f, e := mapFilter(f)
	if e != nil {
		return d, points, nil, nil, e
	}
	d.Filter = f
	in, e := s.repo.Input(ctx, a, id, f)
	if e != nil {
		return d, points, nil, nil, notFound(e)
	}
	snapshot := in.Snapshot
	d.Campaign = snapshot.Campaign
	d.Format = snapshot.Options.Format
	if f.Format != "" {
		d.Format = f.Format
	}
	d.VendorNames = snapshot.VendorNames
	if f.Vendors != "default" {
		d.VendorNames = f.Vendors == "show"
	}
	d.Radius = snapshot.Radius
	d.MaxProximity = snapshot.MaxProximity
	d.SourceCapturedAt = snapshot.BaseCapturedAt
	d.TargetCapturedAt = in.TargetCapturedAt
	d.HistoryCapturedAt = in.HistoryCapturedAt
	d.TargetIncomplete = snapshot.SourceIncomplete
	d.Markets = in.Markets
	for _, w := range snapshot.Warnings {
		if len(d.Warnings) < 10 {
			d.Warnings = append(d.Warnings, w)
		}
	}
	if len(snapshot.Warnings) > 10 {
		d.Warnings = append(d.Warnings, fmt.Sprintf("%d further source notices. Board-specific mapping exclusions appear in the location key.", len(snapshot.Warnings)-10))
	}
	if in.HistoryCapturedAt == nil {
		d.Warnings = append(d.Warnings, "Completed-campaign history has not been imported; purchase indicators remain unknown.")
	}
	rows := []models.CampaignMapBoard{}
	targets := []models.CampaignMapTarget{}
	unique := map[int64]bool{}
	pins := map[string]bool{}
	for _, m := range snapshot.Markets {
		for _, b := range m.Boards {
			if f.State == "map_only" && b.Selected || f.Type == "digital" && !b.Digital || f.Type == "print" && b.Digital {
				continue
			}
			if f.Query != "" && !strings.Contains(strings.ToLower(b.Identifier(d.Format)+" "+b.Name+" "+b.Address+" "+b.Market+" "+b.Format+" "+b.Vendor), strings.ToLower(f.Query)) {
				continue
			}
			row := models.CampaignMapBoard{Found: b.Found, Archived: b.Archived, EntryID: b.EntryID, ID: b.ID, MarketID: b.MarketID, Market: b.Market, Pin: b.Pin, Identifier: b.Identifier(d.Format), Name: b.Name, Address: b.Address, Format: b.Format, Facing: b.Facing, Width: b.Width, Height: b.Height, Selected: b.Selected, Digital: b.Digital, Latitude: b.Latitude, Longitude: b.Longitude, Closest: b.Closest, InRange: b.InRange}
			if d.VendorNames {
				row.Vendor = b.Vendor
			}
			if row.Latitude != nil && (math.IsNaN(*row.Latitude) || math.IsInf(*row.Latitude, 0)) {
				row.Latitude = nil
			}
			if row.Longitude != nil && (math.IsNaN(*row.Longitude) || math.IsInf(*row.Longitude, 0)) {
				row.Longitude = nil
			}
			switch {
			case !b.Found:
				row.Excluded = "Inventory reference is unavailable"
			case b.Archived:
				row.Excluded = "Inventory is archived"
			case !b.ShowMap:
				row.Excluded = "This media format is excluded from maps"
			case !ValidCoverageCoordinate(b.Latitude, b.Longitude):
				row.Excluded = "Coordinates need review"
			}
			if row.Excluded != "" {
				row.Pin = ""
				d.Unmapped++
			} else {
				pins[fmt.Sprintf("%.7f,%.7f", *b.Latitude, *b.Longitude)] = true
				points.Points = append(points.Points, models.CampaignMapPoint{Kind: "board", ID: b.ID, EntryID: b.EntryID, Pin: b.Pin, Label: row.Identifier + " · " + b.Name, Address: b.Address, Market: b.Market, Vendor: row.Vendor, Digital: b.Digital, Selected: b.Selected, Latitude: *b.Latitude, Longitude: *b.Longitude})
			}
			counts := in.Purchases[b.ID]
			if in.HistoryCapturedAt != nil && b.ID > 0 {
				if d.Campaign.AgencyID > 0 {
					v := counts.Agency
					row.PreviousAgency = &v
				}
				if d.Campaign.ClientID > 0 {
					v := counts.Client
					row.PreviousClient = &v
				}
			}
			if b.Selected {
				d.Selected++
			} else {
				d.MapOnly++
			}
			unique[b.ID] = true
			rows = append(rows, row)
		}
		for _, t := range m.Targets {
			targets = append(targets, models.CampaignMapTarget{CampaignPDFTarget: t, Market: m.Name})
			if ValidCoverageCoordinate(t.Latitude, t.Longitude) {
				points.Points = append(points.Points, models.CampaignMapPoint{Kind: "target", ID: t.ID, Pin: t.Pin, Label: t.Name, Address: t.Address, Market: m.Name, Latitude: *t.Latitude, Longitude: *t.Longitude})
			}
		}
	}
	if len(points.Points) > 12000 {
		return d, points, nil, nil, &ValidationError{Fields: map[string]string{"_form": "This view exceeds the interactive point limit. Select one market."}}
	}
	sort.Slice(rows, func(i, j int) bool {
		a, b := rows[i], rows[j]
		if a.Market != b.Market {
			return a.Market < b.Market
		}
		if a.Identifier != b.Identifier {
			return a.Identifier < b.Identifier
		}
		return a.EntryID < b.EntryID
	})
	d.BoardTotal = len(rows)
	d.TargetTotal = len(targets)
	d.PinTotal = len(pins)
	d.UniqueBoards = len(unique)
	raw, e := json.Marshal(struct {
		Version           string
		Base              int64
		Directions        string
		Format            string
		Vendors           bool
		Radius, Proximity float64
		History, Targets  *time.Time
		Boards            []models.CampaignMapBoard
		Locations         []models.CampaignMapTarget
	}{"campaign-map-v1", snapshot.BaseSnapshotID, snapshot.DirectionDigest, d.Format, d.VendorNames, d.Radius, d.MaxProximity, in.HistoryCapturedAt, in.TargetCapturedAt, rows, targets})
	if e != nil {
		return d, points, nil, nil, e
	}
	hash := sha256.Sum256(raw)
	d.Fingerprint = hex.EncodeToString(hash[:])
	points.Fingerprint = d.Fingerprint
	points.Radius = d.Radius
	bounds := func(page, size, length int) (int, int) {
		start := min((page-1)*size, length)
		return start, min(start+size, length)
	}
	start, end := bounds(f.Page, 25, len(rows))
	d.Boards = rows[start:end]
	start, end = bounds(f.TargetPage, 25, len(targets))
	d.Targets = targets[start:end]
	return d, points, rows, targets, nil
}
func (s *CampaignMapService) Page(ctx context.Context, a models.StaffProfile, id int64, f models.CampaignMapFilter) (models.CampaignMapPage, error) {
	d, _, _, _, e := s.calculate(ctx, a, id, f)
	return d, e
}
func (s *CampaignMapService) Points(ctx context.Context, a models.StaffProfile, id int64, f models.CampaignMapFilter, expected string) (models.CampaignMapData, error) {
	d, p, _, _, e := s.calculate(ctx, a, id, f)
	if e == nil && expected != "" && expected != d.Fingerprint {
		return p, ErrConflict
	}
	return p, e
}
func (s *CampaignMapService) CSV(ctx context.Context, a models.StaffProfile, id int64, f models.CampaignMapFilter, expected string) ([]byte, error) {
	d, _, rows, targets, e := s.calculate(ctx, a, id, f)
	if e != nil {
		return nil, e
	}
	if expected != "" && expected != d.Fingerprint {
		return nil, ErrConflict
	}
	var body bytes.Buffer
	w := csv.NewWriter(&body)
	write := func(v []string) {
		if e == nil {
			e = w.Write(v)
		}
	}
	coord := func(n *float64) string {
		if n == nil {
			return ""
		}
		return strconv.FormatFloat(*n, 'f', 7, 64)
	}
	count := func(n *int64) string {
		if n == nil {
			return "Unknown"
		}
		return strconv.FormatInt(*n, 10)
	}
	write([]string{"Kind", "Entry ID", "Board/target ID", "Pin", "Identifier", "Name", "Market", "Address", "Vendor", "Media type", "Direction", "Width (inches)", "Height (inches)", "Selected", "Latitude", "Longitude", "Closest target", "Targets within radius", "Previous client completed campaigns", "Previous agency completed campaigns", "Mapping exclusion", "Input fingerprint"})
	for _, b := range rows {
		write([]string{"board", fmt.Sprint(b.EntryID), fmt.Sprint(b.ID), b.Pin, billingCSVText(b.Identifier), billingCSVText(b.Name), billingCSVText(b.Market), billingCSVText(b.Address), billingCSVText(b.Vendor), billingCSVText(b.Format), billingCSVText(b.Facing), billingCSVText(b.Width), billingCSVText(b.Height), strconv.FormatBool(b.Selected), coord(b.Latitude), coord(b.Longitude), b.Closest, fmt.Sprint(b.InRange), count(b.PreviousClient), count(b.PreviousAgency), b.Excluded, d.Fingerprint})
	}
	for _, t := range targets {
		write([]string{"target", "", fmt.Sprint(t.ID), t.Pin, "", billingCSVText(t.Name), billingCSVText(t.Market), billingCSVText(t.Address), "", "", "", "", "", "", coord(t.Latitude), coord(t.Longitude), "", "", "", "", "", d.Fingerprint})
	}
	w.Flush()
	if e != nil {
		return nil, e
	}
	return body.Bytes(), w.Error()
}
