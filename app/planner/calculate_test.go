package planner

import (
	"gohst/app/models"
	"testing"
)

func calculationFixture() Snapshot {
	from, until := "2027-01-01", "2027-01-28"
	s := Snapshot{Campaign: models.Campaign{StartDate: &from, EndDate: &until}, Criteria: Criteria{Engine: "solver", Budget: "300.00", Periods: "1", Units: 3, MaximumPerVendor: 2, Strategy: "cpm"}, RequestedMarkets: []int64{1}, Anchors: []Anchor{{Name: "Target", Latitude: 40, Longitude: -75}}}
	for i := 0; i < 5; i++ {
		lat, lon := 40+float64(i)*.02, -75.0
		imp := float64(50000 + i*1000)
		s.Candidates = append(s.Candidates, Candidate{Board: models.MediaBoard{ID: int64(i + 1), VendorID: int64(i%2 + 1), MarketID: 1, Latitude: &lat, Longitude: &lon, Width: "120", Height: "240"}, Quote: models.MediaQuote{Available: 1, Rate: "100", Production: "0", Install: "0", Spots: 1}, Impressions: &imp})
	}
	return s
}
func TestExactPlanningConstraints(t *testing.T) {
	s := calculationFixture()
	if e := BuildFeatures(&s); e != nil {
		t.Fatal(e)
	}
	summary := Select(&s)
	if len(summary.Recommended) != 3 || summary.TotalCost != "300.00" {
		t.Fatal(summary)
	}
	chosen := []Candidate{}
	for _, b := range s.Candidates {
		if b.Recommended {
			chosen = append(chosen, b)
		}
	}
	if e := ValidateSelection(s.Criteria, chosen, true, s.RequestedMarkets); e != nil {
		t.Fatal(e)
	}
	s.Criteria.Budget = "299.99"
	if ValidateSelection(s.Criteria, chosen, true, s.RequestedMarkets) == nil {
		t.Fatal("budget overrun")
	}
	s.Criteria.Budget = "300"
	s.Criteria.SpacingMiles = 100
	if ValidateSelection(s.Criteria, chosen, true, s.RequestedMarkets) == nil {
		t.Fatal("spacing ignored")
	}
}
func TestFeatureCostsAndMarketRelativeInputs(t *testing.T) {
	s := calculationFixture()
	s.Criteria.Periods = "1.5"
	s.Candidates[0].Quote.Spots = 2
	s.Candidates[0].Quote.Production = "0.01"
	s.Candidates[0].Quote.Install = "0.02"
	if e := BuildFeatures(&s); e != nil {
		t.Fatal(e)
	}
	if s.Candidates[0].TotalCost != "300.03" || *s.Candidates[0].Features["areaSqFt"] != 200 || *s.Candidates[0].Features["marketCandidateCount"] != 5 {
		t.Fatal(s.Candidates[0])
	}
	s.Candidates[1].Quote.End = "2027-01-02"
	if e := BuildFeatures(&s); e != nil || s.Candidates[1].Eligible {
		t.Fatal("partial flight admitted", e)
	}
	s.Criteria.ZIPs = []string{"00101"}
	s.Criteria.ZIPMode = "strict"
	if e := BuildFeatures(&s); e != nil {
		t.Fatal(e)
	}
	for _, b := range s.Candidates {
		if b.Eligible {
			t.Fatal("missing ZIP match treated eligible")
		}
	}
}
