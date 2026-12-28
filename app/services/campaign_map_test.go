package services

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"gohst/app/models"
	"math"
	"strings"
	"testing"
	"time"
)

type mapFixtureRepo struct {
	data  models.CampaignMapInput
	calls int
}

func (r *mapFixtureRepo) Input(_ context.Context, _ models.StaffProfile, _ int64, _ models.CampaignMapFilter) (models.CampaignMapInput, error) {
	r.calls++
	return r.data, nil
}
func mapFixture() *mapFixtureRepo {
	now := time.Now().UTC()
	snapshot := models.CampaignPDFSnapshot{Campaign: models.Campaign{ID: 1, AgencyID: 2, ClientID: 3}, BaseSnapshotID: 1, BaseCapturedAt: &now, Options: models.CampaignPDFOptions{Format: "both"}, VendorNames: true, MaxProximity: 10, Radius: 1, Markets: []models.CampaignPDFMarket{{ID: 1, Name: "Market", Boards: []models.CampaignPDFBoard{{EntryID: 1, ID: 10, MarketID: 1, Market: "Market", Number: "TEST-10", Name: "=danger", Found: true, ShowMap: true, Digital: true, Selected: true, Latitude: pdfFloat(40), Longitude: pdfFloat(-75), Vendor: "Private Vendor", Photo: models.CampaignPDFImage{Key: "PRIVATE-KEY-MUST-NOT-LEAK"}}, {EntryID: 2, ID: 10, MarketID: 1, Market: "Market", Number: "TEST-10", Found: true, ShowMap: true, MapOnly: true, Latitude: pdfFloat(40), Longitude: pdfFloat(-75)}}}}}
	AssignPDFTargets(&snapshot, []models.CampaignPDFTarget{{ID: 8, Name: "Near client", Latitude: pdfFloat(40.001), Longitude: pdfFloat(-75)}})
	PlanPDFPins(&snapshot)
	return &mapFixtureRepo{data: models.CampaignMapInput{Snapshot: snapshot, HistoryCapturedAt: &now, TargetCapturedAt: &now, Purchases: map[int64]models.MapPurchases{10: {Agency: 2, Client: 3}}}}
}
func TestCampaignMapProjectionAndPrivateDTO(t *testing.T) {
	r := mapFixture()
	s := NewCampaignMapService(r)
	ctx := context.Background()
	a := models.StaffProfile{ID: 1, Role: "admin"}
	d, e := s.Page(ctx, a, 1, models.CampaignMapFilter{})
	if e != nil || d.BoardTotal != 2 || d.UniqueBoards != 1 || d.PinTotal != 1 || d.MapOnly != 1 || d.Selected != 1 || d.TargetTotal != 1 || d.Boards[0].Pin != "A" || *d.Boards[0].PreviousClient != 3 || d.Boards[0].InRange != 1 {
		t.Fatal("map projection", d, e)
	}
	b, _ := json.Marshal(d)
	if strings.Contains(string(b), "PRIVATE-KEY") {
		t.Fatal("file metadata leaked")
	}
	points, e := s.Points(ctx, a, 1, models.CampaignMapFilter{}, d.Fingerprint)
	if e != nil || len(points.Points) != 3 || points.Points[0].Pin != "A" {
		t.Fatal("point associations lost", points, e)
	}
	hidden, e := s.Page(ctx, a, 1, models.CampaignMapFilter{Vendors: "hide", State: "map_only"})
	if e != nil || hidden.BoardTotal != 1 || hidden.Boards[0].Vendor != "" || hidden.Fingerprint == d.Fingerprint {
		t.Fatal("visibility/filter", hidden, e)
	}
	r.data.Snapshot.Markets[0].Boards[0].Name = "Native edit"
	if _, e = s.Points(ctx, a, 1, models.CampaignMapFilter{}, d.Fingerprint); !errors.Is(e, ErrConflict) {
		t.Fatal("stale point map accepted", e)
	}
	if _, e = s.CSV(ctx, a, 1, models.CampaignMapFilter{}, d.Fingerprint); !errors.Is(e, ErrConflict) {
		t.Fatal("stale CSV accepted", e)
	}
	r.data.Snapshot.Markets[0].Boards[0].Number = "=unsafe"
	r.data.HistoryCapturedAt = nil
	d, e = s.Page(ctx, a, 1, models.CampaignMapFilter{})
	if e != nil || d.Boards[0].PreviousClient != nil {
		t.Fatal("missing history became zero", d, e)
	}
	b, e = s.CSV(ctx, a, 1, models.CampaignMapFilter{Format: "unitNumber"}, "")
	if e != nil {
		t.Fatal(e)
	}
	reader := csv.NewReader(strings.NewReader(string(b)))
	records, e := reader.ReadAll()
	if e != nil || len(records) != 4 || records[1][4] != "'=unsafe" {
		t.Fatal("CSV shape", len(records), e)
	}
}
func TestCampaignMapBoundsAndUnknownCoordinates(t *testing.T) {
	r := mapFixture()
	base := r.data.Snapshot.Markets[0].Boards[0]
	for i := int64(3); i <= 32; i++ {
		b := base
		b.EntryID = i
		b.ID = i + 20
		b.Number = fmt.Sprint(i)
		r.data.Snapshot.Markets[0].Boards = append(r.data.Snapshot.Markets[0].Boards, b)
	}
	r.data.Snapshot.Markets[0].Boards[0].Latitude = pdfFloat(math.NaN())
	r.data.Snapshot.Markets[0].Boards[0].ID = 0
	r.data.Snapshot.Markets[0].Boards[1].ShowMap = false
	PlanPDFPins(&r.data.Snapshot)
	s := NewCampaignMapService(r)
	ctx := context.Background()
	a := models.StaffProfile{ID: 1, Role: "admin"}
	d, e := s.Page(ctx, a, 1, models.CampaignMapFilter{})
	if e != nil || len(d.Boards) != 25 || d.BoardTotal != 32 || d.Unmapped != 2 {
		t.Fatal("bounded rows/exclusions", d, e)
	}
	for _, b := range d.Boards {
		if b.ID == 0 && (b.PreviousAgency != nil || b.PreviousClient != nil) {
			t.Fatal("invalid board identity became a zero history", b)
		}
	}
	second, e := s.Page(ctx, a, 1, models.CampaignMapFilter{Page: 2})
	if e != nil || len(second.Boards) != 7 || d.Fingerprint != second.Fingerprint {
		t.Fatal("pagination changed inputs", second, e)
	}
	for _, f := range []models.CampaignMapFilter{{State: "bad"}, {Page: -1}, {TargetPage: -1}, {MarketID: -1}, {Format: "bad"}, {Vendors: "bad"}, {Type: "bad"}, {Query: string([]byte{0xff})}} {
		if _, e = s.Page(ctx, a, 1, f); !errors.Is(e, ErrInvalidFilter) {
			t.Fatal("bad filter", f, e)
		}
	}
	r.calls = 0
	if _, e = s.Page(ctx, models.StaffProfile{ID: 2, Role: "vendor"}, 1, models.CampaignMapFilter{}); !errors.Is(e, ErrForbidden) || r.calls != 0 {
		t.Fatal("permission after data lookup", e)
	}
}
func TestMapHiddenFormatsCannotAttractTargets(t *testing.T) {
	r := mapFixture()
	snapshot := r.data.Snapshot
	snapshot.Markets[0].Boards = append(snapshot.Markets[0].Boards, models.CampaignPDFBoard{ID: 30, Found: true, ShowMap: false, Latitude: pdfFloat(50), Longitude: pdfFloat(-85)})
	snapshot.Markets[0].Targets = nil
	AssignPDFTargets(&snapshot, []models.CampaignPDFTarget{{ID: 30, Name: "Near hidden board only", Latitude: pdfFloat(50.001), Longitude: pdfFloat(-85)}})
	PlanPDFPins(&snapshot)
	if len(snapshot.Markets[0].Targets) != 0 || snapshot.Markets[0].Boards[2].Pin != "" {
		t.Fatal("hidden format affected geographic selection", snapshot)
	}
}
