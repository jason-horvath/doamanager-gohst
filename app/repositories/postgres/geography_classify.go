package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"github.com/lib/pq"
	"gohst/app/models"
	"gohst/app/services"
	"strconv"
	"time"
)

func (r *Geography) Classify(ctx context.Context, a models.StaffProfile, campaign int64, b models.GeographyBatch) (models.GeographyBatchResult, error) {
	d := models.GeographyBatchResult{SnapshotID: b.SnapshotID, DatasetID: b.DatasetID, Missing: []string{}, Points: []models.GeographyPointMatch{}}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	tx, e := r.transaction(ctx, a, campaign)
	if e != nil {
		return d, e
	}
	defer tx.Rollback()
	var ready bool
	e = tx.QueryRowContext(ctx, `SELECT data->>'status'='ready' FROM geodata.records WHERE snapshot_id=$1 AND source_table='geo_dataset' AND data->>'id'=$2`, b.SnapshotID, strconv.FormatInt(b.DatasetID, 10)).Scan(&ready)
	if e != nil {
		return d, e
	}
	if !ready {
		return d, services.ErrConflict
	}
	rows, e := tx.QueryContext(ctx, `SELECT requested.code FROM unnest($3::text[])AS requested(code) WHERE NOT EXISTS(SELECT 1 FROM geodata.records r WHERE r.snapshot_id=$1 AND r.dataset_id=$2 AND r.source_table='geo_area' AND r.kind='zip' AND r.valid AND r.code=requested.code) ORDER BY requested.code`, b.SnapshotID, b.DatasetID, pq.Array(b.Codes))
	if e != nil {
		return d, e
	}
	for rows.Next() {
		var code string
		if e = rows.Scan(&code); e != nil {
			rows.Close()
			return d, e
		}
		d.Missing = append(d.Missing, code)
	}
	e = rows.Err()
	rows.Close()
	if e != nil || len(d.Missing) > 0 {
		return d, e
	}
	points, e := json.Marshal(b.Points)
	if e != nil {
		return d, e
	}
	// One set-oriented spatial join, with the partial geography GiST index, for a
	// bounded batch. No per-board HTTP requests or per-board database queries.
	rows, e = tx.QueryContext(ctx, `WITH points AS MATERIALIZED(SELECT ordinal,(value->>'id')::bigint id,ST_SetSRID(ST_MakePoint((value->>'longitude')::double precision,(value->>'latitude')::double precision),4326)::geography point FROM jsonb_array_elements($4::jsonb)WITH ORDINALITY AS x(value,ordinal)),distances AS MATERIALIZED(SELECT p.ordinal,r.code,ST_Covers(r.shape::geography,p.point) inside,ST_Distance(r.shape::geography,p.point) meters FROM points p JOIN geodata.records r ON r.snapshot_id=$1 AND r.dataset_id=$2 AND r.source_table='geo_area' AND r.kind='zip' AND r.valid AND r.code=ANY($3) AND r.shape::geography && _ST_Expand(p.point,$5))SELECT p.id,coalesce(array_agg(d.code ORDER BY d.code)FILTER(WHERE d.inside),'{}'),coalesce(array_agg(d.code ORDER BY d.code)FILTER(WHERE d.code IS NOT NULL AND NOT d.inside),'{}'),min(d.meters)/1609.344 FROM points p LEFT JOIN distances d ON d.ordinal=p.ordinal AND d.meters<=$5 GROUP BY p.ordinal,p.id ORDER BY p.ordinal`, b.SnapshotID, b.DatasetID, pq.Array(b.Codes), string(points), b.BorderMiles*1609.344)
	if e != nil {
		return d, e
	}
	defer rows.Close()
	for rows.Next() {
		var p models.GeographyPointMatch
		var inside, border pq.StringArray
		var distance sql.NullFloat64
		if e = rows.Scan(&p.ID, &inside, &border, &distance); e != nil {
			return d, e
		}
		p.InsideCodes = append([]string{}, inside...)
		p.BorderCodes = append([]string{}, border...)
		p.Class = "outside"
		if distance.Valid {
			p.DistanceMiles = &distance.Float64
			p.Class = "border"
		}
		if len(inside) > 0 {
			p.Class = "inside"
		}
		d.Points = append(d.Points, p)
	}
	return d, rows.Err()
}
