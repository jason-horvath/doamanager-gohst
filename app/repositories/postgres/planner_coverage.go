package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"github.com/lib/pq"
	"gohst/app/models"
	"gohst/app/planner"
	"gohst/app/services"
	"time"
)

func plannerBaselineBoards(ctx context.Context, tx *sql.Tx, snapshot int64, entries []planner.Entry, historical bool) ([]planner.BaselineBoard, error) {
	out := []planner.BaselineBoard{}
	ids := []int64{}
	seen := map[int64]bool{}
	for _, e := range entries {
		if e.UnitID > 0 && !seen[e.UnitID] {
			ids = append(ids, e.UnitID)
			seen[e.UnitID] = true
		}
	}
	if len(ids) == 0 {
		return out, nil
	}
	rows, e := tx.QueryContext(ctx, `SELECT u.id,coalesce(u.unit_number,''),coalesce(u.name,''),coalesce(u.company_id,0),coalesce(CASE WHEN $3 THEN original.name ELSE v.name END,original.name,''),coalesce(im.market_id,0),coalesce(u.market,''),coalesce(u.media_type,''),coalesce(u.city,''),coalesce(u.state,''),coalesce(u.postal_code,''),coalesce(u.row_status=1 AND u.status=1,false),u.latitude,u.longitude FROM readmodel.inventory u LEFT JOIN crm.companies v ON v.id=u.company_id LEFT JOIN readmodel.companies original ON original.snapshot_id=u.snapshot_id AND original.id=u.company_id LEFT JOIN readmodel.inventory_markets im ON im.snapshot_id=u.snapshot_id AND im.unit_id=u.id WHERE u.snapshot_id=$1 AND u.id=ANY($2) ORDER BY u.id`, snapshot, pq.Array(ids), historical)
	if e != nil {
		return out, e
	}
	defer rows.Close()
	for rows.Next() {
		var b planner.BaselineBoard
		v := &b.Board
		if e = rows.Scan(&v.ID, &v.Number, &v.Name, &v.VendorID, &v.Vendor, &v.MarketID, &v.Market, &v.Format, &v.City, &v.State, &v.ZIP, &v.Active, &v.Latitude, &v.Longitude); e != nil {
			return out, e
		}
		v.Found = true
		out = append(out, b)
	}
	return out, rows.Err()
}
func (r *Planner) Coverage(ctx context.Context, a models.StaffProfile, c, id int64, q planner.CoverageQuery) (planner.PlanImpact, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	empty := planner.PlanImpact{}
	tx, e := beginTrackedTx(ctx, r.db, &sql.TxOptions{Isolation: sql.LevelRepeatableRead}, a, "planner.Coverage")
	if e != nil {
		return empty, e
	}
	defer tx.Rollback()
	if _, e = mediaAccess(ctx, tx, a, c, false); e != nil {
		return empty, e
	}
	job, e := plannerRunSummary(ctx, tx, c, id)
	if e != nil {
		return empty, e
	}
	if job.State != "ready" || !plannerVariantAvailable(job, q.Variant) {
		return empty, services.ErrConflict
	}
	var raw []byte
	var snapshot int64
	var version int
	e = tx.QueryRowContext(ctx, `SELECT jsonb_build_object('entries',(SELECT coalesce(jsonb_agg(jsonb_build_object('id',e->'id','unit_id',e->'unit_id','status',e->'status')),'[]') FROM jsonb_array_elements(payload->'current') e),'boards',coalesce(payload->'baseline_boards','[]')),coalesce((payload->>'source_id')::bigint,0),coalesce((payload->>'baseline_version')::integer,0) FROM planner.runs WHERE id=$1`, id).Scan(&raw, &snapshot, &version)
	if e != nil {
		return empty, e
	}
	var captured struct {
		Entries []planner.Entry         `json:"entries"`
		Boards  []planner.BaselineBoard `json:"boards"`
	}
	if e = json.Unmarshal(raw, &captured); e != nil {
		return empty, e
	}
	if len(captured.Entries) > 2000 || len(captured.Boards) > 2000 {
		return empty, services.ErrConflict
	}
	if version == 0 {
		captured.Boards, e = plannerBaselineBoards(ctx, tx, snapshot, captured.Entries, true)
		if e != nil {
			return empty, e
		}
	}
	selected := job.Summary.Recommended
	if q.Variant == "gemini" {
		selected = job.Summary.Gemini.Summary.Recommended
	}
	revision := int64(0)
	if q.Basis == "review" {
		var ids pq.Int64Array
		e = tx.QueryRowContext(ctx, `SELECT board_ids,revision FROM planner.reviews WHERE run_id=$1 AND actor_id=$2 AND campaign_id=$3`, id, a.ID, c).Scan(&ids, &revision)
		if e != nil && e != sql.ErrNoRows {
			return empty, e
		}
		selected = append([]int64{}, ids...)
	}
	ids := append([]int64{}, selected...)
	for _, entry := range captured.Entries {
		if entry.UnitID > 0 {
			ids = append(ids, entry.UnitID)
		}
	}
	cards := []planner.Candidate{}
	rows, e := tx.QueryContext(ctx, `SELECT data->'board',eligible,coalesce(data->>'reason',''),data->>'total_cost',(data->>'impressions')::double precision FROM planner.cards WHERE run_id=$1 AND board_id=ANY($2) ORDER BY board_id LIMIT 2001`, id, pq.Array(ids))
	if e != nil {
		return empty, e
	}
	for rows.Next() {
		var b planner.Candidate
		var board []byte
		if e = rows.Scan(&board, &b.Eligible, &b.Reason, &b.TotalCost, &b.Impressions); e != nil {
			break
		}
		if e = json.Unmarshal(board, &b.Board); e != nil {
			break
		}
		cards = append(cards, b)
	}
	if e == nil {
		e = rows.Err()
	}
	rows.Close()
	if e != nil {
		return empty, e
	}
	if len(cards) > 2000 {
		return empty, services.ErrConflict
	}
	out := planner.Impact(job, captured.Entries, captured.Boards, cards, selected, q, version > 0)
	out.ReviewRevision = revision
	return out, nil
}
