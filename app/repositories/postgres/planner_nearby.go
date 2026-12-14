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

// Match the partial GiST index predicate and expression exactly. Resolve spatial
// membership before wide source/lookup joins; no per-board detail queries.
const plannerNearbyMatches = `WITH nearby AS MATERIALIZED(
 SELECT unit.id,ST_Distance(ST_SetSRID(ST_MakePoint(unit.longitude::double precision,unit.latitude::double precision),4326)::geography,ST_SetSRID(ST_MakePoint($3,$4),4326)::geography)/1609.344 distance
 FROM readmodel.inventory unit JOIN crm.companies vendor ON vendor.id=unit.company_id
 WHERE unit.snapshot_id=$1 AND unit.id<>$2 AND unit.row_status=1 AND unit.status=1
 AND unit.latitude BETWEEN -90 AND 90 AND unit.longitude BETWEEN -180 AND 180 AND NOT(unit.latitude=0 AND unit.longitude=0)
 AND NOT vendor.is_deleted AND vendor.business_status=1 AND vendor.type_id=3
 AND ST_DWithin(ST_SetSRID(ST_MakePoint(unit.longitude::double precision,unit.latitude::double precision),4326)::geography,ST_SetSRID(ST_MakePoint($3,$4),4326)::geography,$5)
),limited AS(SELECT id,distance,count(*)OVER() total FROM nearby ORDER BY distance,id LIMIT $6)`

