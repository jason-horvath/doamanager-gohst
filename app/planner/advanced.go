package planner

import (
	"errors"
	"fmt"
	"gohst/app/media"
	"math/big"
	"sort"
	"strings"
)

type ProximityTier struct {
	Label       string  `json:"label"`
	RadiusMiles float64 `json:"radius_miles"`
	Units       int     `json:"units"`
}
type MarketTarget struct {
	MarketID int64  `json:"market_id"`
	Percent  string `json:"percent"`
}
type AllocationCount struct {
	Key      string `json:"key"`
	Label    string `json:"label"`
	Target   int    `json:"target"`
	Selected int    `json:"selected"`
	Eligible int    `json:"eligible"`
}
type AllocationReport struct {
	Markets          []AllocationCount `json:"markets"`
	Tiers            []AllocationCount `json:"tiers"`
	Anchors          []AllocationCount `json:"anchors"`
	VendorLimit      int               `json:"vendor_limit"`
	UnknownAudience  int               `json:"unknown_audience"`
	FallbackAudience int               `json:"fallback_audience"`
}

func ValidateAdvanced(c *Criteria) error {
	if c.UnitsPerAnchor < 0 || c.UnitsPerAnchor > 50 || len(c.Tiers) > 4 || len(c.MarketTargets) > 250 || len(c.RankPriority) > 3 || c.DemographicID < 0 || c.RatingsBy < 0 || c.RatingsBy > 10 || c.RatingsRange < 0 || c.RatingsRange > 100 || bad(c.MinimumImpressions) || c.MinimumImpressions < 0 || c.MinimumImpressions > 1e12 || len(c.Objective) > 4000 {
		return errors.New("Check advanced targeting limits.")
	}
	if c.GeminiShortlist == 0 {
		c.GeminiShortlist = max(160, c.Units)
	}
	if c.GeminiShortlist < c.Units || c.GeminiShortlist > 500 {
		return errors.New("Gemini shortlist must cover requested units and contain at most 500 boards.")
	}
	if c.MaximumCPM != "" && (!media.ValidMoney(c.MaximumCPM) || media.Zero(c.MaximumCPM).Sign() <= 0) {
		return errors.New("Maximum CPM must be a positive decimal.")
	}
	if c.VendorCapPercent != "" && (!media.ValidMoney(c.VendorCapPercent) || media.Zero(c.VendorCapPercent).Cmp(big.NewRat(1, 1)) < 0 || media.Zero(c.VendorCapPercent).Cmp(big.NewRat(100, 1)) > 0) {
		return errors.New("Vendor percentage must be between 1 and 100.")
	}
	seen := map[string]bool{}
	for _, p := range c.RankPriority {
		if !one(p, "cpm", "impressions", "distance") || seen[p] {
			return errors.New("Ranking priorities must be distinct CPM, impressions and distance factors.")
		}
		seen[p] = true
	}
	for _, p := range []string{"cpm", "impressions", "distance"} {
		if !seen[p] {
			c.RankPriority = append(c.RankPriority, p)
		}
	}
	last, sum := 0.0, 0
	labels := map[string]bool{}
	for _, t := range c.Tiers {
		if strings.TrimSpace(t.Label) == "" || len(t.Label) > 50 || labels[t.Label] || bad(t.RadiusMiles) || t.RadiusMiles <= last || t.RadiusMiles > 500 || t.Units < 1 || t.Units > 250 {
			return errors.New("Use unique tier names, increasing positive radii and positive board quotas.")
		}
		last = t.RadiusMiles
		sum += t.Units
		labels[t.Label] = true
	}
	if len(c.Tiers) > 0 && sum != c.Units {
		return errors.New("Proximity tier quotas must sum to the requested board count.")
	}
	markets := map[int64]bool{}
	percent := new(big.Rat)
	for _, m := range c.MarketTargets {
		if m.MarketID <= 0 || markets[m.MarketID] || !media.ValidMoney(m.Percent) || media.Zero(m.Percent).Sign() < 0 || media.Zero(m.Percent).Cmp(big.NewRat(100, 1)) > 0 {
			return errors.New("Use distinct requested markets and percentages between 0 and 100.")
		}
		markets[m.MarketID] = true
		percent.Add(percent, media.Zero(m.Percent))
	}
	if percent.Cmp(big.NewRat(100, 1)) > 0 {
		return errors.New("Market percentages cannot exceed 100 percent.")
	}
	sort.Slice(c.MarketTargets, func(i, j int) bool { return c.MarketTargets[i].MarketID < c.MarketTargets[j].MarketID })
	return nil
}

