package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"gohst/app/models"
	"gohst/app/planner"
	"gohst/app/services"
	"strconv"
	"time"
)

// MapWorkbench projects scalar evidence only. Full card features/explanations and
// raw quote/input data are deliberately absent from this bounded map read.
func (r *Planner) MapWorkbench(ctx context.Context, a models.StaffProfile, c, id int64, variant string) (planner.MapWorkbench, error) {
	out := planner.MapWorkbench{RunID: id, Variant: variant, Boards: []planner.MapBoard{}, Anchors: []planner.Anchor{}, ProximityRadii: []float64{}, Warnings: []string{}}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	tx, e := beginTrackedTx(ctx, r.db, &sql.TxOptions{Isolation: sql.LevelRepeatableRead}, a, "planner.MapWorkbench")
	if e != nil {
		return out, e
	}
	defer tx.Rollback()
	if _, e = mediaAccess(ctx, tx, a, c, false); e != nil {
		return out, e
	}
	job, e := plannerRunSummary(ctx, tx, c, id)
	if e != nil {
		return out, e
	}
	if job.State != "ready" || !plannerVariantAvailable(job, variant) {
		return out, services.ErrConflict
	}
	out.Fingerprint = job.Fingerprint
	out.GeographySnapshot = job.Criteria.GeographySnapshot
	out.GeographyDataset = job.Criteria.GeographyDataset
	out.Radius = job.Criteria.RadiusMiles
	for _, t := range job.Criteria.Tiers {
		out.ProximityRadii = append(out.ProximityRadii, t.RadiusMiles)
	}
	var raw []byte
	e = tx.QueryRowContext(ctx, `SELECT jsonb_build_object('source_id',payload->'source_id','baseline_version',payload->'baseline_version','baseline_boards',coalesce(payload->'baseline_boards','[]'),'anchors',coalesce(payload->'anchors','[]'),'current',(SELECT coalesce(jsonb_agg(jsonb_build_object('id',v->'id','unit_id',v->'unit_id','status',v->'status')),'[]') FROM jsonb_array_elements(payload->'current')v)) FROM planner.runs WHERE id=$1`, id).Scan(&raw)
	if e != nil {
		return out, e
	}
	var frozen planner.Snapshot
	if e = json.Unmarshal(raw, &frozen); e != nil {
		return out, e
	}
	if len(frozen.Current) > 2000 || len(frozen.Anchors) > 100000 || len(frozen.BaselineBoards) > 2000 {
		return out, plannerProblem("Map context exceeds its capture bound. Create a narrowed run.")
	}
	out.BaselineFrozen = frozen.BaselineVersion == 1
	out.SourceID = frozen.SourceID
	out.Anchors = append(out.Anchors, frozen.Anchors...)
	out.BaselineEntries = len(frozen.Current)
	entries := map[int64][]int64{}
	active, unused := map[int64]bool{}, map[int64]bool{}
	for _, v := range frozen.Current {
		if v.UnitID <= 0 {
			continue
		}
		entries[v.UnitID] = append(entries[v.UnitID], v.ID)
		active[v.UnitID] = active[v.UnitID] || v.Status == 1
		unused[v.UnitID] = unused[v.UnitID] || v.Status == 2
	}
	rank := `coalesce(nullif((data->>'priority_rank')::int,0),(data->'ranked'->>'rank')::int)`
	recommendation := `recommended`
	if variant == "gemini" || job.Criteria.Engine == "gemini" {
		rank = `(data->'gemini_rank'->>'rank')::int`
	}
	if variant == "gemini" {
		recommendation = `coalesce((data->>'gemini_recommended')::boolean,false)`
	}
	rows, e := tx.QueryContext(ctx, `SELECT board_id,coalesce(data->'board'->>'number',''),coalesce(data->'board'->>'name',''),coalesce(data->'board'->>'market',''),coalesce(data->'board'->>'vendor',''),coalesce((data->'board'->>'digital')::boolean,false),(data->'board'->>'latitude')::double precision,(data->'board'->>'longitude')::double precision,eligible,`+recommendation+`,`+rank+`,coalesce(data->>'total_cost',''),(data->>'impressions')::double precision,(data->>'previous_agency')::bigint,(data->>'previous_client')::bigint FROM planner.cards WHERE run_id=$1 ORDER BY board_id LIMIT 2001`, id)
	if e != nil {
		return out, e
	}
	captured := map[int64]bool{}
	for rows.Next() {
		v := planner.MapBoard{Candidate: true, EntryIDs: []int64{}}
		if e = rows.Scan(&v.ID, &v.Number, &v.Name, &v.Market, &v.Vendor, &v.Digital, &v.Latitude, &v.Longitude, &v.Eligible, &v.Recommended, &v.Rank, &v.Cost, &v.Impressions, &v.PreviousAgency, &v.PreviousClient); e != nil {
			break
		}
		v.Current = active[v.ID]
		v.Unused = unused[v.ID] && !v.Current
		v.EntryIDs = append(v.EntryIDs, entries[v.ID]...)
		captured[v.ID] = true
		out.Boards = append(out.Boards, v)
	}
	if e == nil {
		e = rows.Err()
	}
	rows.Close()
	if e != nil {
		return out, e
	}
	if len(out.Boards) > 2000 {
		return out, plannerProblem("Too many map candidates. Narrow the planning run.")
	}
	out.CandidateTotal = len(out.Boards)
	labels := map[int64]models.MediaBoard{}
	if frozen.BaselineVersion == 1 {
		for _, b := range frozen.BaselineBoards {
			labels[b.Board.ID] = b.Board
		}
	} else {
		missing := []planner.Entry{}
		for _, v := range frozen.Current {
			if v.UnitID > 0 && !captured[v.UnitID] {
				missing = append(missing, v)
			}
		}
		if len(missing) > 0 {
			metadata, err := plannerBaselineBoards(ctx, tx, frozen.SourceID, missing, true)
			if err != nil {
				return out, err
			}
			for _, b := range metadata {
				labels[b.Board.ID] = b.Board
			}
			out.Warnings = append(out.Warnings, "Older run: baseline metadata was not captured. Labels/coordinates come from the retained source projection and may contain later native edits; they are context rather than frozen evidence. Create a fresh run to freeze baseline metadata.")
		}
	}
	seen := map[int64]bool{}
	for _, entry := range frozen.Current {
		bid := entry.UnitID
		if bid <= 0 || captured[bid] || seen[bid] {
			continue
		}
		seen[bid] = true
		b := labels[bid]
		number := b.Number
		if number == "" {
			number = strconv.FormatInt(bid, 10)
		}
		out.Boards = append(out.Boards, planner.MapBoard{ID: bid, Number: number, Name: b.Name, Vendor: b.Vendor, Market: b.Market, Digital: b.Digital, Latitude: b.Latitude, Longitude: b.Longitude, Current: active[bid], Unused: unused[bid] && !active[bid], EntryIDs: entries[bid]})
		out.ContextTotal++
	}
	for i := range out.Boards {
		if !planner.MapCoordinates(out.Boards[i]) {
			out.Unmapped++
			out.Boards[i].Latitude = nil
			out.Boards[i].Longitude = nil
		}
	}
	planner.FocusMapAnchors(&out)
	out.Warnings = append(out.Warnings, "Frozen candidates and proposal baseline only. Context rows do not establish vendor availability and cannot be checked from this map. Current response/reference discovery is separate. Boundary exploration remains separate from the captured planning decision.")
	return out, nil
}
