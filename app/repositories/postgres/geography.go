package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"github.com/lib/pq"
	"gohst/app/models"
	"gohst/app/services"
	"strconv"
	"time"
)

type Geography struct{ db *sql.DB }

func NewGeography(db *sql.DB) *Geography { return &Geography{db} }
func (r *Geography) transaction(ctx context.Context, a models.StaffProfile, campaign int64) (*sql.Tx, error) {
	tx, e := beginTrackedTx(ctx, r.db, &sql.TxOptions{Isolation: sql.LevelRepeatableRead}, a, "geography.read")
	if e != nil {
		return nil, e
	}
	if e = libraryAccess(ctx, tx, a); e == nil {
		_, e = flightCampaign(ctx, tx, campaign, false)
	}
	if e != nil {
		tx.Rollback()
		return nil, e
	}
	return tx, nil
}
func (r *Geography) Status(ctx context.Context, a models.StaffProfile, campaign int64) (models.GeographyStatus, error) {
	d := models.GeographyStatus{Versions: []models.GeographyVersion{}}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	tx, e := r.transaction(ctx, a, campaign)
	if e != nil {
		return d, e
	}
	defer tx.Rollback()
	e = tx.QueryRowContext(ctx, `SELECT p.snapshot_id,s.captured_at,coalesce(p.dataset_id,0) FROM geodata.publication p JOIN geodata.snapshots s ON s.id=p.snapshot_id WHERE p.id`).Scan(&d.SnapshotID, &d.CapturedAt, &d.DatasetID)
	if e == sql.ErrNoRows {
		return d, nil
	}
	if e != nil {
		return d, e
	}
	rows, e := tx.QueryContext(ctx, `SELECT (d.data->>'id')::bigint,d.data->>'dataset_key',d.data->>'status',coalesce(d.data->'source_json'->>'label','Geography version '||(d.data->>'id')),coalesce(d.data->'source_json'->>'vintage','Unknown source vintage'),coalesce(d.data->'source_json'->>'provenance',''),coalesce(c.counts,'{}'),(SELECT count(*) FROM geodata.records i WHERE i.snapshot_id=d.snapshot_id AND i.source_table='geo_import_issue' AND i.dataset_id=(d.data->>'id')::bigint) FROM geodata.records d LEFT JOIN LATERAL(SELECT jsonb_object_agg(kind,n) counts FROM(SELECT kind,count(*) n FROM geodata.records a WHERE a.snapshot_id=d.snapshot_id AND a.source_table='geo_area' AND a.dataset_id=(d.data->>'id')::bigint GROUP BY kind)x)c ON true WHERE d.snapshot_id=$1 AND d.source_table='geo_dataset' ORDER BY 1`, d.SnapshotID)
	if e != nil {
		return d, e
	}
	defer rows.Close()
	for rows.Next() {
		var v models.GeographyVersion
		var counts []byte
		if e = rows.Scan(&v.ID, &v.Key, &v.Status, &v.Label, &v.Vintage, &v.Provenance, &counts, &v.Issues); e != nil {
			return d, e
		}
		if e = json.Unmarshal(counts, &v.Counts); e != nil {
			return d, e
		}
		d.Versions = append(d.Versions, v)
	}
	return d, rows.Err()
}
func (r *Geography) Query(ctx context.Context, a models.StaffProfile, campaign int64, q models.GeographyQuery) (models.GeographyResult, error) {
	d := models.GeographyResult{Type: "FeatureCollection", SnapshotID: q.SnapshotID, DatasetID: q.DatasetID, Mode: q.Mode, Features: []models.GeographyFeature{}, Areas: []models.GeographyProperties{}, Missing: []string{}, Issues: []models.GeographyIssue{}, Memberships: []models.GeographyMembership{}, Facts: []models.GeographyFact{}}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	tx, e := r.transaction(ctx, a, campaign)
	if e != nil {
		return d, e
	}
	defer tx.Rollback()
	var ready bool
	e = tx.QueryRowContext(ctx, `SELECT data->>'status'='ready' FROM geodata.records WHERE snapshot_id=$1 AND source_table='geo_dataset' AND data->>'id'=$2`, q.SnapshotID, strconv.FormatInt(q.DatasetID, 10)).Scan(&ready)
	if e != nil {
		return d, e
	}
	if !ready {
		return d, services.ErrConflict
	}
	if len(q.Codes) > 0 && q.Mode != "facts" && q.Mode != "issues" {
		rows, err := tx.QueryContext(ctx, `SELECT c FROM unnest($4::text[])c WHERE NOT EXISTS(SELECT 1 FROM geodata.records r WHERE r.snapshot_id=$1 AND r.dataset_id=$2 AND r.source_table='geo_area' AND r.kind=$3 AND r.code=c AND r.valid) ORDER BY c`, q.SnapshotID, q.DatasetID, q.Kind, pq.Array(q.Codes))
		if err != nil {
			return d, err
		}
		for rows.Next() {
			var c string
			if err = rows.Scan(&c); err != nil {
				rows.Close()
				return d, err
			}
			d.Missing = append(d.Missing, c)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return d, err
		}
		// Never return a partial target region that looks like a complete selection.
		if len(d.Missing) > 0 {
			return d, nil
		}
	}
	switch q.Mode {
	case "catalog":
		return geographyCatalog(ctx, tx, q, d)
	case "issues":
		return geographyIssues(ctx, tx, q, d)
	case "facts":
		return geographyFacts(ctx, tx, q, d)
	case "memberships":
		return geographyMemberships(ctx, tx, q, d)
	case "classify":
		var inside pq.StringArray
		v := models.GeographyClassification{InsideCodes: []string{}}
		e = tx.QueryRowContext(ctx, `WITH p AS(SELECT ST_SetSRID(ST_MakePoint($4,$5),4326) shape), targets AS(SELECT r.code,ST_Covers(r.shape::geography,p.shape::geography) inside,ST_Distance(r.shape::geography,p.shape::geography)/1609.344 miles FROM geodata.records r CROSS JOIN p WHERE r.snapshot_id=$1 AND r.dataset_id=$2 AND r.source_table='geo_area' AND r.kind='zip' AND r.valid AND r.code=ANY($3)) SELECT coalesce(array_agg(code ORDER BY code)FILTER(WHERE inside),'{}'),min(miles) FROM targets`, q.SnapshotID, q.DatasetID, pq.Array(q.Codes), *q.Longitude, *q.Latitude).Scan(&inside, &v.DistanceMiles)
		if e != nil {
			return d, e
		}
		v.InsideCodes = append(v.InsideCodes, inside...)
		v.Class = "outside"
		if len(inside) > 0 {
			v.Class = "inside"
		} else if v.DistanceMiles <= q.BorderMiles {
			v.Class = "border"
		}
		d.Classification = &v
		d.Matched = 1
		d.Shown = 1
		return d, nil
	case "union":
		var geometry []byte
		// Compute the exact union first. Simplification is a separate display projection.
		e = tx.QueryRowContext(ctx, `SELECT ST_AsGeoJSON(ST_SimplifyPreserveTopology(ST_UnaryUnion(ST_Collect(shape)),0.001),6)::jsonb FROM geodata.records WHERE snapshot_id=$1 AND dataset_id=$2 AND source_table='geo_area' AND kind='zip' AND valid AND code=ANY($3)`, q.SnapshotID, q.DatasetID, pq.Array(q.Codes)).Scan(&geometry)
		if e != nil {
			return d, e
		}
		if len(geometry) > 6<<20 {
			return d, &services.ValidationError{Fields: map[string]string{"codes": "The combined boundary is too large. Select fewer ZIPs."}}
		}
		d.Features = append(d.Features, models.GeographyFeature{Type: "Feature", Geometry: geometry, Properties: models.GeographyProperties{Kind: "zip_union", Code: "selected", Name: "Combined selected ZIPs"}})
		d.Matched = 1
		d.Shown = 1
		return d, nil
	}
	args := []any{q.SnapshotID, q.DatasetID}
	bind := func(v any) string { args = append(args, v); return fmt.Sprintf("$%d", len(args)) }
	base := `r.snapshot_id=$1 AND r.dataset_id=$2 AND r.source_table='geo_area' AND r.valid AND r.kind=` + bind(q.Kind)
	matched := `SELECT r.area_id,r.code,NULL::double precision miles,NULL::text[] target_codes FROM geodata.records r WHERE ` + base
	if q.Mode == "neighbors" {
		codes, meters := bind(pq.Array(q.Codes)), bind(q.BorderMiles*1609.344)
		// Use exactly the same conservative GiST expansion as PostGIS's
		// ST_DWithin plan, then materialize the cached exact spheroidal distance.
		// Its uncached DWithin recheck took 4.2 s for ZIP 88011; the same indexed
		// candidate set with ST_Distance's tree cache takes about 37 ms.
		// _ST_Expand is an adapter-level PostGIS dependency, covered by source
		// reconciliation and index-plan verification on extension upgrades.
		matched = `WITH targets AS MATERIALIZED(SELECT code,shape::geography g FROM geodata.records WHERE snapshot_id=$1 AND dataset_id=$2 AND source_table='geo_area' AND kind='zip' AND valid AND code=ANY(` + codes + `)),distances AS MATERIALIZED(SELECT r.area_id,r.code,t.code target_code,ST_Distance(r.shape::geography,t.g) meters FROM targets t JOIN geodata.records r ON r.shape::geography && _ST_Expand(t.g,` + meters + `) WHERE ` + base + ` AND NOT(r.code=ANY(` + codes + `)))SELECT area_id,code,min(meters)/1609.344 miles,array_agg(DISTINCT target_code ORDER BY target_code) target_codes FROM distances WHERE meters<=` + meters + ` GROUP BY area_id,code`
	} else if len(q.Codes) > 0 {
		matched += ` AND r.code=ANY(` + bind(pq.Array(q.Codes)) + `)`
	} else {
		b := q.Bounds
		west, south, east, north := bind(b.West), bind(b.South), bind(b.East), bind(b.North)
		bounds := `r.shape && ST_MakeEnvelope(` + west + `,` + south + `,` + east + `,` + north + `,4326)`
		if b.West > b.East {
			bounds = `(r.shape && ST_MakeEnvelope(` + west + `,` + south + `,180,` + north + `,4326) OR r.shape && ST_MakeEnvelope(-180,` + south + `,` + east + `,` + north + `,4326))`
		}
		// Context follows the source bounding-box semantics. Full-resolution
		// intersection is reserved for targeting; panning must not decode a GB of polygons.
		matched += ` AND (` + bounds + `)`
	}
	offset := bind(q.Offset)
	rows, e := tx.QueryContext(ctx, `WITH matched AS MATERIALIZED(`+matched+`), page AS(SELECT * FROM matched ORDER BY miles NULLS FIRST,code LIMIT 200 OFFSET `+offset+`) SELECT(SELECT count(*) FROM matched),r.code,r.area_name,r.market_key,r.data->'display_json',p.miles,p.target_codes FROM(SELECT 1)x LEFT JOIN page p ON true LEFT JOIN geodata.records r ON r.snapshot_id=$1 AND r.source_table='geo_area' AND r.area_id=p.area_id ORDER BY p.miles NULLS FIRST,p.code`, args...)
	if e != nil {
		return d, e
	}
	defer rows.Close()
	size := 0
	for rows.Next() {
		var code, name, market sql.NullString
		var geometry []byte
		var distance sql.NullFloat64
		var targetCodes pq.StringArray
		if e = rows.Scan(&d.Matched, &code, &name, &market, &geometry, &distance, &targetCodes); e != nil {
			return d, e
		}
		if !code.Valid {
			continue
		}
		if size+len(geometry) > 6<<20 {
			break
		}
		size += len(geometry)
		f := models.GeographyFeature{Type: "Feature", Geometry: geometry, Properties: models.GeographyProperties{Kind: q.Kind, Code: code.String, Name: name.String, MarketKey: market.String, TargetCodes: targetCodes}}
		if distance.Valid {
			f.Properties.DistanceMiles = &distance.Float64
		}
		d.Features = append(d.Features, f)
	}
	if e = rows.Err(); e != nil {
		return d, e
	}
	d.Shown = len(d.Features)
	geographyPage(&d, q.Offset)
	return d, nil
}
func geographyPage(d *models.GeographyResult, offset int) {
	d.Limited = offset+d.Shown < d.Matched
	if d.Limited && d.Shown > 0 {
		next := offset + d.Shown
		d.NextOffset = &next
	}
}
func geographyIssues(ctx context.Context, tx *sql.Tx, q models.GeographyQuery, d models.GeographyResult) (models.GeographyResult, error) {
	rows, e := tx.QueryContext(ctx, `WITH matched AS MATERIALIZED(SELECT kind,code,data->>'message' message FROM geodata.records WHERE snapshot_id=$1 AND dataset_id=$2 AND source_table='geo_import_issue'),page AS(SELECT * FROM matched ORDER BY kind,code LIMIT 200 OFFSET $3)SELECT(SELECT count(*) FROM matched),p.kind,p.code,p.message FROM(SELECT 1)x LEFT JOIN page p ON true ORDER BY p.kind,p.code`, q.SnapshotID, q.DatasetID, q.Offset)
	if e != nil {
		return d, e
	}
	defer rows.Close()
	for rows.Next() {
		var kind, code, message sql.NullString
		if e = rows.Scan(&d.Matched, &kind, &code, &message); e != nil {
			return d, e
		}
		if code.Valid {
			d.Issues = append(d.Issues, models.GeographyIssue{Kind: kind.String, Code: code.String, Message: message.String})
		}
	}
	d.Shown = len(d.Issues)
	geographyPage(&d, q.Offset)
	return d, rows.Err()
}
func geographyMemberships(ctx context.Context, tx *sql.Tx, q models.GeographyQuery, d models.GeographyResult) (models.GeographyResult, error) {
	rows, e := tx.QueryContext(ctx, `WITH matched AS MATERIALIZED(SELECT data->>'market_code' market_code,data->>'area_kind' area_kind,data->>'area_code' area_code FROM geodata.records WHERE snapshot_id=$1 AND dataset_id=$2 AND source_table='geo_membership' AND data->>'market_code'=ANY($3)),page AS(SELECT * FROM matched ORDER BY market_code,area_kind,area_code LIMIT 200 OFFSET $4)SELECT(SELECT count(*) FROM matched),p.market_code,p.area_kind,p.area_code FROM(SELECT 1)x LEFT JOIN page p ON true ORDER BY p.market_code,p.area_kind,p.area_code`, q.SnapshotID, q.DatasetID, pq.Array(q.Codes), q.Offset)
	if e != nil {
		return d, e
	}
	defer rows.Close()
	for rows.Next() {
		var market, kind, code sql.NullString
		if e = rows.Scan(&d.Matched, &market, &kind, &code); e != nil {
			return d, e
		}
		if code.Valid {
			d.Memberships = append(d.Memberships, models.GeographyMembership{MarketCode: market.String, AreaKind: kind.String, AreaCode: code.String})
		}
	}
	d.Shown = len(d.Memberships)
	geographyPage(&d, q.Offset)
	return d, rows.Err()
}
func geographyFacts(ctx context.Context, tx *sql.Tx, q models.GeographyQuery, d models.GeographyResult) (models.GeographyResult, error) {
	// Fixed table allowlist; mapping company/private keys and legacy geometry text never enter this API.
	rows, e := tx.QueryContext(ctx, `WITH matched AS MATERIALIZED(SELECT source_table,source_key,zip FROM geodata.records WHERE snapshot_id=$1 AND source_table IN('zip_coord','zipcode_demo_data','zipcode_ethnicity_data','zipcode_hhi_data') AND zip=ANY($2)),page AS(SELECT * FROM matched ORDER BY zip,source_table,source_key LIMIT 200 OFFSET $3)SELECT(SELECT count(*) FROM matched),p.source_table,p.zip,r.data-'geometry' FROM(SELECT 1)x LEFT JOIN page p ON true LEFT JOIN geodata.records r ON r.snapshot_id=$1 AND r.source_table=p.source_table AND r.source_key=p.source_key ORDER BY p.zip,p.source_table,p.source_key`, q.SnapshotID, pq.Array(q.Codes), q.Offset)
	if e != nil {
		return d, e
	}
	defer rows.Close()
	for rows.Next() {
		var table, zip sql.NullString
		var data []byte
		if e = rows.Scan(&d.Matched, &table, &zip, &data); e != nil {
			return d, e
		}
		if zip.Valid {
			d.Facts = append(d.Facts, models.GeographyFact{Table: table.String, ZIP: zip.String, Data: data})
		}
	}
	d.Shown = len(d.Facts)
	geographyPage(&d, q.Offset)
	return d, rows.Err()
}

