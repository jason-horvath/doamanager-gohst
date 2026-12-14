package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"github.com/lib/pq"
	"gohst/app/models"
	"gohst/app/planner"
	"gohst/app/services"
	"time"
)

func plannerReviewBoards(ctx context.Context, tx *sql.Tx, id int64, ids []int64, recommended bool) ([]planner.ReviewBoard, error) {
	out := []planner.ReviewBoard{}
	rows, e := tx.QueryContext(ctx, `SELECT board_id,coalesce(data->'board'->>'number',''),coalesce(data->'board'->>'name',''),market_id,coalesce(data->'board'->>'market',''),vendor_id,coalesce(data->'board'->>'vendor',''),data->>'total_cost',(data->>'impressions')::double precision FROM planner.cards WHERE run_id=$1 AND eligible AND (($2::boolean AND recommended) OR (NOT $2::boolean AND board_id=ANY($3))) ORDER BY board_id LIMIT 2001`, id, recommended, pq.Array(ids))
	if e != nil {
		return out, e
	}
	defer rows.Close()
	for rows.Next() {
		var b planner.ReviewBoard
		if e = rows.Scan(&b.ID, &b.Number, &b.Name, &b.MarketID, &b.Market, &b.VendorID, &b.Vendor, &b.Cost, &b.Impressions); e != nil {
			return out, e
		}
		out = append(out, b)
	}
	if len(out) > 2000 {
		return out, plannerProblem("Too many saved review boards. Narrow the planning run.")
	}
	return out, rows.Err()
}
func plannerReview(ctx context.Context, tx *sql.Tx, a models.StaffProfile, job planner.Run) (planner.Review, error) {
	out := planner.Review{RunID: job.ID, Fingerprint: job.Fingerprint, Boards: []planner.ReviewBoard{}, ReadOnly: job.Archived, View: planner.CardQuery{Variant: "primary", Page: 1, State: "all", Sort: "rank"}}
	out.View, _ = planner.NormalizeCardQuery(out.View)
	var ids pq.Int64Array
	var raw []byte
	e := tx.QueryRowContext(ctx, `SELECT revision,board_ids,view,coalesce(updated_at,created_at) FROM planner.reviews WHERE run_id=$1 AND actor_id=$2 AND campaign_id=$3`, job.ID, a.ID, job.CampaignID).Scan(&out.Revision, &ids, &raw, &out.UpdatedAt)
	if e == sql.ErrNoRows {
		return out, nil
	}
	if e != nil {
		return out, e
	}
	if e = json.Unmarshal(raw, &out.View); e != nil {
		return out, e
	}
	out.View, _ = planner.NormalizeCardQuery(out.View)
	out.Boards, e = plannerReviewBoards(ctx, tx, job.ID, ids, false)
	return out, e
}
func (r *Planner) Review(ctx context.Context, a models.StaffProfile, c, id int64) (planner.Review, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	tx, e := beginTrackedTx(ctx, r.db, &sql.TxOptions{Isolation: sql.LevelRepeatableRead}, a, "planner.Review")
	if e != nil {
		return planner.Review{}, e
	}
	defer tx.Rollback()
	if _, e = mediaAccess(ctx, tx, a, c, false); e != nil {
		return planner.Review{}, e
	}
	job, e := plannerRunSummary(ctx, tx, c, id)
	if e != nil {
		return planner.Review{}, e
	}
	if job.State != "ready" {
		return planner.Review{}, services.ErrConflict
	}
	return plannerReview(ctx, tx, a, job)
}
func (r *Planner) SaveReview(ctx context.Context, a models.StaffProfile, c, id int64, input planner.ReviewCommand) (planner.ReviewReceipt, error) {
	out := planner.ReviewReceipt{}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	tx, e := beginTrackedTx(ctx, r.db, nil, a, "planner.SaveReview")
	if e != nil {
		return out, e
	}
	defer tx.Rollback()
	campaign, e := mediaAccess(ctx, tx, a, c, false)
	if e != nil {
		return out, e
	}
	if campaign.RowStatus != 1 {
		return out, services.ErrDeleted
	}
	// Separate locks per actor/run avoid serializing unrelated users' reviews.
	if _, e = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,617230492))`, fmt.Sprintf("planner-review:%d:%d", id, a.ID)); e != nil {
		return out, e
	}
	job, e := plannerRunSummary(ctx, tx, c, id)
	if e != nil {
		return out, e
	}
	hash := planner.Hash(input)
	var previous string
	var raw []byte
	e = tx.QueryRowContext(ctx, `SELECT request_hash,result FROM planner.review_receipts WHERE run_id=$1 AND actor_id=$2 AND request_key=$3`, id, a.ID, input.RequestKey).Scan(&previous, &raw)
	if e == nil {
		if previous != hash {
			return out, services.ErrConflict
		}
		if e = json.Unmarshal(raw, &out); e != nil {
			return out, e
		}
		out.Replayed = true
		return out, tx.Commit()
	}
	if e != sql.ErrNoRows {
		return out, e
	}
	// Hold the parent against concurrent archival until this review commits.
	var state string
	var archived bool
	if e = tx.QueryRowContext(ctx, `SELECT state,is_deleted FROM planner.runs WHERE id=$1 FOR SHARE`, id).Scan(&state, &archived); e != nil {
		return out, e
	}
	if !plannerVariantAvailable(job, input.View.Variant) || state != "ready" || archived || job.Fingerprint != input.Fingerprint {
		return out, services.ErrConflict
	}
	current, e := plannerReview(ctx, tx, a, job)
	if e != nil {
		return out, e
	}
	if current.Revision != input.Revision {
		return out, services.ErrConflict
	}
	boards, e := plannerReviewBoards(ctx, tx, id, input.BoardIDs, false)
	if e != nil {
		return out, e
	}
	if len(boards) != len(input.BoardIDs) {
		return out, plannerProblem("Saved checks must be eligible boards from this frozen run.")
	}
	oldIDs := []int64{}
	for _, b := range current.Boards {
		oldIDs = append(oldIDs, b.ID)
	}
	out.Revision = current.Revision
	if planner.Hash(oldIDs) != planner.Hash(input.BoardIDs) || planner.Hash(current.View) != planner.Hash(input.View) {
		out.Revision++
		view, _ := json.Marshal(input.View)
		_, e = tx.ExecContext(ctx, `INSERT INTO planner.reviews(run_id,actor_id,campaign_id,revision,board_ids,view) VALUES($1,$2,$3,$4,$5,$6) ON CONFLICT(run_id,actor_id) DO UPDATE SET revision=excluded.revision,board_ids=excluded.board_ids,view=excluded.view`, id, a.ID, c, out.Revision, pq.Array(input.BoardIDs), string(view))
		if e != nil {
			return out, e
		}
	}
	raw, e = json.Marshal(out)
	if e != nil {
		return out, e
	}
	if _, e = tx.ExecContext(ctx, `INSERT INTO planner.review_receipts(run_id,actor_id,campaign_id,request_key,request_hash,result) VALUES($1,$2,$3,$4,$5,$6)`, id, a.ID, c, input.RequestKey, hash, string(raw)); e != nil {
		return out, e
	}
	return out, tx.Commit()
}
func (r *Planner) Compare(ctx context.Context, a models.StaffProfile, c, id int64, q planner.ComparisonQuery) (planner.Comparison, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	tx, e := beginTrackedTx(ctx, r.db, &sql.TxOptions{Isolation: sql.LevelRepeatableRead}, a, "planner.Compare")
	if e != nil {
		return planner.Comparison{}, e
	}
	defer tx.Rollback()
	if _, e = mediaAccess(ctx, tx, a, c, false); e != nil {
		return planner.Comparison{}, e
	}
	after, e := plannerRunSummary(ctx, tx, c, id)
	if e != nil {
		return planner.Comparison{}, e
	}
	before, e := plannerRunSummary(ctx, tx, c, q.OtherRun)
	if e != nil {
		return planner.Comparison{}, e
	}
	if after.State != "ready" || before.State != "ready" {
		return planner.Comparison{}, services.ErrConflict
	}
	var left, right []planner.ReviewBoard
	var lr, rr int64
	if q.Basis == "review" {
		l, e := plannerReview(ctx, tx, a, before)
		if e != nil {
			return planner.Comparison{}, e
		}
		v, e := plannerReview(ctx, tx, a, after)
		if e != nil {
			return planner.Comparison{}, e
		}
		left, right, lr, rr = l.Boards, v.Boards, l.Revision, v.Revision
	} else {
		left, e = plannerReviewBoards(ctx, tx, before.ID, []int64{}, true)
		if e != nil {
			return planner.Comparison{}, e
		}
		right, e = plannerReviewBoards(ctx, tx, after.ID, []int64{}, true)
		if e != nil {
			return planner.Comparison{}, e
		}
	}
	out := planner.Compare(before, after, left, right, q)
	out.Before.ReviewRevision = lr
	out.After.ReviewRevision = rr
	return out, nil
}
