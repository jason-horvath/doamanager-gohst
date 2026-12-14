package planner

import (
	"gohst/app/models"
	"sort"
	"strconv"
	"strings"
)

type CoverageQuery struct {
	Variant     string
	Basis       string
	State       string
	Eligibility string
	Query       string
	MarketID    int64
	Page        int
}
type BaselineBoard struct {
	Board models.MediaBoard `json:"board"`
}
type CoverageEntry struct {
	ID     int64 `json:"id"`
	Status int   `json:"status"`
}
type ImpactRow struct {
	Board       models.MediaBoard `json:"board"`
	Entries     []CoverageEntry   `json:"entries"`
	State       string            `json:"state"`
	Planned     bool              `json:"planned"`
	Captured    bool              `json:"captured"`
	Eligible    bool              `json:"eligible"`
	Reason      string            `json:"reason"`
	Cost        *string           `json:"cost"`
	Impressions *float64          `json:"impressions"`
}
type ImpactCounts struct {
	ExistingPicked        int      `json:"existing_picked"`
	Planned               int      `json:"planned"`
	Active                int      `json:"active"`
	Unused                int      `json:"unused"`
	Other                 int      `json:"other"`
	Existing              int      `json:"existing"`
	Kept                  int      `json:"kept"`
	New                   int      `json:"new"`
	Restored              int      `json:"restored"`
	Omitted               int      `json:"omitted"`
	RemainingUnused       int      `json:"remaining_unused"`
	ActiveNotCaptured     int      `json:"active_not_captured"`
	ActiveBlocked         int      `json:"active_blocked"`
	ActiveEligibleOmitted int      `json:"active_eligible_omitted"`
	Entries               int      `json:"entries"`
	DuplicateBoards       int      `json:"duplicate_boards"`
	UnlinkedEntries       int      `json:"unlinked_entries"`
	ActiveMatchPercent    *float64 `json:"active_match_percent"`
	PlanExistingPercent   *float64 `json:"plan_existing_percent"`
	AllExistingPercent    *float64 `json:"all_existing_percent"`
}
type ImpactMarket struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	Active   int    `json:"active"`
	Planned  int    `json:"planned"`
	Kept     int    `json:"kept"`
	Restored int    `json:"restored"`
	New      int    `json:"new"`
	Omitted  int    `json:"omitted"`
}
type PlanImpact struct {
	EligibleTotal  int            `json:"eligible_total"`
	RunID          int64          `json:"run_id"`
	Fingerprint    string         `json:"fingerprint"`
	ReadOnly       bool           `json:"read_only"`
	Basis          string         `json:"basis"`
	Variant        string         `json:"variant"`
	ReviewRevision int64          `json:"review_revision"`
	MetadataFrozen bool           `json:"metadata_frozen"`
	Counts         ImpactCounts   `json:"counts"`
	PlanTotals     ReviewTotals   `json:"plan_totals"`
	Markets        []ImpactMarket `json:"markets"`
	Warnings       []string       `json:"warnings"`
	Items          []ImpactRow    `json:"items"`
	Total          int            `json:"total"`
	Page           int            `json:"page"`
}

