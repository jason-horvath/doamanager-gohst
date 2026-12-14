package planner

import (
	"encoding/json"
	"gohst/app/media"
	"math/big"
	"sort"
	"strings"
	"time"
)

// ReviewBoard is deliberately smaller than a scored card: no raw source,
// photograph bytes, private document paths, feature vectors or explanations.
type ReviewBoard struct {
	ID          int64    `json:"id"`
	Number      string   `json:"number"`
	Name        string   `json:"name"`
	MarketID    int64    `json:"market_id"`
	Market      string   `json:"market"`
	VendorID    int64    `json:"vendor_id"`
	Vendor      string   `json:"vendor"`
	Cost        string   `json:"cost"`
	Impressions *float64 `json:"impressions"`
}
type Review struct {
	RunID       int64         `json:"run_id"`
	Revision    int64         `json:"revision"`
	Fingerprint string        `json:"fingerprint"`
	Boards      []ReviewBoard `json:"boards"`
	View        CardQuery     `json:"view"`
	UpdatedAt   *time.Time    `json:"updated_at"`
	ReadOnly    bool          `json:"read_only"`
}
type ReviewCommand struct {
	RequestKey  string    `json:"request_key"`
	Revision    int64     `json:"revision"`
	Fingerprint string    `json:"fingerprint"`
	BoardIDs    []int64   `json:"board_ids"`
	View        CardQuery `json:"view"`
}
type ReviewReceipt struct {
	Revision int64 `json:"revision"`
	Replayed bool  `json:"replayed"`
}
type ComparisonQuery struct {
	OtherRun int64  `json:"other_run"`
	Basis    string `json:"basis"`
	State    string `json:"state"`
	Query    string `json:"q"`
	Page     int    `json:"page"`
}
type CoverageCount struct {
	ID    int64  `json:"id"`
	Name  string `json:"name"`
	Count int    `json:"count"`
}
type ReviewTotals struct {
	Boards             int             `json:"boards"`
	TotalCost          string          `json:"total_cost"`
	KnownImpressions   float64         `json:"known_impressions"`
	UnknownImpressions int             `json:"unknown_impressions"`
	Markets            []CoverageCount `json:"markets"`
	Vendors            []CoverageCount `json:"vendors"`
}
type ComparisonSide struct {
	Run            Run          `json:"run"`
	ReviewRevision int64        `json:"review_revision"`
	Totals         ReviewTotals `json:"totals"`
}
type ComparisonRow struct {
	ID        int64        `json:"id"`
	State     string       `json:"state"`
	Before    *ReviewBoard `json:"before"`
	After     *ReviewBoard `json:"after"`
	CostDelta string       `json:"cost_delta"`
}
type CriteriaDifference struct {
	Field  string `json:"field"`
	Before string `json:"before"`
	After  string `json:"after"`
}
type Comparison struct {
	Basis               string               `json:"basis"`
	Before              ComparisonSide       `json:"before"`
	After               ComparisonSide       `json:"after"`
	Added               int                  `json:"added"`
	Removed             int                  `json:"removed"`
	Retained            int                  `json:"retained"`
	CostDelta           string               `json:"cost_delta"`
	CriteriaDifferences []CriteriaDifference `json:"criteria_differences"`
	Warnings            []string             `json:"warnings"`
	Items               []ComparisonRow      `json:"items"`
	Total               int                  `json:"total"`
	Page                int                  `json:"page"`
}

func ReviewSummary(boards []ReviewBoard) ReviewTotals {
	out := ReviewTotals{Boards: len(boards), Markets: []CoverageCount{}, Vendors: []CoverageCount{}}
	cost := new(big.Rat)
	markets, vendors := map[int64]CoverageCount{}, map[int64]CoverageCount{}
	for _, b := range boards {
		cost.Add(cost, media.Zero(b.Cost))
		if b.Impressions == nil {
			out.UnknownImpressions++
		} else {
			out.KnownImpressions += *b.Impressions
		}
		for _, group := range []struct {
			values map[int64]CoverageCount
			id     int64
			name   string
		}{{markets, b.MarketID, b.Market}, {vendors, b.VendorID, b.Vendor}} {
			value := group.values[group.id]
			value.ID = group.id
			value.Name = group.name
			value.Count++
			group.values[group.id] = value
		}
	}
	out.TotalCost = media.Money(cost)
	for _, v := range markets {
		out.Markets = append(out.Markets, v)
	}
	for _, v := range vendors {
		out.Vendors = append(out.Vendors, v)
	}
	sort.Slice(out.Markets, func(i, j int) bool { return out.Markets[i].ID < out.Markets[j].ID })
	sort.Slice(out.Vendors, func(i, j int) bool { return out.Vendors[i].ID < out.Vendors[j].ID })
	return out
}

