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

func (r *Geocoding) Command(ctx context.Context, a models.StaffProfile, c int64, cmd locations.GeoCommand, cfg locations.GeoConfig) (locations.Result, error) {
	out := locations.Result{ListID: cmd.ListID, GeocodingJobID: cmd.JobID}
	tx, e := beginTrackedTx(ctx, r.db, nil, a, "geocoding."+cmd.Action)
	if e != nil {
		return out, e
	}
	defer tx.Rollback()
	campaign, e := mediaAccess(ctx, tx, a, c, cmd.Action != "cancel")
	if e != nil {
		return out, e
	}
	if _, e = tx.ExecContext(ctx, `SELECT set_config('record_audit.campaign_id',$1,true)`, fmt.Sprint(c)); e != nil {
		return out, e
	}
	saved, digest, replay, e := locationReceipt(ctx, tx, a, c, cmd.Receipt())
	if e != nil {
		return out, e
	}
	if replay {
		return saved, tx.Commit()
	}
	if e = locationLock(ctx, tx, cmd.ListID); e != nil {
		return out, e
	}
	l, e := locationList(ctx, tx, cmd.ListID)
	if e != nil {
		return out, e
	}
	if cmd.Action != "cancel" {
		if !locationEligible(l, campaign) || !locationReadable(ctx, tx, l, campaign) {
			return out, services.ErrForbidden
		}
		if l.Deleted {
			return out, services.ErrDeleted
		}
		if cmd.Proof == "" || cmd.Proof != l.Proof {
			return out, services.ErrConflict
		}
	}
	if cmd.Action == "prepare" {
		out, e = geoPrepare(ctx, tx, a, c, l, cmd)
		if e != nil {
			return out, e
		}
		return locationFinish(ctx, tx, a, cmd.Receipt(), digest, out)
	}
	if cmd.JobID <= 0 {
		return out, services.ErrNotFound
	}
	var locked int64
	if e = tx.QueryRowContext(ctx, `SELECT id FROM locations.geocoding_jobs WHERE campaign_id=$1 AND id=$2 FOR UPDATE`, c, cmd.JobID).Scan(&locked); e != nil {
		return out, e
	}
	j, e := geoJob(ctx, tx, c, cmd.JobID)
	if e != nil {
		return out, e
	}
	if j.ListID != l.ID {
		return out, services.ErrNotFound
	}
	if cmd.Action != "cancel" && j.Revision != cmd.Revision {
		return out, services.ErrConflict
	}
	switch cmd.Action {
	case "start", "retry":
		if !cfg.Ready {
			return out, mediaProblem("Configure the Geocodio server key in Integration Settings")
		}
		if cmd.Action == "start" && j.State != "draft" || cmd.Action == "retry" && !oneOfLocation(j.State, "review", "paused") {
			return out, mediaProblem("This batch cannot be started in its current state")
		}
		if cmd.Action == "start" && j.Basis != l.Proof {
			return out, mediaProblem("This list changed since preparation. Prepare a fresh coordinate batch")
		}
		if cmd.Action == "retry" {
			snapshot, err := locationSnapshot(ctx, tx)
			if err != nil {
				return out, err
			}
			if j.Scope != locations.GeoScope(l, snapshot) {
				return out, services.ErrConflict
			}
			var stale bool
			err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM locations.geocoding_items i JOIN locations.geocoding_queries q ON q.id=i.query_id LEFT JOIN locations.coverage_points p ON p.snapshot_id=$2 AND p.list_id=$3 AND p.id=i.point_id WHERE i.job_id=$1 AND i.state='pending' AND q.state IN('waiting','failed','uncertain') AND(p.id IS NULL OR p.is_deleted OR p.revision<>i.source_revision))`, j.ID, snapshot, l.ID).Scan(&stale)
			if err != nil {
				return out, err
			}
			if stale {
				return out, mediaProblem("An unresolved address changed. Prepare a fresh batch")
			}
		}
		if j.Eligible == 0 {
			return out, mediaProblem("No eligible addresses are available in this draft")
		}
		if cmd.Action == "retry" && !cmd.RetryAck {
			return out, mediaProblem("Confirm additional lookup units and possible repeats before retrying failed or uncertain requests")
		}
		var retryReady bool
		if e = tx.QueryRowContext(ctx, `SELECT retry_after IS NULL OR retry_after<=clock_timestamp() FROM locations.geocoding_jobs WHERE id=$1`, j.ID).Scan(&retryReady); e != nil {
			return out, e
		}
		if !retryReady {
			return out, mediaProblem("Wait for the provider retry time before resuming this batch")
		}
		if _, e = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(617230650)`); e != nil {
			return out, e
		}
		used, err := geocodingUsed(ctx, tx)
		if err != nil {
			return out, err
		}
		if used >= cfg.DailyLimit {
			return out, mediaProblem("Daily UTC lookup reservation limit reached. Change the limit in Integration Settings or resume tomorrow")
		}
		if cmd.Action == "retry" {
			_, e = tx.ExecContext(ctx, `UPDATE locations.geocoding_queries SET state='waiting',message='',geocode_id=NULL WHERE job_id=$1 AND state IN('failed','uncertain')`, j.ID)
			if e != nil {
				return out, e
			}
		}
		var waiting int
		if e = tx.QueryRowContext(ctx, `SELECT count(*) FROM locations.geocoding_queries WHERE job_id=$1 AND state='waiting'`, j.ID).Scan(&waiting); e != nil {
			return out, e
		}
		if waiting == 0 {
			return out, mediaProblem("No waiting or failed/uncertain queries remain to run")
		}
		_, e = tx.ExecContext(ctx, `UPDATE locations.geocoding_jobs SET state='queued',message='',config_fingerprint=$2,run_as=$3,auth_version=$4,lease_token=NULL,lease_until=NULL,retry_after=NULL,basis=$5 WHERE id=$1`, j.ID, cfg.Fingerprint, a.ID, a.AuthVersion, l.Proof)
		out.Message = "Coordinate batch queued; results require explicit review before application"
	case "cancel":
		if j.State == "cancelled" {
			out.Message = "Batch is already cancelled"
			break
		}
		_, e = tx.ExecContext(ctx, `UPDATE locations.geocoding_jobs SET state='cancelled',message='Cancelled by staff. An in-flight request may already have reached the provider.' WHERE id=$1`, j.ID)
		if e != nil {
			return out, e
		}
		_, e = tx.ExecContext(ctx, `UPDATE locations.geocoding_queries SET state='skipped',message='Cancelled before dispatch' WHERE job_id=$1 AND state='waiting'`, j.ID)
		out.Message = "Batch cancelled; no further requests or coordinate application will occur"
	case "apply", "skip":
		out, e = geoApply(ctx, tx, a, c, l, j, cmd)
	default:
		return out, services.ErrInvalidFilter
	}
	if e != nil {
		return out, e
	}
	return locationFinish(ctx, tx, a, cmd.Receipt(), digest, out)
}