// Impact projects membership only from the captured baseline and the explicitly
// chosen plan. Filters affect detail rows, never the complete-set statistics.
func Impact(run Run, baseline []Entry, boards []BaselineBoard, cards []Candidate, selected []int64, q CoverageQuery, metadataFrozen bool) PlanImpact {
	out := PlanImpact{RunID: run.ID, Fingerprint: run.Fingerprint, ReadOnly: run.Archived, Basis: q.Basis, Variant: q.Variant, MetadataFrozen: metadataFrozen, Markets: []ImpactMarket{}, Warnings: []string{}, Items: []ImpactRow{}, Page: q.Page}
	rows := map[int64]*ImpactRow{}
	unlinked := []ImpactRow{}
	ensure := func(id int64) *ImpactRow {
		if rows[id] == nil {
			rows[id] = &ImpactRow{Board: models.MediaBoard{ID: id, Number: strconv.FormatInt(id, 10)}, Entries: []CoverageEntry{}}
		}
		return rows[id]
	}
	for _, e := range baseline {
		out.Counts.Entries++
		if e.UnitID <= 0 {
			out.Counts.UnlinkedEntries++
			unlinked = append(unlinked, ImpactRow{Entries: []CoverageEntry{{e.ID, e.Status}}, State: "unlinked", Reason: "Captured Media entry has no linked board ID."})
			continue
		}
		row := ensure(e.UnitID)
		row.Entries = append(row.Entries, CoverageEntry{e.ID, e.Status})
	}
	for _, b := range boards {
		if row := rows[b.Board.ID]; row != nil {
			row.Board = b.Board
		}
	}
	for _, b := range cards {
		row := ensure(b.Board.ID)
		row.Board = b.Board
		row.Captured = true
		row.Eligible = b.Eligible
		row.Reason = b.Reason
		cost := b.TotalCost
		row.Cost = &cost
		row.Impressions = b.Impressions
	}
	for _, id := range selected {
		if row := rows[id]; row != nil && row.Eligible {
			row.Planned = true
		}
	}
	ids := []int64{}
	for id := range rows {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	plan := []ReviewBoard{}
	markets := map[int64]*ImpactMarket{}
	all := []ImpactRow{}
	for _, id := range ids {
		r := rows[id]
		active, unused := false, false
		for _, e := range r.Entries {
			active = active || e.Status == 1
			unused = unused || e.Status == 2
		}
		if len(r.Entries) > 0 {
			out.Counts.Existing++
		}
		if len(r.Entries) > 1 {
			out.Counts.DuplicateBoards++
		}
		switch {
		case active:
			out.Counts.Active++
		case unused:
			out.Counts.Unused++
		case len(r.Entries) > 0:
			out.Counts.Other++
		}
		switch {
		case r.Planned && active:
			r.State = "kept"
			out.Counts.Kept++
		case r.Planned && unused:
			r.State = "restored"
			out.Counts.Restored++
		case r.Planned:
			r.State = "new"
			out.Counts.New++
		case active:
			r.State = "omitted"
			out.Counts.Omitted++
			if !r.Captured {
				out.Counts.ActiveNotCaptured++
			} else if !r.Eligible {
				out.Counts.ActiveBlocked++
			} else {
				out.Counts.ActiveEligibleOmitted++
			}
		case unused:
			r.State = "unused"
			out.Counts.RemainingUnused++
		case len(r.Entries) > 0:
			r.State = "other"
		default:
			continue
		}
		if !r.Captured {
			r.Reason = "No candidate was captured for this board. Availability, scope, exclusions or inventory eligibility may have prevented entry; inspect Media/RFP before changing it."
		} else if r.Eligible && !r.Planned {
			r.Reason = "Eligible alternative, outside this chosen plan. Ranking, budget and joint allocation determine recommendations."
		} else if r.Planned {
			r.Reason = "Eligible captured candidate in this chosen plan."
		}
		m := markets[r.Board.MarketID]
		if m == nil {
			m = &ImpactMarket{ID: r.Board.MarketID, Name: r.Board.Market}
			markets[m.ID] = m
		}
		if active {
			m.Active++
		}
		if r.Planned {
			if len(r.Entries) > 0 {
				out.Counts.ExistingPicked++
			}
			out.Counts.Planned++
			m.Planned++
			cost := "0.00"
			if r.Cost != nil {
				cost = *r.Cost
			}
			plan = append(plan, ReviewBoard{ID: id, Number: r.Board.Number, Name: r.Board.Name, MarketID: r.Board.MarketID, Market: r.Board.Market, VendorID: r.Board.VendorID, Vendor: r.Board.Vendor, Cost: cost, Impressions: r.Impressions})
		}
		switch r.State {
		case "kept":
			m.Kept++
		case "restored":
			m.Restored++
		case "new":
			m.New++
		case "omitted":
			m.Omitted++
		}
		all = append(all, *r)
	}
	percent := func(n, d int) *float64 {
		if d == 0 {
			return nil
		}
		v := float64(n) * 100 / float64(d)
		return &v
	}
	out.Counts.ActiveMatchPercent = percent(out.Counts.Kept, out.Counts.Active)
	out.Counts.PlanExistingPercent = percent(out.Counts.ExistingPicked, out.Counts.Planned)
	out.Counts.AllExistingPercent = percent(out.Counts.ExistingPicked, out.Counts.Existing)
	out.PlanTotals = ReviewSummary(plan)
	for _, m := range markets {
		out.Markets = append(out.Markets, *m)
	}
	sort.Slice(out.Markets, func(i, j int) bool { return out.Markets[i].ID < out.Markets[j].ID })
	if !metadataFrozen && len(baseline) > 0 {
		out.Warnings = append(out.Warnings, "Historical run: baseline membership is frozen, but missing baseline labels come from the original inventory projection. New runs freeze these details.")
	}
	if out.Counts.DuplicateBoards > 0 {
		out.Warnings = append(out.Warnings, "Multiple captured Media associations share a board. Coverage counts each board once, with active membership taking precedence; review every linked entry before applying changes.")
	}
	if out.Counts.UnlinkedEntries > 0 {
		out.Warnings = append(out.Warnings, "Unlinked Media entries are excluded from board-count denominators and remain available in the detail list.")
	}
	if q.Basis == "review" {
		out.Warnings = append(out.Warnings, "This projection uses your saved checks. Unsaved or missing reviews do not become recommendations or proposal Media.")
	}
	all = append(all, unlinked...)
	for _, row := range all {
		if q.State != "all" && row.State != q.State {
			continue
		}
		if q.MarketID > 0 && row.Board.MarketID != q.MarketID {
			continue
		}
		if q.MarketID == -1 && row.Board.MarketID != 0 {
			continue
		}
		if q.Eligibility == "eligible" && !row.Eligible || q.Eligibility == "blocked" && (!row.Captured || row.Eligible) || q.Eligibility == "not_captured" && row.Captured {
			continue
		}
		if q.Query != "" {
			text := strings.Join([]string{strconv.FormatInt(row.Board.ID, 10), row.Board.Number, row.Board.Name, row.Board.Market, row.Board.Vendor, row.Reason}, " ")
			for _, e := range row.Entries {
				text += " " + strconv.FormatInt(e.ID, 10)
			}
			if !strings.Contains(strings.ToLower(text), strings.ToLower(q.Query)) {
				continue
			}
		}
		if row.Eligible {
			out.EligibleTotal++
		}
		if out.Total >= (q.Page-1)*40 && len(out.Items) < 40 {
			out.Items = append(out.Items, row)
		}
		out.Total++
	}
	return out
}
