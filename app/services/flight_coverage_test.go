package services

import (
	"gohst/app/models"
	"testing"
)

func TestFlightCoverageUnionsTargetDaysAndKeepsGroups(t *testing.T) {
	source := models.FlightCoverageSource{Campaign: models.Campaign{}, Flights: []models.FlightRange{{Start: "2027-01-01", End: "2027-01-03"}, {Start: "2027-01-07", End: "2027-01-10"}, {Start: "2027-01-02", End: "2027-01-03"}, {Start: "2027-02-10", End: "2027-01-01"}}, Rows: []models.FlightCoverageRow{{UnitID: 1, VendorID: 10, MarketID: 20, Vendor: "Vendor A", Market: "North", Start: "2027-01-01", End: "2027-01-02"}, {UnitID: 1, VendorID: 10, MarketID: 20, Vendor: "Vendor A", Market: "North", Start: "2027-01-02", End: "2027-01-03"}, {UnitID: 2, VendorID: 11, MarketID: 20, Vendor: "Vendor B", Market: "North", Start: "2027-01-08", End: "2027-01-09"}}}
	d := BuildFlightCoverage(source)
	if d.Overall.TotalDays != 7 || d.Overall.CoveredDays != 5 || d.Overall.Percent != 71 || d.Overall.UnitCount != 2 {
		t.Fatal(d.Overall)
	}
	if len(d.Gaps) != 2 || d.Gaps[0].Start != "2027-01-07" || d.Gaps[1].Start != "2027-01-10" {
		t.Fatal(d.Gaps)
	}
	if len(d.Vendors) != 2 || len(d.Markets) != 1 || len(d.Units) != 2 {
		t.Fatal("coverage grouping lost entities")
	}
}
func TestFlightCoverageCampaignFallbackAndEmptyTarget(t *testing.T) {
	d := BuildFlightCoverage(models.FlightCoverageSource{Campaign: models.Campaign{StartRaw: "2027-01-01", EndRaw: "2027-01-28"}})
	if d.Overall.TotalDays != 28 || len(d.Gaps) != 1 {
		t.Fatal(d)
	}
	d = BuildFlightCoverage(models.FlightCoverageSource{})
	if d.Overall.Percent != 0 || len(d.Targets) != 0 {
		t.Fatal("empty target gained coverage")
	}
}
