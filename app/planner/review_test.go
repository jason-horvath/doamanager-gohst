package planner

import (
	"fmt"
	"strings"
	"testing"
)

func TestCompareFrozenPlans(t *testing.T) {
	impressions := 100.0
	old := Run{ID: 1, Fingerprint: "old", Criteria: Criteria{Periods: "1", Engine: "signal"}, Summary: Summary{ModelVersion: "model-a"}}
	current := Run{ID: 2, Fingerprint: "new", Criteria: Criteria{Periods: "2", Engine: "solver"}}
	left := []ReviewBoard{{ID: 1, Number: "001", Cost: "0.10", MarketID: 1, VendorID: 1, Impressions: &impressions}, {ID: 2, Number: "002", Cost: "0.20", MarketID: 2, VendorID: 1}}
	right := []ReviewBoard{{ID: 2, Number: "002", Cost: "0.25", MarketID: 2, VendorID: 1}, {ID: 3, Number: "003", Cost: "0.30", MarketID: 2, VendorID: 2, Impressions: &impressions}}
	d := Compare(old, current, left, right, ComparisonQuery{Basis: "review", State: "all", Page: 1})
	if d.Added != 1 || d.Removed != 1 || d.Retained != 1 || d.CostDelta != "0.25" || d.Before.Totals.TotalCost != "0.30" || d.After.Totals.TotalCost != "0.55" {
		t.Fatal(d)
	}
	if d.Before.Totals.UnknownImpressions != 1 || d.Before.Totals.KnownImpressions != 100 || len(d.After.Totals.Markets) != 1 || len(d.After.Totals.Vendors) != 2 {
		t.Fatal("Unknown impression or coverage totals lost", d)
	}
	if len(d.CriteriaDifferences) != 2 || len(d.Warnings) != 4 || d.Items[1].CostDelta != "0.05" {
		t.Fatal("Missing criteria/model/duration context", d)
	}
	reverse := Compare(current, old, right, left, ComparisonQuery{Basis: "recommended", State: "retained", Page: 1})
	if reverse.CostDelta != "-0.25" || reverse.Total != 1 || reverse.Items[0].ID != 2 || reverse.Items[0].CostDelta != "-0.05" {
		t.Fatal(reverse)
	}
}

func TestComparisonPaginationAndSearch(t *testing.T) {
	boards := []ReviewBoard{}
	for i := int64(1); i <= 101; i++ {
		boards = append(boards, ReviewBoard{ID: i, Cost: "0.01", Number: fmt.Sprintf("ZIP-00%d", i), Vendor: "Vendor", Market: "Market"})
	}
	d := Compare(Run{}, Run{}, nil, boards, ComparisonQuery{State: "all", Page: 2})
	if len(d.Items) != 40 || d.Items[0].ID != 41 || d.Items[39].ID != 80 || d.Total != 101 || d.CostDelta != "1.01" {
		t.Fatal(d)
	}
	d = Compare(Run{}, Run{}, nil, boards, ComparisonQuery{State: "added", Query: "zip-00101", Page: 1})
	if len(d.Items) != 1 || d.Total != 1 || d.Added != 101 || d.Items[0].ID != 101 {
		t.Fatal(d)
	}
	if !strings.Contains(d.After.Totals.TotalCost, ".") {
		t.Fatal("Money lost decimal precision")
	}
}