func geographyCatalog(ctx context.Context, tx *sql.Tx, q models.GeographyQuery, d models.GeographyResult) (models.GeographyResult, error) {
	rows, e := tx.QueryContext(ctx, `WITH matched AS MATERIALIZED(SELECT kind,code,area_name,market_key FROM geodata.records WHERE snapshot_id=$1 AND dataset_id=$2 AND source_table='geo_area' AND kind=$3 AND valid),page AS(SELECT * FROM matched ORDER BY code LIMIT 200 OFFSET $4)SELECT(SELECT count(*) FROM matched),p.kind,p.code,p.area_name,p.market_key FROM(SELECT 1)x LEFT JOIN page p ON true ORDER BY p.code`, q.SnapshotID, q.DatasetID, q.Kind, q.Offset)
	if e != nil {
		return d, e
	}
	defer rows.Close()
	for rows.Next() {
		var kind, code, name, market sql.NullString
		if e = rows.Scan(&d.Matched, &kind, &code, &name, &market); e != nil {
			return d, e
		}
		if code.Valid {
			d.Areas = append(d.Areas, models.GeographyProperties{Kind: kind.String, Code: code.String, Name: name.String, MarketKey: market.String})
		}
	}
	d.Shown = len(d.Areas)
	geographyPage(&d, q.Offset)
	return d, rows.Err()
}
