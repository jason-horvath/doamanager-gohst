package planner

import (
	"gohst/app/models"
	"reflect"
	"testing"
)

func TestImpactSetArithmeticDuplicatesUnknownAndDenominators(t *testing.T) {
	entries := []Entry{{ID: 11, UnitID: 1, Status: 1}, {ID: 12, UnitID: 1, Status: 2}, {ID: 21, UnitID: 2, Status: 2}, {ID: 31, UnitID: 3, Status: 1}, {ID: 41, UnitID: 4, Status: 1}, {ID: 51, UnitID: 5, Status: 2}, {ID: 61, UnitID: 6, Status: 3}, {ID: 71, UnitID: 0, Status: 1}, {ID: 81, UnitID: 8, Status: 1}}
	cards := []Candidate{}
	for _, id := range []int64{1, 2, 4, 5, 6, 7, 8} {
		cards = append(cards, Candidate{Board: models.MediaBoard{ID: id, Number: "Board", MarketID: id % 2, Market: "Market", VendorID: 1}, Eligible: id != 4, TotalCost: "10.01"})
	}
	q := CoverageQuery{Variant: "primary", Basis: "recommended", State: "all", Eligibility: "all", Page: 1}
	run := Run{ID: 1}
	out := Impact(run, entries, nil, cards, []int64{1, 2, 6, 7}, q, true)
	c := out.Counts
	if c.Active != 4 || c.Unused != 2 || c.Other != 1 || c.Existing != 7 || c.Planned != 4 || c.Kept != 1 || c.Restored != 1 || c.New != 2 || c.Omitted != 3 || c.ActiveNotCaptured != 1 || c.ActiveBlocked != 1 || c.ActiveEligibleOmitted != 1 || c.UnlinkedEntries != 1 || c.DuplicateBoards != 1 || c.ExistingPicked != 3 {
		t.Fatalf("Counts %+v", c)
	}
	if *c.ActiveMatchPercent != 25 || *c.PlanExistingPercent != 75 || *c.AllExistingPercent != float64(3)*100/7 || out.PlanTotals.TotalCost != "40.04" || out.PlanTotals.UnknownImpressions != 4 {
		t.Fatal(out)
	}
	if out.Total != 9 || out.EligibleTotal != 6 {
		t.Fatal("Complete union", out.Total, out.EligibleTotal)
	}
	marketActive, marketPlanned := 0, 0
	for _, m := range out.Markets {
		marketActive += m.Active
		marketPlanned += m.Planned
	}
	if marketActive != c.Active || marketPlanned != c.Planned {
		t.Fatal("Market totals drift")
	}
	q.State = "omitted"
	filtered := Impact(run, entries, nil, cards, []int64{1, 2, 6, 7}, q, true)
	if filtered.Total != 3 || filtered.EligibleTotal != 1 || !reflect.DeepEqual(filtered.Counts, out.Counts) {
		t.Fatal("Filter changed denominators", filtered)
	}
	q.Eligibility = "not_captured"
	filtered = Impact(run, entries, nil, cards, []int64{1, 2, 6, 7}, q, true)
	if filtered.Total != 1 || filtered.Items[0].Board.ID != 3 {
		t.Fatal(filtered)
	}
	empty := Impact(run, nil, nil, nil, nil, CoverageQuery{State: "all", Page: 1}, true)
	if empty.Counts.ActiveMatchPercent != nil || empty.Counts.AllExistingPercent != nil || empty.Counts.PlanExistingPercent != nil {
		t.Fatal("Undefined ratios fabricated zero", empty.Counts)
	}
}
func TestImpactPaginationAndFrozenMembership(t *testing.T) {
	entries := []Entry{}
	cards := []Candidate{}
	for i := int64(1); i <= 90; i++ {
		entries = append(entries, Entry{ID: i, UnitID: i, Status: 1})
		cards = append(cards, Candidate{Board: models.MediaBoard{ID: i, Number: "Frozen inventory"}, Eligible: true, TotalCost: "0.01"})
	}
	out := Impact(Run{ID: 1}, entries, nil, cards, []int64{1}, CoverageQuery{State: "omitted", Page: 2}, true)
	if out.Total != 89 || len(out.Items) != 40 || out.Items[0].Board.ID != 42 || out.Counts.Omitted != 89 {
		t.Fatal(out.Total, len(out.Items), out.Counts)
	}
}
