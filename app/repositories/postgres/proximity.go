package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"github.com/lib/pq"
	"gohst/app/finance"
	"gohst/app/models"
	"gohst/app/proximity"
	"gohst/app/services"
	"time"
)

type Proximity struct{ db *sql.DB }

func NewProximity(db *sql.DB) *Proximity { return &Proximity{db} }
func proximityReportTx(ctx context.Context, tx *sql.Tx, a models.StaffProfile, c int64, q proximity.Query) (proximity.Report, error) {
	d := proximity.Report{CampaignID: c, Query: q, All: []proximity.Board{}, Rows: []proximity.Board{}}
	campaign, e := mediaAccess(ctx, tx, a, c, false)
	if e != nil {
		return d, e
	}
	d.Campaign = campaign.DisplayName()
	d.Scope, e = targetScopeTx(ctx, tx, campaign, "coverage")
	if e != nil {
		return d, e
	}
	if q.ListID > 0 {
		found := false
		for _, id := range d.Scope.IDs {
			if id == q.ListID {
				found = true
			}
		}
		if !found {
			return d, services.ErrInvalidFilter
		}
		d.Scope.IDs = []int64{q.ListID}
	}
	if len(d.Scope.IDs) > 0 {
		rows, e := tx.QueryContext(ctx, `SELECT list_id,count(*),count(*)FILTER(WHERE geog IS NULL) FROM locations.coverage_points WHERE snapshot_id=$1 AND NOT is_deleted AND list_id=ANY($2) GROUP BY 1`, d.Scope.Snapshot, pq.Array(d.Scope.IDs))
		if e != nil {
			return d, e
		}
		for rows.Next() {
			var id int64
			var total, invalid int
			if e = rows.Scan(&id, &total, &invalid); e != nil {
				break
			}
			d.Scope.Targets += total
			d.Scope.Invalid += invalid
			for i := range d.Scope.Lists {
				if d.Scope.Lists[i].ID == id {
					d.Scope.Lists[i].Active = total
					d.Scope.Lists[i].Invalid = invalid
				}
			}
		}
		if e == nil {
			e = rows.Err()
		}
		rows.Close()
		if e != nil {
			return d, e
		}
	}
	var baseSnapshot int64
	if e = tx.QueryRowContext(ctx, `SELECT snapshot_id FROM legacy.current_snapshot`).Scan(&baseSnapshot); e != nil {
		return d, e
	}
	rows, e := tx.QueryContext(ctx, `WITH cohort AS MATERIALIZED(
 SELECT m.unit_id,min(m.id) entry_id,count(*) entries FROM readmodel.effective_campaign_media m WHERE m.snapshot_id=$3 AND m.campaign_id=$1 AND($2='retained' OR m.status=1 AND m.row_status=1) GROUP BY m.unit_id ORDER BY m.unit_id LIMIT 20001
 ),boards AS MATERIALIZED(
 SELECT m.*,b.data FROM cohort m LEFT JOIN inventory.effective b ON b.snapshot_id=$3 AND b.source_table='billboard' AND b.source_id=m.unit_id
 ) SELECT b.unit_id,b.entry_id,b.entries,coalesce(b.data->>'unitNumber',''),coalesce(v.name,''),coalesce(nullif(mk.short_name,''),mk.name,''),proximity.point(b.data->>'latitude',b.data->>'longitude') IS NOT NULL AND b.data->>'rowStatus'='1',CASE WHEN proximity.point(b.data->>'latitude',b.data->>'longitude') IS NOT NULL THEN(b.data->>'latitude')::double precision END,CASE WHEN proximity.point(b.data->>'latitude',b.data->>'longitude') IS NOT NULL THEN(b.data->>'longitude')::double precision END
 FROM boards b LEFT JOIN crm.companies v ON v.id=nullif(b.data->>'companyId','')::bigint LEFT JOIN readmodel.markets mk ON mk.snapshot_id=$3 AND mk.id=nullif(b.data->>'marketId','')::bigint ORDER BY b.unit_id`, c, q.State, baseSnapshot)
	if e != nil {
		return d, e
	}
	points := []proximity.InputPoint{}
	for rows.Next() {
		b := proximity.Board{}
		var valid sql.NullBool
		if e = rows.Scan(&b.ID, &b.EntryID, &b.Entries, &b.Unit, &b.Vendor, &b.Market, &valid, &b.Latitude, &b.Longitude); e != nil {
			break
		}
		if valid.Valid && valid.Bool {
			points = append(points, proximity.InputPoint{ID: b.ID, Latitude: *b.Latitude, Longitude: *b.Longitude})
		} else {
			b.Status = "coordinates"
		}
		d.All = append(d.All, b)
	}
	if e == nil {
		e = rows.Err()
	}
	rows.Close()
	if e != nil {
		return d, e
	}
	if len(d.All) > 20000 {
		return d, mediaProblem("This proposal exceeds the 20,000-board analysis limit; no boards were omitted")
	}
	matches, e := lookupProximityTx(ctx, tx, "coverage", d.Scope, points, q.Radius, true)
	if e != nil {
		return d, e
	}
	for i := range d.All {
		b := &d.All[i]
		b.Match = matches[b.ID]
		if b.Status == "coordinates" {
			continue
		}
		switch {
		case b.Match.Miles == nil:
			b.Status = "unknown"
		case *b.Match.Miles <= q.Radius:
			b.Status = "within"
		default:
			b.Status = "outside"
		}
	}
	d.Fingerprint = finance.Hash([]any{proximity.Policy, campaign.ID, d.Scope, q.Radius, q.ListID, q.State, d.All})
	if q.Fingerprint != "" && q.Fingerprint != d.Fingerprint {
		return d, services.ErrConflict
	}
	services.FinishProximity(&d)
	return d, nil
}
func (r *Proximity) Report(ctx context.Context, a models.StaffProfile, c int64, q proximity.Query) (proximity.Report, error) {
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	tx, e := beginTrackedTx(ctx, r.db, &sql.TxOptions{Isolation: sql.LevelRepeatableRead}, a, "proximity.Report")
	if e != nil {
		return proximity.Report{}, e
	}
	defer tx.Rollback()
	return proximityReportTx(ctx, tx, a, c, q)
}
func (r *Proximity) Detail(ctx context.Context, a models.StaffProfile, c int64, q proximity.Query) (proximity.Detail, error) {
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	tx, e := beginTrackedTx(ctx, r.db, &sql.TxOptions{Isolation: sql.LevelRepeatableRead}, a, "proximity.Detail")
	if e != nil {
		return proximity.Detail{}, e
	}
	defer tx.Rollback()
	d, e := proximityReportTx(ctx, tx, a, c, q)
	if e != nil {
		return proximity.Detail{}, e
	}
	out := proximity.Detail{BoardID: q.BoardID, Page: q.Page, Radius: q.Radius, Fingerprint: d.Fingerprint, Rows: []proximity.Match{}}
	var board *proximity.Board
	for i := range d.All {
		if d.All[i].ID == q.BoardID {
			board = &d.All[i]
			break
		}
	}
	if board == nil {
		return out, services.ErrNotFound
	}
	if board.Status == "coordinates" || len(d.Scope.IDs) == 0 {
		return out, nil
	}
	rows, e := tx.QueryContext(ctx, `SELECT t.id,t.list_id,t.name,concat_ws(', ',nullif(t.address,''),nullif(t.city,''),nullif(t.state,''),nullif(t.postal,'')),t.number,t.miles,count(*) OVER() FROM unnest($2::bigint[]) list_key CROSS JOIN LATERAL(
 SELECT p.*,ST_Distance(geog,proximity.point($3,$4),false)/1609.344 miles FROM locations.coverage_points p WHERE snapshot_id=$1 AND NOT is_deleted AND p.list_id=list_key AND geog IS NOT NULL AND ST_DWithin(geog,proximity.point($3,$4),$5,false) OFFSET 0
 )t ORDER BY miles,t.id LIMIT 50 OFFSET $6`, d.Scope.Snapshot, pq.Array(d.Scope.IDs), jsonNumber(*board.Latitude), jsonNumber(*board.Longitude), q.Radius*proximity.MetersPerMile, (q.Page-1)*50)
	if e != nil {
		return out, e
	}
	defer rows.Close()
	for rows.Next() {
		m := proximity.Match{ID: board.ID}
		if e = rows.Scan(&m.TargetID, &m.ListID, &m.Name, &m.Address, &m.Number, &m.Miles, &out.Total); e != nil {
			return out, e
		}
		out.Rows = append(out.Rows, m)
	}
	if len(out.Rows) == 0 {
		out.Total = board.Match.InRange
	}
	return out, rows.Err()
}
func jsonNumber(v float64) string { b, _ := json.Marshal(v); return string(b) }