// Compare describes captured plans; it never runs a provider or changes Media.
// Before is the comparison run, After is the run currently being reviewed.
func Compare(before, after Run, left, right []ReviewBoard, q ComparisonQuery) Comparison {
	out := Comparison{Basis: q.Basis, Before: ComparisonSide{Run: before, Totals: ReviewSummary(left)}, After: ComparisonSide{Run: after, Totals: ReviewSummary(right)}, Page: q.Page, Items: []ComparisonRow{}, Warnings: []string{}, CriteriaDifferences: []CriteriaDifference{}}
	out.CostDelta = media.Money(new(big.Rat).Sub(media.Zero(out.After.Totals.TotalCost), media.Zero(out.Before.Totals.TotalCost)))
	l, r := map[int64]*ReviewBoard{}, map[int64]*ReviewBoard{}
	ids := map[int64]bool{}
	for i := range left {
		l[left[i].ID] = &left[i]
		ids[left[i].ID] = true
	}
	for i := range right {
		r[right[i].ID] = &right[i]
		ids[right[i].ID] = true
	}
	ordered := make([]int64, 0, len(ids))
	for id := range ids {
		ordered = append(ordered, id)
	}
	sort.Slice(ordered, func(i, j int) bool { return ordered[i] < ordered[j] })
	for _, id := range ordered {
		row := ComparisonRow{ID: id, Before: l[id], After: r[id], State: "retained"}
		old, newCost := "0", "0"
		if row.Before != nil {
			old = row.Before.Cost
		} else {
			row.State = "added"
		}
		if row.After != nil {
			newCost = row.After.Cost
		} else {
			row.State = "removed"
		}
		row.CostDelta = media.Money(new(big.Rat).Sub(media.Zero(newCost), media.Zero(old)))
		switch row.State {
		case "added":
			out.Added++
		case "removed":
			out.Removed++
		default:
			out.Retained++
		}
		if q.State != "all" && q.State != row.State {
			continue
		}
		if q.Query != "" {
			text := ""
			for _, b := range []*ReviewBoard{row.Before, row.After} {
				if b != nil {
					text += " " + strings.Join([]string{b.Number, b.Name, b.Market, b.Vendor}, " ")
				}
			}
			if !strings.Contains(strings.ToLower(text), strings.ToLower(q.Query)) {
				continue
			}
		}
		if out.Total >= (q.Page-1)*40 && len(out.Items) < 40 {
			out.Items = append(out.Items, row)
		}
		out.Total++
	}
	var old, newCriteria map[string]json.RawMessage
	raw, _ := json.Marshal(before.Criteria)
	json.Unmarshal(raw, &old)
	raw, _ = json.Marshal(after.Criteria)
	json.Unmarshal(raw, &newCriteria)
	keys := []string{}
	for k := range newCriteria {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, key := range keys {
		if string(old[key]) != string(newCriteria[key]) {
			out.CriteriaDifferences = append(out.CriteriaDifferences, CriteriaDifference{key, string(old[key]), string(newCriteria[key])})
		}
	}
	if before.Fingerprint != after.Fingerprint {
		out.Warnings = append(out.Warnings, "Frozen inputs differ. Each side uses its own captured quotes, targeting and proposal state; this is not a live-price comparison.")
	}
	if before.Criteria.Periods != after.Criteria.Periods {
		out.Warnings = append(out.Warnings, "Planning periods differ. Total vendor costs cover different durations.")
	}
	if before.Summary.ModelVersion != after.Summary.ModelVersion || before.Criteria.Engine != after.Criteria.Engine {
		out.Warnings = append(out.Warnings, "Engines or model versions differ. Local scores are not comparable across runs.")
	}
	if q.Basis == "review" {
		out.Warnings = append(out.Warnings, "Checked reviews belong to your account. An unsaved review is empty; saving checks does not change proposal Media.")
	}
	return out
}
