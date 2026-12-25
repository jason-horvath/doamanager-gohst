package planner

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"gohst/app/media"
	"gohst/app/proximity"
	"math"
	"math/big"
	"regexp"
	"sort"
	"strings"
	"time"
)

var zipPattern = regexp.MustCompile(`^[0-9]{5}$`)

func Validate(c Criteria) (Criteria, error) {
	c.Budget = CanonicalBudget(c.Budget)
	if c.Engine == "" {
		c.Engine = "signal"
	}
	if c.ZIPMode == "" {
		c.ZIPMode = "prefer"
	}
	if c.AnchorMode == "" {
		c.AnchorMode = "auto"
	}
	if c.Strategy == "" {
		c.Strategy = "balanced"
	}
	if !one(c.Engine, "signal", "solver", "gemini", "both") || !one(c.ZIPMode, "prefer", "strict", "legacy") || !one(c.AnchorMode, "auto", "locations", "markets", "both") || !one(c.Strategy, "balanced", "cpm", "impressions", "distance", "reach") || !media.ValidMoney(c.Budget) || media.Zero(c.Budget).Sign() <= 0 || media.Zero(c.Budget).Cmp(big.NewRat(1000000000, 1)) > 0 || !media.ValidMoney(c.Periods) || media.Zero(c.Periods).Cmp(big.NewRat(1, 1)) < 0 || media.Zero(c.Periods).Cmp(big.NewRat(120, 1)) > 0 || c.Units < 1 || c.Units > 250 || c.MarketID < 0 || c.MinimumPerMarket < 0 || c.MinimumPerMarket > 250 || c.MaximumPerVendor < 0 || c.MaximumPerVendor > 250 || bad(c.SpacingMiles) || c.SpacingMiles < 0 || c.SpacingMiles > 100 || bad(c.RadiusMiles) || c.RadiusMiles < 0 || c.RadiusMiles > 500 || bad(c.BorderMiles) || c.BorderMiles < 0 || c.BorderMiles > 10 || len(c.ZIPs) > 100 || len(c.Counties) > 100 {
		return c, errors.New("Check budget, periods, units and targeting constraints.")
	}
	if e := ValidateAdvanced(&c); e != nil {
		return c, e
	}
	c.ZIPs = unique(c.ZIPs)
	for _, z := range c.ZIPs {
		if !zipPattern.MatchString(z) {
			return c, errors.New("ZIP codes must contain five digits, including leading zeros.")
		}
	}
	c.Counties = unique(c.Counties)
	for _, v := range c.Counties {
		if len(v) > 100 || strings.ContainsAny(v, "\x00\r\n") {
			return c, errors.New("Check county names.")
		}
	}
	if len(c.ZIPs) > 0 && (c.GeographySnapshot <= 0 || c.GeographyDataset <= 0) {
		return c, errors.New("Choose an imported geography version before targeting ZIPs.")
	}
	return c, nil
}
func one(v string, allowed ...string) bool {
	for _, a := range allowed {
		if v == a {
			return true
		}
	}
	return false
}
func unique(v []string) []string {
	out := []string{}
	seen := map[string]bool{}
	for _, s := range v {
		s = strings.TrimSpace(s)
		if s != "" && !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	sort.Strings(out)
	return out
}
func bad(v float64) bool { return math.IsNaN(v) || math.IsInf(v, 0) }
func ptr(v float64) *float64 {
	if bad(v) {
		return nil
	}
	return &v
}
func number(v string) float64 { f, _ := media.Zero(v).Float64(); return f }
func Hash(v any) string {
	b, _ := json.Marshal(v)
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}
func Miles(a, b, c, d float64) float64 {
	r := math.Pi / 180
	h := math.Pow(math.Sin((c-a)*r/2), 2) + math.Cos(a*r)*math.Cos(c*r)*math.Pow(math.Sin((d-b)*r/2), 2)
	return 3958.7613 * 2 * math.Atan2(math.Sqrt(h), math.Sqrt(math.Max(0, 1-h)))
}
func Coordinates(c Candidate) bool {
	return c.Board.Latitude != nil && c.Board.Longitude != nil && !bad(*c.Board.Latitude) && !bad(*c.Board.Longitude) && math.Abs(*c.Board.Latitude) <= 90 && math.Abs(*c.Board.Longitude) <= 180 && (*c.Board.Latitude != 0 || *c.Board.Longitude != 0)
}
func nearest(c Candidate, anchors []Anchor) (float64, *int) {
	distance := 9999.0
	var index *int
	if Coordinates(c) {
		for i, a := range anchors {
			d := Miles(*c.Board.Latitude, *c.Board.Longitude, a.Latitude, a.Longitude)
			if d < distance {
				distance = d
				v := i
				index = &v
			}
		}
	}
	return distance, index
}
func BuildFeatures(s *Snapshot) error {
	if s.Campaign.StartDate == nil || s.Campaign.EndDate == nil {
		return errors.New("The campaign needs usable start and end dates before planning.")
	}
	from, e := time.Parse("2006-01-02", *s.Campaign.StartDate)
	if e != nil {
		return e
	}
	until, e := time.Parse("2006-01-02", *s.Campaign.EndDate)
	if e != nil || until.Before(from) {
		return errors.New("Check campaign dates.")
	}
	days := until.Sub(from).Hours()/24 + 1
	c := s.Criteria
	periods := number(c.Periods)
	budget := number(c.Budget)
	groups := map[int64][]int{}
	treeFor := func(anchors []Anchor) *proximity.Tree {
		points := make([]proximity.Point, len(anchors))
		for i, a := range anchors {
			points[i] = proximity.Point{Latitude: a.Latitude, Longitude: a.Longitude}
		}
		return proximity.New(points)
	}
	anchorTree, excludedTree, zipTree := treeFor(s.Anchors), treeFor(s.ExcludedAnchors), treeFor(s.ZIPCentroids)
	indexedNearest := func(b Candidate, anchors []Anchor, tree *proximity.Tree) (float64, *int) {
		if !Coordinates(b) {
			return 9999, nil
		}
		i, ok := tree.Nearest(proximity.Point{Latitude: *b.Board.Latitude, Longitude: *b.Board.Longitude})
		if !ok {
			return 9999, nil
		}
		return Miles(*b.Board.Latitude, *b.Board.Longitude, anchors[i].Latitude, anchors[i].Longitude), &i
	}
	for i := range s.Candidates {
		b := &s.Candidates[i]
		b.CPM = nil
		f := map[string]*float64{}
		set := func(k string, v float64) { f[k] = ptr(v) }
		flag := func(k string, v bool) {
			x := 0.0
			if v {
				x = 1
			}
			set(k, x)
		}
		spots := max(1, b.Quote.Spots)
		rate := media.Zero(b.Quote.Rate)
		total := new(big.Rat).Mul(new(big.Rat).Mul(rate, media.Zero(c.Periods)), big.NewRat(int64(spots), 1))
		total.Add(total, media.Zero(b.Quote.Production))
		total.Add(total, media.Zero(b.Quote.Install))
		b.TotalCost = media.Money(total)
		distance, anchor := indexedNearest(*b, s.Anchors, anchorTree)
		b.NearestAnchor = anchor
		if anchor != nil {
			b.Distance = ptr(distance)
		}
		excluded, _ := indexedNearest(*b, s.ExcludedAnchors, excludedTree)
		centroid, _ := indexedNearest(*b, s.ZIPCentroids, zipTree)
		set("campaignDays", days)
		set("campaignPeriods", periods)
		set("budget", budget)
		set("targetUnitCount", float64(c.Units))
		set("locationRadiusMiles", c.RadiusMiles)
		flag("hasTargetZips", len(c.ZIPs) > 0)
		f["zipMatch"] = nil
		for _, z := range c.ZIPs {
			if z == strings.TrimSpace(b.Board.ZIP) {
				set("zipMatch", 1)
			}
		}
		if len(c.ZIPs) > 0 && f["zipMatch"] == nil {
			set("zipMatch", 0)
		}
		set("distanceToTargetZipMiles", centroid)
		flag("withinTargetZipRadius", len(s.ZIPCentroids) > 0 && centroid <= zipRadius(c.RadiusMiles))
		flag("hasTargetCounties", len(c.Counties) > 0)
		f["countyMatch"] = nil
		if len(c.Counties) > 0 {
			set("countyMatch", 0)
			for _, county := range c.Counties {
				if strings.EqualFold(county, b.Board.County) {
					set("countyMatch", 1)
				}
			}
		}
		hasLocations, hasMarkets := false, false
		for _, a := range s.Anchors {
			hasLocations = hasLocations || a.Kind == "location"
			hasMarkets = hasMarkets || a.Kind == "market"
		}
		flag("hasTargetLocations", hasLocations)
		flag("hasMarketCenterAnchors", hasMarkets && !hasLocations)
		set("distanceMiles", distance)
		flag("withinTargetRadius", anchor != nil && c.RadiusMiles > 0 && distance <= c.RadiusMiles)
		f["approachScore"] = approach(*b, s.Anchors)
		flag("hasExcludedLocations", len(s.ExcludedAnchors) > 0)
		set("distanceToExcludedMiles", excluded)
		flag("withinExcludedRadius", len(s.ExcludedAnchors) > 0 && c.RadiusMiles > 0 && excluded <= c.RadiusMiles)
		flag("marketMatch", len(s.RequestedMarkets) == 0 || contains(s.RequestedMarkets, b.Board.MarketID))
		set("mediaTypeMatch", 1)
		price := number(b.Quote.Rate)
		set("price4Week", price)
		set("priceLog", math.Log1p(math.Max(0, price)))
		f["impressions"] = b.Impressions
		impressions := 0.0
		if b.Impressions != nil {
			impressions = math.Max(0, *b.Impressions)
		}
		set("impressionsLog", math.Log1p(impressions))
		if impressions > 0 {
			b.CPM = ptr(price * 1000 / impressions)
		}
		f["cpm"] = b.CPM
		set("totalMediaCost", price*periods*float64(spots))
		set("productionCost", number(b.Quote.Production))
		set("installationCost", number(b.Quote.Install))
		set("totalCandidateCost", number(b.TotalCost))
		set("candidateBudgetShare", number(b.TotalCost)/budget)
		set("spots", float64(spots))
		flag("isDigital", b.Board.Digital)
		flag("isIlluminated", b.Illuminated)
		set("height", number(b.Board.Height))
		set("width", number(b.Board.Width))
		set("areaSqFt", number(b.Board.Height)*number(b.Board.Width)/144)
		f["agencyPreviouslyPurchased"] = nil
		f["clientPreviouslyPurchased"] = nil
		if b.PreviousAgency != nil {
			set("agencyPreviouslyPurchased", float64(*b.PreviousAgency))
		}
		if b.PreviousClient != nil {
			set("clientPreviouslyPurchased", float64(*b.PreviousClient))
		}
		f["targetBoundaryDistanceMiles"] = b.BoundaryDistance
		flag("insideTargetPolygon", b.ZIPClass == "inside")
		b.Features = f
		b.Eligible = true
		b.Reason = ""
		if !Coordinates(*b) {
			b.Eligible = false
			b.Reason = "Usable coordinates are missing."
		}
		if b.Quote.Available != 1 || !media.ValidMoney(b.Quote.Rate) || rate.Sign() <= 0 {
			b.Eligible = false
			b.Reason = "A current available vendor quote is required."
		}

		for _, date := range []struct {
			value string
			start bool
		}{{b.Quote.Start, true}, {b.Quote.End, false}} {
			if date.value == "" || date.value == "0000-00-00" {
				continue
			}
			parsed, ok := quoteDate(date.value)
			if !ok || date.start && parsed.After(from) || !date.start && parsed.Before(until) {
				b.Eligible = false
				b.Reason = "The quote's availability dates do not cover the campaign flight."
			}
		}
		if len(s.ExcludedAnchors) > 0 && c.RadiusMiles > 0 && excluded <= c.RadiusMiles {
			b.Eligible = false
			b.Reason = "Inside an excluded-location radius."
		}
		if len(c.Tiers) == 0 && c.RadiusMiles > 0 && len(s.Anchors) > 0 && (anchor == nil || distance > c.RadiusMiles) {
			b.Eligible = false
			b.Reason = "Outside the target-location radius."
		}
		if len(c.ZIPs) > 0 && c.ZIPMode == "strict" && b.ZIPClass != "inside" && b.ZIPClass != "border" {
			b.Eligible = false
			b.Reason = "Outside the selected ZIP polygons and border."
		}
		if len(c.Counties) > 0 && (f["countyMatch"] == nil || *f["countyMatch"] == 0) {
			b.Eligible = false
			b.Reason = "Outside the selected counties."
		}
		if b.ReferenceBrand == "" {
			b.ReferenceBrand = ReferenceBrand(b.Board.VendorID, b.Board.Vendor)
		}
		if b.Quote.Origin == "source" && b.Quote.Notes == "ai_generated" {
			b.QuoteGenerated = true
		}
		if b.QuoteHidden {
			b.Eligible = false
			b.Reason = "The current vendor response is hidden."
		}
		if b.QuoteGenerated {
			b.Eligible = false
			b.Reason = "AI-generated draft pricing is not a vendor commitment."
		}
		if b.VendorRequestState == "declined" {
			b.Eligible = false
			b.Reason = "The vendor declined the campaign RFP; older board quotes are historical."
		}
		if b.ReferenceBrand != "" {
			b.Eligible = false
			b.Reason = "Big 3 reference inventory is excluded from AI planning."
		}
		if b.Eligible {
			groups[b.Board.MarketID] = append(groups[b.Board.MarketID], i)
		}
	}
	AdvancedEligible(s)
	groups = map[int64][]int{}
	for i, b := range s.Candidates {
		if b.Eligible {
			groups[b.Board.MarketID] = append(groups[b.Board.MarketID], i)
		}
	}
	for _, ids := range groups {
		sort.SliceStable(ids, func(i, j int) bool {
			return value(s.Candidates[ids[i]].Impressions) < value(s.Candidates[ids[j]].Impressions)
		})
		positive := []float64{}
		total := 0.0
		for _, i := range ids {
			v := value(s.Candidates[i].Impressions)
			total += v
			if v > 0 {
				positive = append(positive, v)
			}
		}
		median := 0.0
		if n := len(positive); n > 0 {
			median = positive[n/2]
			if n%2 == 0 {
				median = (positive[n/2-1] + median) / 2
			}
		}
		for rank, i := range ids {
			f := s.Candidates[i].Features
			v := value(s.Candidates[i].Impressions)
			f["marketCandidateCount"] = ptr(float64(len(ids)))
			percent := 1.0
			if len(ids) > 1 {
				percent = float64(rank) / float64(len(ids)-1)
			}
			f["marketImpressionsPercentile"] = ptr(percent)
			f["marketImpressionsIndex"] = ptr(0)
			f["marketImpressionsShare"] = ptr(0)
			if median > 0 {
				f["marketImpressionsIndex"] = ptr(v / median)
			}
			if total > 0 {
				f["marketImpressionsShare"] = ptr(v / total)
			}
		}
	}
	return nil
}
func value(v *float64) float64 {
	if v == nil {
		return 0
	}
	return *v
}
func contains(v []int64, id int64) bool {
	for _, x := range v {
		if x == id {
			return true
		}
	}
	return false
}
func approach(b Candidate, anchors []Anchor) *float64 {
	dirs := []string{"N", "NNE", "NE", "ENE", "E", "ESE", "SE", "SSE", "S", "SSW", "SW", "WSW", "W", "WNW", "NW", "NNW"}
	facing := -1.0
	for i, v := range dirs {
		if v == strings.ToUpper(strings.TrimSpace(b.Direction)) {
			facing = float64(i) * 22.5
		}
	}
	if facing < 0 || !Coordinates(b) || len(anchors) == 0 {
		return nil
	}
	_, index := nearest(b, anchors)
	if index == nil {
		return nil
	}
	a := anchors[*index]
	r := math.Pi / 180
	y := math.Sin((a.Longitude-*b.Board.Longitude)*r) * math.Cos(a.Latitude*r)
	x := math.Cos(*b.Board.Latitude*r)*math.Sin(a.Latitude*r) - math.Sin(*b.Board.Latitude*r)*math.Cos(a.Latitude*r)*math.Cos((a.Longitude-*b.Board.Longitude)*r)
	bearing := math.Atan2(y, x) / r
	return ptr(math.Round(math.Cos((bearing-facing)*r)*1000) / 1000)
}
func Select(s *Snapshot) Summary {
	c := s.Criteria
	summary := Summary{Engine: c.Engine, FeatureSchema: FeatureSchema, Recommended: []int64{}, TotalCost: "0.00", Warnings: append([]string{}, s.Warnings...), CandidateCount: len(s.Candidates)}
	ids := []int{}
	for i, b := range s.Candidates {
		s.Candidates[i].Recommended = false
		s.Candidates[i].AllocatedTier = ""
		if b.Eligible && (c.Engine != "gemini" || b.GeminiRank != nil) {
			ids = append(ids, i)
		}
	}
	summary.EligibleCount = len(ids)
	sort.SliceStable(ids, func(i, j int) bool {
		a, b := s.Candidates[ids[i]], s.Candidates[ids[j]]
		if c.ZIPMode == "prefer" && len(c.ZIPs) > 0 {
			tier := func(v Candidate) int {
				if v.ZIPClass == "inside" {
					return 0
				}
				if v.ZIPClass == "border" {
					return 1
				}
				return 2
			}
			if tier(a) != tier(b) {
				return tier(a) < tier(b)
			}
		}
		if (c.Engine == "signal" || c.Engine == "both") && a.Ranked != nil && b.Ranked != nil {
			if a.Ranked.Score != b.Ranked.Score {
				return a.Ranked.Score > b.Ranked.Score
			}
		}
		if c.Engine == "gemini" && a.GeminiRank != nil && b.GeminiRank != nil && a.GeminiRank.Rank != b.GeminiRank.Rank {
			return a.GeminiRank.Rank < b.GeminiRank.Rank
		}
		priority := c.RankPriority
		if c.Strategy != "balanced" || len(priority) == 0 {
			factor := c.Strategy
			if factor == "balanced" {
				factor = "cpm"
			}
			priority = []string{factor}
			for _, fallback := range []string{"cpm", "impressions", "distance"} {
				if fallback != factor {
					priority = append(priority, fallback)
				}
			}
		}
		for _, factor := range priority {
			if comparison := ComparePriority(a, b, factor); comparison != 0 {
				return comparison < 0
			}
		}
		return a.Board.ID < b.Board.ID
	})
	for rank, index := range ids {
		s.Candidates[index].PriorityRank = rank + 1
	}
	spent := new(big.Rat)
	vendors := map[int64]int{}
	markets := map[int64]int{}
	chosen := map[int]bool{}
	quotas, _ := MarketQuotas(c, s.RequestedMarkets)
	anchors := map[int]int{}
	tierCounts := make([]int, len(c.Tiers))
	vendorLimit := VendorLimit(c, c.Units)
	take := func(i int) bool {
		b := &s.Candidates[i]
		if chosen[i] || len(chosen) >= c.Units || vendorLimit > 0 && vendors[b.Board.VendorID] >= vendorLimit {
			return false
		}
		if len(quotas) > 0 && markets[b.Board.MarketID] >= quotas[b.Board.MarketID] {
			return false
		}
		if c.UnitsPerAnchor > 0 && (b.NearestAnchor == nil || anchors[*b.NearestAnchor] >= c.UnitsPerAnchor) {
			return false
		}
		tier := AssignTier(c, *b, tierCounts)
		if tier == -2 {
			return false
		}
		cost := media.Zero(b.TotalCost)
		next := new(big.Rat).Add(spent, cost)
		if next.Cmp(media.Zero(c.Budget)) > 0 {
			return false
		}
		if c.SpacingMiles > 0 {
			for other := range chosen {
				a := s.Candidates[other]
				if Miles(*a.Board.Latitude, *a.Board.Longitude, *b.Board.Latitude, *b.Board.Longitude) < c.SpacingMiles {
					return false
				}
			}
		}
		spent.Set(next)
		chosen[i] = true
		if tier >= 0 {
			tierCounts[tier]++
			b.AllocatedTier = c.Tiers[tier].Label
		}
		if b.NearestAnchor != nil {
			anchors[*b.NearestAnchor]++
		}
		vendors[b.Board.VendorID]++
		markets[b.Board.MarketID]++
		b.Recommended = true
		summary.Recommended = append(summary.Recommended, b.Board.ID)
		summary.Impressions += value(b.Impressions)
		return true
	}
	if c.MinimumPerMarket > 0 {
		wanted := append([]int64{}, s.RequestedMarkets...)
		if c.MarketID > 0 {
			wanted = []int64{c.MarketID}
		}
		sort.Slice(wanted, func(i, j int) bool { return wanted[i] < wanted[j] })
		for n := 0; n < c.MinimumPerMarket; n++ {
			for _, market := range wanted {
				for _, i := range ids {
					if s.Candidates[i].Board.MarketID == market && markets[market] <= n && take(i) {
						break
					}
				}
			}
		}
		for _, m := range wanted {
			if markets[m] < c.MinimumPerMarket {
				summary.Warnings = append(summary.Warnings, "A requested market minimum could not be met within the hard constraints.")
				break
			}
		}
	}
	if c.UnitsPerAnchor > 0 || len(c.Tiers) > 0 {
		// Preserve ranked order and balanced turns, skipping empty geographic
		// anchors instead of repeatedly scanning all candidates for every target.
		byAnchor := map[int][]int{}
		anchorIDs := []int{}
		for _, i := range ids {
			a := s.Candidates[i].NearestAnchor
			if a != nil && *a >= 0 && *a < len(s.Anchors) {
				if _, ok := byAnchor[*a]; !ok {
					anchorIDs = append(anchorIDs, *a)
				}
				byAnchor[*a] = append(byAnchor[*a], i)
			}
		}
		sort.Ints(anchorIDs)
		for turn := 0; turn < c.Units; turn++ {
			changed := false
			for _, anchor := range anchorIDs {
				for _, i := range byAnchor[anchor] {
					b := s.Candidates[i]
					if b.NearestAnchor != nil && *b.NearestAnchor == anchor && take(i) {
						changed = true
						break
					}
				}
			}
			if !changed {
				break
			}
		}
	} else {
		for _, i := range ids {
			take(i)
		}
	}
	// Percentage caps use the final partial count. Trim lowest-priority excess
	// without silently refilling into a different market/tier or relaxing spacing.
	if c.VendorCapPercent != "" {
		for {
			limit := VendorLimit(c, len(chosen))
			removed := false
			for n := len(ids) - 1; n >= 0; n-- {
				i := ids[n]
				b := &s.Candidates[i]
				if chosen[i] && vendors[b.Board.VendorID] > limit {
					delete(chosen, i)
					vendors[b.Board.VendorID]--
					b.Recommended = false
					removed = true
					break
				}
			}
			if !removed {
				break
			}
		}
	}
	summary.Recommended = []int64{}
	summary.Impressions = 0
	spent = new(big.Rat)
	selectedIndexes := []int{}
	for _, i := range ids {
		if chosen[i] {
			b := s.Candidates[i]
			summary.Recommended = append(summary.Recommended, b.Board.ID)
			summary.Impressions += value(b.Impressions)
			spent.Add(spent, media.Zero(b.TotalCost))
			selectedIndexes = append(selectedIndexes, i)
		}
	}
	if c.Strategy == "reach" {
		unknown := 0
		for _, i := range selectedIndexes {
			if s.Candidates[i].Reach == nil {
				unknown++
			}
		}
		if unknown > 0 {
			summary.Warnings = append(summary.Warnings, fmt.Sprintf("%d selected boards have unknown per-board reach; no campaign-level unique reach was inferred.", unknown))
		}
	}
	summary.Allocation = Allocation(s, selectedIndexes)
	summary.AudienceID = s.AudienceID
	for _, m := range summary.Allocation.Markets {
		if m.Selected < m.Target {
			summary.Warnings = append(summary.Warnings, fmt.Sprintf("%s: %d/%d target boards selected.", m.Label, m.Selected, m.Target))
		}
	}
	for _, t := range summary.Allocation.Tiers {
		if t.Selected < t.Target {
			summary.Warnings = append(summary.Warnings, fmt.Sprintf("%s: %d/%d target boards selected.", t.Label, t.Selected, t.Target))
		}
	}
	summary.TotalCost = media.Money(spent)
	summary.Unfilled = c.Units - len(chosen)
	if summary.Unfilled > 0 {
		summary.Warnings = append(summary.Warnings, "The requested unit count could not be filled without relaxing budget, spacing, targeting or vendor limits. No constraint was silently relaxed.")
	}
	return summary
}

func ValidateSelection(c Criteria, boards []Candidate, requireMinimums bool, markets []int64) error {
	if e := ValidateAdvancedSelection(c, boards, markets); e != nil {
		return e
	}
	if len(boards) > c.Units {
		return errors.New("The resulting selection exceeds the requested unit count.")
	}
	spent := new(big.Rat)
	vendors := map[int64]int{}
	counts := map[int64]int{}
	for i, b := range boards {
		if !b.Eligible || !Coordinates(b) {
			return errors.New("Every chosen board must remain eligible with usable coordinates.")
		}
		spent.Add(spent, media.Zero(b.TotalCost))
		vendors[b.Board.VendorID]++
		counts[b.Board.MarketID]++
		if c.MaximumPerVendor > 0 && vendors[b.Board.VendorID] > c.MaximumPerVendor {
			return errors.New("The resulting selection exceeds a vendor limit.")
		}
		for j := 0; j < i; j++ {
			a := boards[j]
			if c.SpacingMiles > 0 && Miles(*a.Board.Latitude, *a.Board.Longitude, *b.Board.Latitude, *b.Board.Longitude) < c.SpacingMiles {
				return errors.New("The resulting selection violates minimum board spacing.")
			}
		}
	}
	if spent.Cmp(media.Zero(c.Budget)) > 0 {
		return errors.New("The resulting selection exceeds the planning budget.")
	}
	if requireMinimums && c.MinimumPerMarket > 0 {
		if c.MarketID > 0 {
			markets = []int64{c.MarketID}
		}
		for _, m := range markets {
			if counts[m] < c.MinimumPerMarket {
				return errors.New("The resulting selection does not meet every requested market minimum.")
			}
		}
	}
	return nil
}

func quoteDate(raw string) (time.Time, bool) {
	for _, format := range []string{"2006-01-02", "2006-01-02 15:04:05", "01/02/2006", "1/2/2006"} {
		v, e := time.Parse(format, strings.TrimSpace(raw))
		if e == nil {
			return v, true
		}
	}
	return time.Time{}, false
}

func CanonicalBudget(raw string) string {
	clean := strings.TrimSpace(strings.NewReplacer("$", "", ",", "").Replace(raw))
	if !media.ValidMoney(clean) || media.Zero(clean).Cmp(media.Zero(media.Money(media.Zero(clean)))) != 0 {
		return ""
	}
	return media.Money(media.Zero(clean))
}
func zipRadius(radius float64) float64 {
	if radius > 0 {
		return radius
	}
	return 1
}
