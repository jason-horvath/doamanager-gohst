package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"github.com/lib/pq"
	"gohst/app/locations"
	"gohst/app/models"
	"gohst/app/services"
)

type Geocoding struct {
	db        *sql.DB
	locations *Locations
}

func NewGeocoding(db *sql.DB) *Geocoding { return &Geocoding{db, NewLocations(db)} }

const geoJobColumns = `to_jsonb(j)-ARRAY['payload','basis','scope_proof','source_snapshot_id','config_fingerprint','run_as','auth_version','lease_token','lease_until']||jsonb_build_object('queries',j.query_count),j.basis,j.scope_proof,j.source_snapshot_id,j.config_fingerprint,coalesce(j.run_as,0),coalesce(j.auth_version,0),coalesce(j.lease_token,'')`

func scanGeoJob(row scanner) (locations.GeoJob, error) {
	var j locations.GeoJob
	var raw []byte
	e := row.Scan(&raw, &j.Basis, &j.Scope, &j.SourceSnapshot, &j.ConfigFingerprint, &j.RunAs, &j.AuthVersion, &j.Token)
	if e == nil {
		e = json.Unmarshal(raw, &j)
	}
	return j, e
}
func geoJob(ctx context.Context, tx *sql.Tx, c, id int64) (locations.GeoJob, error) {
	return scanGeoJob(tx.QueryRowContext(ctx, `SELECT `+geoJobColumns+` FROM locations.geocoding_jobs j WHERE campaign_id=$1 AND id=$2`, c, id))
}
func geocodingUsed(ctx context.Context, tx *sql.Tx) (int, error) {
	var n int
	e := tx.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM locations.geocoding_attempts WHERE created_at>=date_trunc('day',now()AT TIME ZONE'UTC')AT TIME ZONE'UTC')+(SELECT count(*)FROM integration_settings.probes WHERE provider='geocodio'AND started_at>=date_trunc('day',now()AT TIME ZONE'UTC')AT TIME ZONE'UTC')`).Scan(&n)
	return n, e
}
func geoStats(ctx context.Context, tx *sql.Tx, j *locations.GeoJob) error {
	e := tx.QueryRowContext(ctx, `SELECT count(*)FILTER(WHERE state NOT IN('waiting','inflight')),count(*)FILTER(WHERE state='matched'),count(*)FILTER(WHERE state='no_match'),count(*)FILTER(WHERE state='failed'),count(*)FILTER(WHERE state='uncertain') FROM locations.geocoding_queries WHERE job_id=$1`, j.ID).Scan(&j.Processed, &j.Matched, &j.NoMatch, &j.Failed, &j.Uncertain)
	if e != nil {
		return e
	}
	e = tx.QueryRowContext(ctx, `SELECT count(*)FILTER(WHERE state='applied'),count(*)FILTER(WHERE state='skipped') FROM locations.geocoding_items WHERE job_id=$1`, j.ID).Scan(&j.Applied, &j.Skipped)
	return e
}
func (r *Geocoding) Page(ctx context.Context, a models.StaffProfile, c, list, point int64, page int, cfg locations.GeoConfig, selected []int64) (locations.GeoPage, error) {
	out := locations.GeoPage{Config: cfg, PointID: point, SelectedMode: point > 0 || len(selected) > 0, Jobs: []locations.GeoJob{}}
	tx, e := beginTrackedTx(ctx, r.db, &sql.TxOptions{Isolation: sql.LevelRepeatableRead}, a, "geocoding.page")
	if e != nil {
		return out, e
	}
	defer tx.Rollback()
	if _, e = tx.ExecContext(ctx, `SET LOCAL jit=off`); e != nil {
		return out, e
	}
	campaign, e := mediaAccess(ctx, tx, a, c, false)
	if e != nil {
		return out, e
	}
	l, e := locationList(ctx, tx, list)
	if e != nil {
		return out, e
	}
	if !locationReadable(ctx, tx, l, campaign) {
		return out, services.ErrForbidden
	}
	l.Available = locationEligible(l, campaign)
	snapshot, e := locationSnapshot(ctx, tx)
	if e != nil {
		return out, e
	}
	d := locations.Workspace{Campaign: campaign, Selected: &l, SourceSnapshot: snapshot, Points: []locations.Point{}, Query: locations.Query{ListID: list, PointPage: page, PointState: "missing"}}
	ids := selected
	if point > 0 {
		ids = []int64{point}
	}
	limit := 50
	offset := (page - 1) * 50
	if out.SelectedMode {
		limit = 500
		offset = 0
		d.Query.PointPage = 1
	}
	predicate := ` FROM locations.coverage_points p WHERE snapshot_id=$1 AND list_id=$2 AND($3::boolean AND p.id=ANY($4) OR NOT $3::boolean AND NOT p.is_deleted AND p.geog IS NULL)`
	if e = tx.QueryRowContext(ctx, `SELECT count(*)`+predicate, snapshot, list, out.SelectedMode, pq.Array(ids)).Scan(&d.PointTotal); e != nil {
		return out, e
	}
	if out.SelectedMode && d.PointTotal != len(ids) {
		return out, services.ErrNotFound
	}
	rows, e := tx.QueryContext(ctx, `WITH page AS MATERIALIZED(SELECT p.id `+predicate+` ORDER BY p.id LIMIT $5 OFFSET $6)SELECT `+locationPointJSON+` FROM page CROSS JOIN LATERAL(SELECT * FROM locations.coverage_points p WHERE snapshot_id=$1 AND list_id=$2 AND id=page.id OFFSET 0)p ORDER BY p.id`, snapshot, list, out.SelectedMode, pq.Array(ids), limit, offset)
	if e != nil {
		return out, e
	}
	for rows.Next() {
		var raw []byte
		var p locations.Point
		if e = rows.Scan(&raw); e != nil {
			break
		}
		if e = json.Unmarshal(raw, &p); e != nil {
			break
		}
		p.Proof = locations.PointProof(p, snapshot)
		d.Points = append(d.Points, p)
	}
	if e == nil {
		e = rows.Err()
	}
	rows.Close()
	if e != nil {
		return out, e
	}
	out.Workspace = d
	out.UsedToday, e = geocodingUsed(ctx, tx)
	if e != nil {
		return out, e
	}
	rows, e = tx.QueryContext(ctx, `SELECT `+geoJobColumns+` FROM locations.geocoding_jobs j WHERE campaign_id=$1 AND list_id=$2 ORDER BY id DESC LIMIT 30`, c, list)
	if e != nil {
		return out, e
	}
	for rows.Next() {
		j, err := scanGeoJob(rows)
		if err != nil {
			e = err
			break
		}
		out.Jobs = append(out.Jobs, j)
	}
	if e == nil {
		e = rows.Err()
	}
	rows.Close()
	if e != nil {
		return out, e
	}
	return out, tx.Commit()
}

func (r *Geocoding) Job(ctx context.Context, a models.StaffProfile, c, id int64, page int, filter string, cfg locations.GeoConfig) (locations.GeoJob, error) {
	tx, e := beginTrackedTx(ctx, r.db, &sql.TxOptions{Isolation: sql.LevelRepeatableRead}, a, "geocoding.job")
	if e != nil {
		return locations.GeoJob{}, e
	}
	defer tx.Rollback()
	if _, e = tx.ExecContext(ctx, `SET LOCAL jit=off`); e != nil {
		return locations.GeoJob{}, e
	}
	campaign, e := mediaAccess(ctx, tx, a, c, false)
	if e != nil {
		return locations.GeoJob{}, e
	}
	j, e := geoJob(ctx, tx, c, id)
	if e != nil {
		return j, e
	}
	j.List, e = locationList(ctx, tx, j.ListID)
	if e != nil {
		return j, e
	}
	if !locationReadable(ctx, tx, j.List, campaign) {
		return j, services.ErrForbidden
	}
	j.Campaign = campaign
	j.Config = cfg
	j.Page = page
	j.Filter = filter
	j.Items = []locations.GeoItem{}
	j.UsedToday, e = geocodingUsed(ctx, tx)
	if e != nil {
		return j, e
	}
	if e = geoStats(ctx, tx, &j); e != nil {
		return j, e
	}
	if e = tx.QueryRowContext(ctx, `SELECT trim(concat_ws(' ',firstname,lastname)) FROM users WHERE id=$1`, j.CreatedBy).Scan(&j.Actor); e != nil {
		return j, e
	}
	if page == 0 {
		return j, tx.Commit()
	}
	stale := `(p.id IS NULL OR p.is_deleted OR p.revision<>i.source_revision OR $2<>$3)`
	joins := ` FROM locations.geocoding_items i LEFT JOIN locations.geocoding_queries q ON q.id=i.query_id LEFT JOIN locations.coverage_points p ON p.snapshot_id=$2 AND p.list_id=$4 AND p.id=i.point_id WHERE i.job_id=$1 AND($5='all' OR $5='stale' AND ` + stale + ` OR $5 IN('applied','skipped') AND i.state=$5 OR $5='pending' AND i.state='pending' OR $5 IN('matched','no_match','failed','uncertain') AND i.state='pending' AND q.state=$5)`
	snapshot, e := locationSnapshot(ctx, tx)
	if e != nil {
		return j, e
	}
	args := []any{j.ID, snapshot, j.SourceSnapshot, j.ListID, filter}
	if e = tx.QueryRowContext(ctx, `SELECT count(*)`+joins, args...).Scan(&j.ItemTotal); e != nil {
		return j, e
	}
	rows, e := tx.QueryContext(ctx, `WITH page AS MATERIALIZED(SELECT i.id `+joins+` ORDER BY i.id LIMIT 50 OFFSET $6) SELECT i.id,i.point_id,i.revision,i.state,coalesce(q.state,'skipped'),coalesce(nullif(i.message,''),q.message,''),i.payload,i.point_proof,i.source_revision,coalesce(q.geocode_id,0),coalesce(q.attempts,0),coalesce(g.candidates,'[]'),i.chosen,`+stale+`,CASE WHEN p.id IS NOT NULL THEN `+locationPointJSON+` END FROM page JOIN locations.geocoding_items i ON i.id=page.id LEFT JOIN locations.geocoding_queries q ON q.id=i.query_id LEFT JOIN locations.geocodes g ON g.id=q.geocode_id LEFT JOIN LATERAL(SELECT * FROM locations.coverage_points p WHERE p.snapshot_id=$2 AND p.list_id=$4 AND p.id=i.point_id OFFSET 0)p ON true ORDER BY i.id`, append(args, (page-1)*50)...)
	if e != nil {
		return j, e
	}
	for rows.Next() {
		v := locations.GeoItem{Candidates: []locations.Candidate{}}
		var payload, candidates, point []byte
		if e = rows.Scan(&v.ID, &v.PointID, &v.Revision, &v.State, &v.Status, &v.Message, &payload, &v.OriginalProof, &v.SourceRevision, &v.GeocodeID, &v.Attempts, &candidates, &v.Chosen, &v.Stale, &point); e != nil {
			break
		}
		var frozen struct {
			Point   locations.Point      `json:"point"`
			Address locations.GeoAddress `json:"address"`
		}
		if e = json.Unmarshal(payload, &frozen); e != nil {
			break
		}
		v.Point = frozen.Point
		v.Input = frozen.Address
		if e = json.Unmarshal(candidates, &v.Candidates); e != nil {
			break
		}
		if len(point) > 0 {
			var p locations.Point
			if e = json.Unmarshal(point, &p); e != nil {
				break
			}
			v.CurrentProof = locations.PointProof(p, snapshot)
			v.Stale = v.Stale || v.CurrentProof != v.OriginalProof
		}
		j.Items = append(j.Items, v)
	}
	if e == nil {
		e = rows.Err()
	}
	rows.Close()
	if e != nil {
		return j, e
	}
	return j, tx.Commit()
}
func geoAccess(ctx context.Context, tx *sql.Tx, a models.StaffProfile, c int64, cmd locations.GeoCommand) (models.Campaign, locations.List, error) {
	campaign, e := mediaAccess(ctx, tx, a, c, true)
	if e != nil {
		return campaign, locations.List{}, e
	}
	if _, e = tx.ExecContext(ctx, `SELECT set_config('record_audit.campaign_id',$1,true)`, fmt.Sprint(c)); e != nil {
		return campaign, locations.List{}, e
	}
	if e = locationLock(ctx, tx, cmd.ListID); e != nil {
		return campaign, locations.List{}, e
	}
	l, e := locationList(ctx, tx, cmd.ListID)
	if e != nil {
		return campaign, l, e
	}
	if !locationEligible(l, campaign) || !locationReadable(ctx, tx, l, campaign) {
		return campaign, l, services.ErrForbidden
	}
	return campaign, l, nil
}