// Largest-remainder apportionment preserves the exact requested total. Unset
// markets receive equal shares of the exact residual; explicit zero stays zero.
func MarketQuotas(c Criteria, requested []int64) (map[int64]int, error) {
	out := map[int64]int{}
	if len(c.MarketTargets) == 0 {
		return out, nil
	}
	scope := append([]int64{}, requested...)
	if c.MarketID > 0 {
		scope = []int64{c.MarketID}
	}
	sort.Slice(scope, func(i, j int) bool { return scope[i] < scope[j] })
	allowed := map[int64]bool{}
	for _, id := range scope {
		allowed[id] = true
	}
	weights := map[int64]*big.Rat{}
	used := new(big.Rat)
	for _, t := range c.MarketTargets {
		if !allowed[t.MarketID] {
			return nil, errors.New("Allocation percentages must name markets in this campaign scope.")
		}
		weights[t.MarketID] = media.Zero(t.Percent)
		used.Add(used, weights[t.MarketID])
	}
	missing := []int64{}
	for _, id := range scope {
		if weights[id] == nil {
			missing = append(missing, id)
		}
	}
	remaining := new(big.Rat).Sub(big.NewRat(100, 1), used)
	if len(missing) == 0 && remaining.Sign() != 0 {
		return nil, errors.New("When all scoped markets are specified, percentages must total 100.")
	}
	for _, id := range missing {
		weights[id] = new(big.Rat).Quo(remaining, big.NewRat(int64(len(missing)), 1))
	}
	type remainder struct {
		id       int64
		fraction *big.Rat
	}
	rem := []remainder{}
	assigned := 0
	for _, id := range scope {
		exact := new(big.Rat).Mul(weights[id], big.NewRat(int64(c.Units), 100))
		n := new(big.Int).Quo(exact.Num(), exact.Denom()).Int64()
		out[id] = int(n)
		assigned += int(n)
		rem = append(rem, remainder{id, new(big.Rat).Sub(exact, big.NewRat(n, 1))})
	}
	sort.SliceStable(rem, func(i, j int) bool { return rem[i].fraction.Cmp(rem[j].fraction) > 0 })
	for i := 0; i < c.Units-assigned; i++ {
		out[rem[i].id]++
	}
	for _, id := range scope {
		if out[id] < c.MinimumPerMarket {
			return nil, errors.New("A market percentage quota is lower than the requested minimum per market.")
		}
	}
	return out, nil
}
func VendorLimit(c Criteria, count int) int {
	cap := c.MaximumPerVendor
	if c.VendorCapPercent != "" {
		r := new(big.Rat).Mul(media.Zero(c.VendorCapPercent), big.NewRat(int64(count), 100))
		v := max(1, int(new(big.Int).Quo(r.Num(), r.Denom()).Int64()))
		if cap == 0 || v < cap {
			cap = v
		}
	}
	return cap
}
func AssignTier(c Criteria, b Candidate, counts []int) int {
	if len(c.Tiers) == 0 {
		return -1
	}
	if b.Distance == nil {
		return -2
	}
	for i, t := range c.Tiers {
		if *b.Distance <= t.RadiusMiles && counts[i] < t.Units {
			return i
		}
	}
	return -2
}
func AdvancedEligible(s *Snapshot) {
	c := s.Criteria
	for i := range s.Candidates {
		b := &s.Candidates[i]
		if !b.Eligible {
			continue
		}
		reason := ""
		if len(c.Tiers) > 0 && (b.Distance == nil || *b.Distance > c.Tiers[len(c.Tiers)-1].RadiusMiles) {
			reason = "Outside all proximity tiers."
		}
		if c.RequireDemographic && b.AudienceSource != "demographic" {
			reason = "No matching demographic/rating/range observation; generic fallback is disabled."
		}
		if c.MinimumImpressions > 0 && (b.Impressions == nil || *b.Impressions < c.MinimumImpressions) {
			reason = "Impressions are unknown or below the requested minimum."
		}
		if c.MaximumCPM != "" && (b.CPM == nil || *b.CPM > number(c.MaximumCPM)) {
			reason = "CPM is unknown or above the requested maximum."
		}
		if reason != "" {
			b.Eligible = false
			b.Reason = reason
		}
	}
}
func ValidateAdvancedSelection(c Criteria, boards []Candidate, markets []int64) error {
	quotas, e := MarketQuotas(c, markets)
	if e != nil {
		return e
	}
	counts := map[int64]int{}
	anchors := map[int]int{}
	vendors := map[int64]int{}
	ordered := append([]Candidate{}, boards...)
	sort.SliceStable(ordered, func(i, j int) bool { return value(ordered[i].Distance) > value(ordered[j].Distance) })
	tiers := make([]int, len(c.Tiers))
	cap := VendorLimit(c, len(boards))
	for _, b := range ordered {
		counts[b.Board.MarketID]++
		vendors[b.Board.VendorID]++
		if cap > 0 && vendors[b.Board.VendorID] > cap {
			return errors.New("The resulting selection exceeds the combined vendor count/percentage limit.")
		}
		if len(quotas) > 0 && counts[b.Board.MarketID] > quotas[b.Board.MarketID] {
			return errors.New("The resulting selection exceeds a market allocation quota.")
		}
		if c.UnitsPerAnchor > 0 {
			if b.NearestAnchor == nil {
				return errors.New("A per-anchor plan requires a usable anchor for every board.")
			}
			anchors[*b.NearestAnchor]++
			if anchors[*b.NearestAnchor] > c.UnitsPerAnchor {
				return errors.New("The resulting selection exceeds a per-anchor limit.")
			}
		}
		t := AssignTier(c, b, tiers)
		if t == -2 {
			return errors.New("The resulting selection cannot fit the proximity tier quotas.")
		}
		if t >= 0 {
			tiers[t]++
		}
	}
	return nil
}
func ComparePriority(a, b Candidate, factor string) int {
	var av, bv *float64
	switch factor {
	case "cpm":
		av, bv = a.CPM, b.CPM
	case "distance":
		av, bv = a.Distance, b.Distance
	case "reach":
		av, bv = a.Reach, b.Reach
	default:
		av, bv = a.Impressions, b.Impressions
	}
	if av == nil && bv == nil {
		return 0
	}
	if av == nil {
		return 1
	}
	if bv == nil {
		return -1
	}
	if *av == *bv {
		return 0
	}
	less := *av < *bv
	if factor == "impressions" || factor == "reach" {
		less = !less
	}
	if less {
		return -1
	}
	return 1
}
func Allocation(s *Snapshot, ids []int) AllocationReport {
	c := s.Criteria
	out := AllocationReport{Markets: []AllocationCount{}, Tiers: []AllocationCount{}, Anchors: []AllocationCount{}, VendorLimit: VendorLimit(c, len(ids))}
	quotas, _ := MarketQuotas(c, s.RequestedMarkets)
	markets := map[int64]int{}
	anchors := map[int]int{}
	tiers := map[string]int{}
	em := map[int64]int{}
	ea := map[int]int{}
	et := map[string]int{}
	for _, b := range s.Candidates {
		if !b.Eligible {
			continue
		}
		em[b.Board.MarketID]++
		if b.NearestAnchor != nil {
			ea[*b.NearestAnchor]++
		}
		for _, t := range c.Tiers {
			if b.Distance != nil && *b.Distance <= t.RadiusMiles {
				et[t.Label]++
			}
		}
	}
	for _, i := range ids {
		b := s.Candidates[i]
		markets[b.Board.MarketID]++
		if b.NearestAnchor != nil {
			anchors[*b.NearestAnchor]++
		}
		tiers[b.AllocatedTier]++
		if b.Impressions == nil {
			out.UnknownAudience++
		}
		if b.AudienceSource != "" && b.AudienceSource != "demographic" {
			out.FallbackAudience++
		}
	}
	mids := append([]int64{}, s.RequestedMarkets...)
	if c.MarketID > 0 {
		mids = []int64{c.MarketID}
	}
	for _, id := range mids {
		out.Markets = append(out.Markets, AllocationCount{fmt.Sprint(id), fmt.Sprintf("Market #%d", id), max(quotas[id], c.MinimumPerMarket), markets[id], em[id]})
	}
	for _, t := range c.Tiers {
		out.Tiers = append(out.Tiers, AllocationCount{t.Label, fmt.Sprintf("%s · within %.2f miles", t.Label, t.RadiusMiles), t.Units, tiers[t.Label], et[t.Label]})
	}
	for i, a := range s.Anchors {
		out.Anchors = append(out.Anchors, AllocationCount{fmt.Sprint(i), a.Name, c.UnitsPerAnchor, anchors[i], ea[i]})
	}
	return out
}
