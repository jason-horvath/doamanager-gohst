package services

import (
	"context"
	"gohst/app/models"
	"sort"
	"strconv"
	"strings"
	"time"
)

type flightDays struct{ start, end int64 }

func normalizedFlightRanges(ranges []flightDays) []flightDays {
	out := []flightDays{}
	sort.Slice(ranges, func(i, j int) bool {
		if ranges[i].start == ranges[j].start {
			return ranges[i].end < ranges[j].end
		}
		return ranges[i].start < ranges[j].start
	})
	for _, r := range ranges {
		if len(out) == 0 || out[len(out)-1].end+1 < r.start {
			out = append(out, r)
		} else {
			out[len(out)-1].end = max(out[len(out)-1].end, r.end)
		}
	}
	return out
}
func flightRangeDays(r models.FlightRange) (flightDays, bool) {
	s, e := parseFlightDate(r.Start)
	if e != nil || s.Year() < 1 {
		return flightDays{}, false
	}
	t, e := parseFlightDate(r.End)
	if e != nil || t.Before(s) {
		return flightDays{}, false
	}
	return flightDays{s.Unix() / 86400, t.Unix() / 86400}, true
}
func formatFlightRanges(ranges []flightDays) []models.FlightRange {
	out := []models.FlightRange{}
	for _, r := range ranges {
		out = append(out, models.FlightRange{Start: time.Unix(r.start*86400, 0).UTC().Format("2006-01-02"), End: time.Unix(r.end*86400, 0).UTC().Format("2006-01-02")})
	}
	return out
}
func intersectFlightRanges(a, b []flightDays) []flightDays {
	out := []flightDays{}
	for _, x := range a {
		for _, y := range b {
			start, end := max(x.start, y.start), min(x.end, y.end)
			if start <= end {
				out = append(out, flightDays{start, end})
			}
		}
	}
	return normalizedFlightRanges(out)
}
func flightGapRanges(target, covered []flightDays) []flightDays {
	out := []flightDays{}
	for _, t := range target {
		cursor := t.start
		for _, c := range covered {
			if c.end < cursor || c.start > t.end {
				continue
			}
			if c.start > cursor {
				out = append(out, flightDays{cursor, c.start - 1})
			}
			cursor = max(cursor, c.end+1)
			if cursor > t.end {
				break
			}
		}
		if cursor <= t.end {
			out = append(out, flightDays{cursor, t.end})
		}
	}
	return out
}
func countFlightDays(ranges []flightDays) int64 {
	var n int64
	for _, r := range ranges {
		n += r.end - r.start + 1
	}
	return n
}
func BuildFlightCoverage(source models.FlightCoverageSource) models.FlightCoverage {
	target := []flightDays{}
	for _, r := range source.Flights {
		if v, ok := flightRangeDays(r); ok {
			target = append(target, v)
		}
	}
	if len(target) == 0 {
		if r, ok := flightRangeDays(models.FlightRange{Start: source.Campaign.StartRaw, End: source.Campaign.EndRaw}); ok {
			target = append(target, r)
		}
	}
	target = normalizedFlightRanges(target)
	total := countFlightDays(target)
	type group struct {
		view   models.FlightCoverageGroup
		ranges []flightDays
		units  map[int64]bool
	}
	groups := map[string]*group{}
	add := func(key, typ, label, sub string, vendor, unit int64, ranges []flightDays) {
		g := groups[key]
		if g == nil {
			g = &group{view: models.FlightCoverageGroup{Key: key, Type: typ, Label: label, Sublabel: sub, VendorID: vendor, UnitID: unit}, units: map[int64]bool{}}
			groups[key] = g
		}
		g.ranges = append(g.ranges, ranges...)
		if unit > 0 {
			g.units[unit] = true
		}
	}
	add("overall", "overall", "Any selected media", "Cumulative campaign coverage", 0, 0, nil)
	for _, row := range source.Rows {
		r, ok := flightRangeDays(models.FlightRange{Start: row.Start, End: row.End})
		if !ok {
			continue
		}
		clipped := intersectFlightRanges([]flightDays{r}, target)
		if len(clipped) == 0 {
			continue
		}
		vendor, market := row.Vendor, row.Market
		if strings.TrimSpace(vendor) == "" {
			vendor = "Unknown vendor"
		}
		if strings.TrimSpace(market) == "" {
			market = "Unassigned market"
		}
		v, m, u := strconv.FormatInt(row.VendorID, 10), strconv.FormatInt(row.MarketID, 10), strconv.FormatInt(row.UnitID, 10)
		add("overall", "overall", "Any selected media", "Cumulative campaign coverage", 0, row.UnitID, clipped)
		add("vendor:"+v, "vendor", vendor, "Vendor coverage", row.VendorID, row.UnitID, clipped)
		add("market:"+m, "market", market, "Market coverage", row.VendorID, row.UnitID, clipped)
		add("vendor-market:"+v+":"+m, "vendorMarket", vendor, market, row.VendorID, row.UnitID, clipped)
		add("unit:"+u, "unit", row.Number, row.Name, row.VendorID, row.UnitID, clipped)
	}
	out := models.FlightCoverage{Campaign: source.Campaign, Targets: formatFlightRanges(target), SourceRows: len(source.Rows), Vendors: []models.FlightCoverageGroup{}, Markets: []models.FlightCoverageGroup{}, VendorMarkets: []models.FlightCoverageGroup{}, Units: []models.FlightCoverageGroup{}}
	for key, g := range groups {
		g.ranges = normalizedFlightRanges(g.ranges)
		v := g.view
		v.CoveredDays = countFlightDays(g.ranges)
		v.TotalDays = total
		if total > 0 {
			v.Percent = (v.CoveredDays*100 + total/2) / total
		}
		v.UnitCount = len(g.units)
		v.Intervals = formatFlightRanges(g.ranges)
		switch v.Type {
		case "overall":
			out.Overall = v
			out.Gaps = formatFlightRanges(flightGapRanges(target, g.ranges))
		case "vendor":
			out.Vendors = append(out.Vendors, v)
		case "market":
			out.Markets = append(out.Markets, v)
		case "vendorMarket":
			out.VendorMarkets = append(out.VendorMarkets, v)
		case "unit":
			out.Units = append(out.Units, v)
		}
		_ = key
	}
	order := func(list []models.FlightCoverageGroup) {
		sort.Slice(list, func(i, j int) bool {
			if list[i].Percent != list[j].Percent {
				return list[i].Percent > list[j].Percent
			}
			a, b := strings.ToLower(list[i].Label), strings.ToLower(list[j].Label)
			if a != b {
				return a < b
			}
			return list[i].Key < list[j].Key
		})
	}
	order(out.Vendors)
	order(out.Markets)
	order(out.VendorMarkets)
	order(out.Units)
	return out
}
func (s *FlightService) Coverage(ctx context.Context, a models.StaffProfile, campaign int64) (models.FlightCoverage, error) {
	if !canBrowse(a) {
		return models.FlightCoverage{}, ErrForbidden
	}
	if campaign <= 0 {
		return models.FlightCoverage{}, ErrNotFound
	}
	source, e := s.repository.CoverageSource(ctx, campaign)
	if e != nil {
		return models.FlightCoverage{}, notFound(e)
	}
	return BuildFlightCoverage(source), nil
}