type geoDraftRow struct {
	PointID  int64                `json:"point_id"`
	QueryKey string               `json:"query_key"`
	Address  locations.GeoAddress `json:"address"`
	Point    locations.Point      `json:"point"`
	Proof    string               `json:"point_proof"`
	Revision int64                `json:"source_revision"`
	Issue    string               `json:"issue"`
}

func geoPrepare(ctx context.Context, tx *sql.Tx, a models.StaffProfile, c int64, l locations.List, cmd locations.GeoCommand) (locations.Result, error) {
	out := locations.Result{ListID: l.ID}
	if !oneOfLocation(cmd.Mode, "missing", "selected") || !oneOfLocation(cmd.Country, "US", "CA") {
		return out, services.ErrInvalidFilter
	}
	snapshot, e := locationSnapshot(ctx, tx)
	if e != nil {
		return out, e
	}
	ids := []int64{}
	proofs := map[int64]string{}
	if cmd.Mode == "selected" {
		if len(cmd.Selection) == 0 || len(cmd.Selection) > 500 {
			return out, mediaProblem("Choose 1–500 explicit locations")
		}
		for _, p := range cmd.Selection {
			if p.ID <= 0 || proofs[p.ID] != "" {
				return out, services.ErrInvalidFilter
			}
			ids = append(ids, p.ID)
			proofs[p.ID] = p.Proof
		}
	}
	rows, e := tx.QueryContext(ctx, `SELECT `+locationPointJSON+` FROM locations.coverage_points p WHERE snapshot_id=$1 AND list_id=$2 AND($3='missing' AND NOT p.is_deleted AND p.geog IS NULL OR $3='selected' AND p.id=ANY($4)) ORDER BY p.id LIMIT 25001`, snapshot, l.ID, cmd.Mode, pq.Array(ids))
	if e != nil {
		return out, e
	}
	captured := []geoDraftRow{}
	queries := map[string]bool{}
	eligible := 0
	for rows.Next() {
		var raw []byte
		var p locations.Point
		if e = rows.Scan(&raw); e != nil {
			break
		}
		if e = json.Unmarshal(raw, &p); e != nil {
			break
		}
		proof := locations.PointProof(p, snapshot)
		if cmd.Mode == "selected" && proofs[p.ID] != proof {
			e = services.ErrConflict
			break
		}
		addr, issue := locations.AddressFor(p, cmd.Country)
		if p.Deleted {
			issue = "Location is archived"
		} else if p.Latitude != nil && !cmd.ReplaceAck {
			issue = "Existing coordinates retained; replacement was not requested"
		}
		v := geoDraftRow{PointID: p.ID, Address: addr, Point: p, Proof: proof, Revision: p.Revision, Issue: issue}
		if issue == "" {
			v.QueryKey = addr.Key()
			queries[v.QueryKey] = true
			eligible++
		}
		captured = append(captured, v)
	}
	if e == nil {
		e = rows.Err()
	}
	rows.Close()
	if e != nil {
		return out, e
	}
	if cmd.Mode == "selected" && len(captured) != len(ids) {
		return out, services.ErrNotFound
	}
	if len(captured) > locations.MaxGeocodingPoints {
		return out, mediaProblem("This scope exceeds 25,000 points; select a smaller batch. No points were silently omitted")
	}
	if len(captured) == 0 {
		return out, mediaProblem("No locations match this coordinate request scope")
	}
	e = tx.QueryRowContext(ctx, `INSERT INTO locations.geocoding_jobs(campaign_id,list_id,mode,country,source_snapshot_id,basis,scope_proof,payload,total,eligible,query_count)VALUES($1,$2,$3,$4,$5,$6,$7,$8::jsonb,$9,$10,$11)RETURNING id`, c, l.ID, cmd.Mode, cmd.Country, snapshot, l.Proof, locations.GeoScope(l, snapshot), string(locations.JSON(map[string]any{"replace_ack": cmd.ReplaceAck, "list_title": l.Title, "policy": locations.GeocodingPolicy})), len(captured), eligible, len(queries)).Scan(&out.GeocodingJobID)
	if e != nil {
		return out, e
	}
	raw := string(locations.JSON(captured))
	_, e = tx.ExecContext(ctx, `INSERT INTO locations.geocoding_queries(job_id,query_key,payload)SELECT $2,query_key,address FROM(SELECT DISTINCT ON(query_key) query_key,address FROM jsonb_to_recordset($1::jsonb)x(query_key text,address jsonb,issue text,point_id bigint) WHERE issue='' ORDER BY query_key,point_id)q`, raw, out.GeocodingJobID)
	if e != nil {
		return out, e
	}
	_, e = tx.ExecContext(ctx, `INSERT INTO locations.geocoding_items(job_id,point_id,query_id,payload,point_proof,source_revision,state,message)SELECT $2,x.point_id,q.id,jsonb_build_object('point',x.point,'address',x.address),x.point_proof,x.source_revision,CASE WHEN x.issue='' THEN 'pending' ELSE 'skipped' END,x.issue FROM jsonb_to_recordset($1::jsonb)x(point_id bigint,query_key text,point jsonb,address jsonb,point_proof text,source_revision bigint,issue text) LEFT JOIN locations.geocoding_queries q ON q.job_id=$2 AND q.query_key=x.query_key`, raw, out.GeocodingJobID)
	out.Message = fmt.Sprintf("Prepared %d points, %d eligible addresses and %d distinct lookup units. No provider request has been sent", len(captured), eligible, len(queries))
	return out, e
}
func geoApply(ctx context.Context, tx *sql.Tx, a models.StaffProfile, c int64, l locations.List, j locations.GeoJob, cmd locations.GeoCommand) (locations.Result, error) {
	out := locations.Result{ListID: l.ID, GeocodingJobID: j.ID}
	if !oneOfLocation(j.State, "review", "paused") {
		return out, mediaProblem("Wait for the batch to finish or pause before reviewing coordinates")
	}
	snapshot, e := locationSnapshot(ctx, tx)
	if e != nil {
		return out, e
	}
	if j.Scope != locations.GeoScope(l, snapshot) {
		return out, mediaProblem("Source or list ownership changed. Prepare a fresh coordinate batch")
	}
	if len(cmd.Choices) == 0 || len(cmd.Choices) > 100 {
		return out, mediaProblem("Select 1–100 review items")
	}
	if cmd.Action == "apply" && l.Scope == "shared" && !cmd.SharedAck {
		return out, mediaProblem("Confirm this coordinate change affects the shared library and every campaign using it")
	}
	itemIDs := []int64{}
	choices := map[int64]locations.GeoChoice{}
	for _, v := range cmd.Choices {
		if _, ok := choices[v.ItemID]; ok {
			return out, services.ErrInvalidFilter
		}
		itemIDs = append(itemIDs, v.ItemID)
		choices[v.ItemID] = v
	}
	rows, e := tx.QueryContext(ctx, `SELECT i.id,i.point_id,i.revision,i.state,i.point_proof,coalesce(q.state,''),coalesce(q.geocode_id,0),coalesce(g.candidates,'[]'),i.payload FROM locations.geocoding_items i LEFT JOIN locations.geocoding_queries q ON q.id=i.query_id LEFT JOIN locations.geocodes g ON g.id=q.geocode_id WHERE i.job_id=$1 AND i.id=ANY($2) ORDER BY i.id FOR UPDATE OF i`, j.ID, pq.Array(itemIDs))
	if e != nil {
		return out, e
	}
	type selected struct {
		ID, PointID, Revision, GeocodeID int64
		State, Proof, Status             string
		Candidates                       []locations.Candidate
		Address                          locations.GeoAddress
	}
	items := []selected{}
	for rows.Next() {
		var v selected
		var candidates, payload []byte
		if e = rows.Scan(&v.ID, &v.PointID, &v.Revision, &v.State, &v.Proof, &v.Status, &v.GeocodeID, &candidates, &payload); e != nil {
			break
		}
		if e = json.Unmarshal(candidates, &v.Candidates); e != nil {
			break
		}
		var input struct {
			Address locations.GeoAddress `json:"address"`
		}
		if e = json.Unmarshal(payload, &input); e != nil {
			break
		}
		v.Address = input.Address
		items = append(items, v)
	}
	if e == nil {
		e = rows.Err()
	}
	rows.Close()
	if e != nil {
		return out, e
	}
	if len(items) != len(choices) {
		return out, services.ErrNotFound
	}
	pointIDs := []int64{}
	for _, v := range items {
		ch := choices[v.ID]
		if v.Revision != ch.Revision || v.State != "pending" {
			return out, services.ErrConflict
		}
		pointIDs = append(pointIDs, v.PointID)
	}
	if cmd.Action == "skip" {
		_, e = tx.ExecContext(ctx, `UPDATE locations.geocoding_items SET state='skipped',reason=$2,message='Skipped during staff review' WHERE job_id=$1 AND id=ANY($3)`, j.ID, cmd.Reason, pq.Array(itemIDs))
		out.Message = "Selected review items skipped; current coordinates were retained"
		return out, e
	}
	current := map[int64]locations.Point{}
	points, e := tx.QueryContext(ctx, `SELECT `+locationPointJSON+` FROM locations.coverage_points p WHERE snapshot_id=$1 AND list_id=$2 AND id=ANY($3)`, snapshot, l.ID, pq.Array(pointIDs))
	if e != nil {
		return out, e
	}
	for points.Next() {
		var raw []byte
		var p locations.Point
		if e = points.Scan(&raw); e != nil {
			break
		}
		if e = json.Unmarshal(raw, &p); e != nil {
			break
		}
		current[p.ID] = p
	}
	if e == nil {
		e = points.Err()
	}
	points.Close()
	if e != nil {
		return out, e
	}
	updates := []map[string]any{}
	for _, v := range items {
		ch := choices[v.ID]
		p, ok := current[v.PointID]
		if !ok || p.Deleted || v.Proof != locations.PointProof(p, snapshot) || ch.PointProof != v.Proof {
			return out, mediaProblem("A selected location changed since the lookup. No coordinates were applied")
		}
		if v.Status != "matched" || v.GeocodeID == 0 || ch.GeocodeID != v.GeocodeID || ch.Candidate == nil || *ch.Candidate < 0 || *ch.Candidate >= len(v.Candidates) {
			return out, mediaProblem("Choose a retained candidate from the selected lookup result")
		}
		candidate := v.Candidates[*ch.Candidate]
		if locations.GeoResultIssue(candidate, v.Address.Country) != "" {
			return out, mediaProblem("The retained candidate is invalid for this address")
		}
		if candidate.Partial && !cmd.ApproximateAck {
			return out, mediaProblem("Explicitly acknowledge the approximate/interpolated candidates you selected")
		}
		if p.Latitude != nil && !cmd.ReplaceAck {
			return out, mediaProblem("Explicitly confirm replacing existing coordinates")
		}
		p.Latitude = &candidate.Latitude
		p.Longitude = &candidate.Longitude
		key := p.Identity
		updates = append(updates, map[string]any{"id": p.ID, "latitude": candidate.Latitude, "longitude": candidate.Longitude, "identity_key": key, "geocode_id": v.GeocodeID, "item_id": v.ID, "candidate": *ch.Candidate})
	}
	if e = locationPromote(ctx, tx, a, l.ID); e != nil {
		return out, e
	}
	if e = locationPromotePoints(ctx, tx, a, l.ID, pointIDs); e != nil {
		return out, e
	}
	raw := string(locations.JSON(updates))
	_, e = tx.ExecContext(ctx, `UPDATE locations.points p SET latitude=x.latitude,longitude=x.longitude,identity_key=x.identity_key,geocode_id=x.geocode_id,coordinate_origin='geocodio' FROM jsonb_to_recordset($1::jsonb)x(id bigint,latitude double precision,longitude double precision,identity_key text,geocode_id bigint) WHERE p.id=x.id AND p.list_id=$2`, raw, l.ID)
	if e != nil {
		return out, e
	}
	_, e = tx.ExecContext(ctx, `UPDATE locations.geocoding_items i SET state='applied',chosen=x.candidate,geocode_id=x.geocode_id,reason=$2 FROM jsonb_to_recordset($1::jsonb)x(item_id bigint,candidate integer,geocode_id bigint) WHERE i.id=x.item_id`, raw, cmd.Reason)
	if e != nil {
		return out, e
	}
	_, e = tx.ExecContext(ctx, `UPDATE locations.lists SET points_version=points_version+1 WHERE id=$1`, l.ID)
	out.Changed = len(updates)
	out.Message = fmt.Sprintf("Applied %d reviewed coordinate matches with per-record user history", len(updates))
	return out, e
}
