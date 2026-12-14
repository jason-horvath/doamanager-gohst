package planner

import (
	"reflect"
	"testing"
)

func TestMarketSharesExactRemaindersAndResiduals(t *testing.T) {
	defaults := Criteria{Units: 3}
	if e := ValidateAdvanced(&defaults); e != nil || len(defaults.RankPriority) != 3 {
		t.Fatal("Default priorities", defaults, e)
	}
	if e := ValidateAdvanced(&defaults); e != nil {
		t.Fatal("Normalization must be idempotent", e)
	}
	c := Criteria{Units: 7, MarketTargets: []MarketTarget{{MarketID: 1, Percent: "50"}}}
	q, e := MarketQuotas(c, []int64{3, 1, 2})
	if e != nil || !reflect.DeepEqual(q, map[int64]int{1: 3, 2: 2, 3: 2}) {
		t.Fatal(q, e)
	}
	c.Units = 2
	c.MarketTargets = []MarketTarget{{1, "0"}, {2, "50"}, {3, "50"}}
	q, e = MarketQuotas(c, []int64{1, 2, 3})
	if e != nil || q[1] != 0 || q[2] != 1 || q[3] != 1 {
		t.Fatal(q, e)
	}
	c.MarketTargets = []MarketTarget{{99, "50"}}
	if _, e = MarketQuotas(c, []int64{1, 2}); e == nil {
		t.Fatal("Foreign market accepted")
	}
	c.MarketTargets = []MarketTarget{{1, "30"}, {2, "50"}}
	if _, e = MarketQuotas(c, []int64{1, 2}); e == nil {
		t.Fatal("Incomplete total accepted")
	}
	c.MarketTargets = []MarketTarget{{1, "0"}}
	c.MinimumPerMarket = 1
	if _, e = MarketQuotas(c, []int64{1, 2}); e == nil {
		t.Fatal("Minimum contradicting zero quota accepted")
	}
}
func TestAdvancedHardLimitsAndManualSelection(t *testing.T) {
	s := calculationFixture()
	s.Criteria.Budget = "1000"
	s.Criteria.MaximumPerVendor = 0
	s.Criteria.Units = 3
	s.Criteria.UnitsPerAnchor = 2
	s.Criteria.Tiers = []ProximityTier{{"close", 2, 1}, {"wide", 10, 2}}
	if e := BuildFeatures(&s); e != nil {
		t.Fatal(e)
	}
	summary := Select(&s)
	if len(summary.Recommended) != 2 || summary.Unfilled != 1 || len(summary.Allocation.Tiers) != 2 || summary.Allocation.Anchors[0].Selected != 2 {
		t.Fatal(summary)
	}
	selected := []Candidate{}
	for _, b := range s.Candidates {
		if b.Recommended {
			selected = append(selected, b)
		}
	}
	if e := ValidateSelection(s.Criteria, selected, false, s.RequestedMarkets); e != nil {
		t.Fatal(e)
	}
	selected = append(selected, s.Candidates[0])
	if e := ValidateSelection(s.Criteria, selected, false, s.RequestedMarkets); e == nil {
		t.Fatal("Anchor/tier overflow accepted")
	}
	s = calculationFixture()
	s.Criteria.Units = 5
	s.Criteria.Budget = "10000"
	s.Criteria.MaximumPerVendor = 0
	s.Criteria.VendorCapPercent = "40"
	for i := range s.Candidates {
		s.Candidates[i].Board.VendorID = 1
	}
	if e := BuildFeatures(&s); e != nil {
		t.Fatal(e)
	}
	summary = Select(&s)
	if len(summary.Recommended) != 1 || summary.Allocation.VendorLimit != 1 {
		t.Fatal("Partial result percentage was not enforced", summary)
	}
}
func TestAudienceAndPriorityConstraints(t *testing.T) {
	s := calculationFixture()
	s.Criteria.RequireDemographic = true
	s.Criteria.MinimumImpressions = 51000
	s.Criteria.MaximumCPM = "2"
	s.Candidates[1].AudienceSource = "demographic"
	if e := BuildFeatures(&s); e != nil {
		t.Fatal(e)
	}
	for i, b := range s.Candidates {
		if b.Eligible != (i == 1) {
			t.Fatal("Audience requirement not enforced", i, b.Reason)
		}
	}
	c := s.Criteria
	c.Units = 3
	c.Tiers = []ProximityTier{{"a", 10, 1}}
	if ValidateAdvanced(&c) == nil {
		t.Fatal("Contradictory tiers accepted")
	}
	c.Tiers = nil
	c.RankPriority = []string{"cpm", "cpm"}
	if ValidateAdvanced(&c) == nil {
		t.Fatal("Repeated priority accepted")
	}
	c.RankPriority = []string{"distance", "impressions", "cpm"}
	if e := ValidateAdvanced(&c); e != nil {
		t.Fatal(e)
	}
}
func TestGeminiClosedShortlistAndNativeConstraints(t *testing.T) {
	s := calculationFixture()
	s.Criteria.GeminiShortlist = 3
	if e := BuildFeatures(&s); e != nil {
		t.Fatal(e)
	}
	Select(&s)
	request := GeminiShortlist(s)
	if len(request.Candidates) != 3 {
		t.Fatal("Shortlist bound")
	}
	ranked := []GeminiChoice{}
	for i := len(request.Candidates) - 1; i >= 0; i-- {
		ranked = append(ranked, GeminiChoice{request.Candidates[i].BoardID, "proximity"})
	}
	if e := ValidateGemini(request, ranked); e != nil {
		t.Fatal(e)
	}
	bad := append([]GeminiChoice{}, ranked...)
	bad[0].BoardID = 999999
	if ValidateGemini(request, bad) == nil {
		t.Fatal("Invented ID accepted")
	}
	bad = append([]GeminiChoice{}, ranked...)
	bad[0] = bad[1]
	if ValidateGemini(request, bad) == nil {
		t.Fatal("Duplicate accepted")
	}
	for i := range s.Candidates {
		for rank, r := range ranked {
			if s.Candidates[i].Board.ID == r.BoardID {
				s.Candidates[i].GeminiRank = &GeminiRank{rank + 1, r.Reason}
			}
		}
	}
	s.Criteria.Engine = "gemini"
	s.Criteria.Units = 1
	summary := Select(&s)
	if len(summary.Recommended) != 1 || summary.Recommended[0] != ranked[0].BoardID {
		t.Fatal("Gemini ordering not applied", summary)
	}
	if summary.Allocation.VendorLimit != 2 {
		t.Fatal(summary)
	}
}