func (r *Planner) Nearby(ctx context.Context, a models.StaffProfile, c, id int64, q planner.NearbyQuery) (planner.Nearby, error) {
	return r.nearby(ctx, a, c, id, q, false)
}
func (r *Planner) nearby(ctx context.Context, a models.StaffProfile, c, id int64, q planner.NearbyQuery, discoveryAuthorized bool) (planner.Nearby, error) {
	out := planner.Nearby{RunID: id, RadiusMiles: q.RadiusMiles, Limit: q.Limit, Items: []planner.NearbyBoard{}}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	tx, e := beginTrackedTx(ctx, r.db, &sql.TxOptions{Isolation: sql.LevelRepeatableRead}, a, "planner.Nearby")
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
	if job.State != "ready" {
		return out, services.ErrConflict
	}
	var member bool
	e = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM planner.cards WHERE run_id=$1 AND board_id=$2) OR EXISTS(SELECT 1 FROM planner.runs r CROSS JOIN LATERAL jsonb_array_elements(r.payload->'current') entry WHERE r.id=$1 AND(entry->>'unit_id')::bigint=$2)`, id, q.BoardID).Scan(&member)
	if e != nil {
		return out, e
	}
	if !member && !discoveryAuthorized {
		return out, services.ErrNotFound
	}
	var frozen planner.NearbyFrozen
	e = tx.QueryRowContext(ctx, `SELECT (data->>'impressions')::double precision,coalesce(data->>'audience_source','unknown'),eligible FROM planner.cards WHERE run_id=$1 AND board_id=$2`, id, q.BoardID).Scan(&frozen.Impressions, &frozen.AudienceSource, &frozen.Eligible)
	if e != nil && e != sql.ErrNoRows {
		return out, e
	}
	if e == nil {
		frozen.DemographicID = job.Summary.AudienceID
		out.Frozen = &frozen
	}
	e = tx.QueryRowContext(ctx, `SELECT s.id,s.captured_at,clock_timestamp() FROM legacy.current_snapshot cs JOIN legacy.snapshots s ON s.id=cs.snapshot_id`).Scan(&out.SourceID, &out.SourceCapturedAt, &out.ObservedAt)
	if e != nil {
		return out, e
	}
	out.Current.Board, e = readMediaBoard(ctx, tx, q.BoardID)
	if e != nil {
		return out, e
	}
	b := out.Current.Board
	var visible bool
	if e = tx.QueryRowContext(ctx, `SELECT unit.row_status=1 AND NOT v.is_deleted AND v.type_id=3 FROM readmodel.inventory unit JOIN crm.companies v ON v.id=unit.company_id WHERE unit.snapshot_id=$1 AND unit.id=$2`, out.SourceID, q.BoardID).Scan(&visible); e != nil {
		return out, e
	}
	if !visible {
		return out, services.ErrNotFound
	}
	if !planner.Coordinates(planner.Candidate{Board: b}) {
		return out, plannerProblem("The starting board has no usable current inventory coordinates.")
	}
	rows, e := tx.QueryContext(ctx, plannerNearbyMatches+` SELECT `+mediaBoardCols+`,n.distance,n.total`+mediaBoardJoins+` JOIN limited n ON n.id=unit.id WHERE unit.snapshot_id=$1 ORDER BY n.distance,unit.id`, out.SourceID, q.BoardID, *b.Longitude, *b.Latitude, q.RadiusMiles*1609.344, q.Limit)
	if e != nil {
		return out, e
	}
	for rows.Next() {
		var v planner.NearbyBoard
		var raw []byte
		b := &v.Board
		if e = rows.Scan(&b.ID, &b.Number, &b.Name, &b.VendorID, &b.Vendor, &b.MarketID, &b.Market, &b.Format, &b.City, &b.State, &b.ZIP, &b.Active, &b.Latitude, &b.Longitude, &raw, &b.PhotoFee, &v.DistanceMiles, &out.Total); e != nil {
			break
		}
		fillMediaBoard(b, raw)
		out.Items = append(out.Items, v)
	}
	if e == nil {
		e = rows.Err()
	}
	rows.Close()
	if e != nil {
		return out, e
	}
	ids := []int64{q.BoardID}
	for _, v := range out.Items {
		ids = append(ids, v.Board.ID)
	}
	details, e := plannerNearbyDetails(ctx, tx, out.SourceID, ids)
	if e != nil {
		return out, e
	}
	fill := func(b *planner.NearbyBoard) {
		d := details[b.Board.ID]
		b.Tab18Plus = d.Tab18Plus
		b.DailyCirculation = d.DailyCirculation
		b.Facing = d.Facing
		b.Read = d.Read
		b.Impressions, b.AudienceSource = planner.NearbyAudience(b.Tab18Plus, b.DailyCirculation)
	}
	fill(&out.Current)
	for i := range out.Items {
		fill(&out.Items[i])
	}
	out.Statistics = planner.NearbyStats(out.Items)
	out.Truncated = out.Total > len(out.Items)
	out.Fingerprint = planner.Hash([]any{out.RunID, out.SourceID, out.SourceCapturedAt, out.RadiusMiles, out.Limit, out.Total, out.Current, out.Items, out.Frozen})
	return out, nil
}

func plannerNearbyDetails(ctx context.Context, tx *sql.Tx, snapshot int64, ids []int64) (map[int64]planner.NearbyBoard, error) {
	out := map[int64]planner.NearbyBoard{}
	// JSON input is bound data; no dynamic identifiers or N+1 lookup queries.
	bound, _ := json.Marshal(ids)
	rows, e := tx.QueryContext(ctx, `SELECT b.source_id,b.data,coalesce(dl.data->>'content',dh.data->>'content',d.data->>'content',''),coalesce(br.data->>'content',brh.data->>'content','') FROM inventory.effective b LEFT JOIN campaign_pdf.directions d ON d.source_id=nullif(b.data->>'direction','')::bigint LEFT JOIN legacy.records br ON br.snapshot_id=b.snapshot_id AND br.source_table='lu_billboardread' AND br.source_id=nullif(b.data->>'bbRead','')::bigint LEFT JOIN legacy.records dl ON dl.snapshot_id=b.snapshot_id AND dl.source_table='lu_direction' AND dl.source_id=nullif(b.data->>'direction','')::bigint LEFT JOIN image_history.import hi ON true LEFT JOIN image_history.source dh ON dh.snapshot_id=hi.snapshot_id AND dh.source_table='lu_direction' AND dh.source_id=nullif(b.data->>'direction','')::bigint LEFT JOIN image_history.source brh ON brh.snapshot_id=hi.snapshot_id AND brh.source_table='lu_billboardread' AND brh.source_id=nullif(b.data->>'bbRead','')::bigint WHERE b.snapshot_id=$1 AND b.source_table='billboard' AND b.source_id IN(SELECT value::bigint FROM jsonb_array_elements_text($2::jsonb))`, snapshot, string(bound))
	if e != nil {
		return out, e
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var b planner.NearbyBoard
		var raw []byte
		if e = rows.Scan(&id, &raw, &b.Facing, &b.Read); e != nil {
			return out, e
		}
		b.Board.ID = id
		fillMediaBoard(&b.Board, raw)
		v := mediaValues(raw)
		b.Tab18Plus = plannerAudienceNumber(v["tab18Plus"])
		b.DailyCirculation = plannerAudienceNumber(v["dailyEffectiveCirculation"])
		if b.Facing == "" {
			if n, _ := strconv.ParseInt(v["direction"], 10, 64); n > 0 {
				b.Facing = "Unknown direction #" + v["direction"]
			}
		}
		if b.Read == "" {
			if n, _ := strconv.ParseInt(v["bbRead"], 10, 64); n > 0 {
				b.Read = "Unknown read #" + v["bbRead"]
			}
		}
		out[id] = b
	}
	return out, rows.Err()
}
