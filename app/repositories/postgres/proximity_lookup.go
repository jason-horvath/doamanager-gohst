package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"github.com/lib/pq"
	"gohst/app/models"
	"gohst/app/proximity"
)

// targetScopeTx preserves each stream's list policy and imported snapshot.
func targetScopeTx(ctx context.Context, tx *sql.Tx, c models.Campaign, stream string) (proximity.Scope, error) {
	out := proximity.Scope{Lists: []proximity.List{}, IDs: []int64{}}
	if stream != "grid" && stream != "coverage" {
		return out, fmt.Errorf("Unsupported proximity source")
	}
	metadata := `SELECT i.snapshot_id,s.captured_at FROM rfp_coverage.import i JOIN rfp_coverage.snapshots s ON s.id=i.snapshot_id`
	if stream == "grid" {
		metadata = `SELECT i.snapshot_id,s.captured_at FROM grid_source.import i JOIN grid_source.snapshots s ON s.id=i.snapshot_id`
	}
	e := tx.QueryRowContext(ctx, metadata).Scan(&out.Snapshot, &out.CapturedAt)
	if e != nil && e != sql.ErrNoRows {
		return out, e
	}
	rows, e := tx.QueryContext(ctx, `SELECT k.list_id,coalesce(l.title,''),k.occurrences,coalesce(l.is_deleted,true),coalesce(l.scope,'missing'),coalesce(l.client_id,0),l.id IS NOT NULL,coalesce(l.revision,0),coalesce(l.points_version,0) FROM locations.effective_links k LEFT JOIN locations.effective_lists l ON l.id=k.list_id WHERE k.campaign_id=$1 AND k.role='target' AND NOT k.is_deleted ORDER BY k.list_id`, c.ID)
	if e != nil {
		return out, e
	}
	defer rows.Close()
	for rows.Next() {
		l := proximity.List{}
		var scope string
		var deleted bool
		var owner int64
		var found bool
		if e = rows.Scan(&l.ID, &l.Title, &l.Links, &deleted, &scope, &owner, &found, &l.Revision, &l.PointsVersion); e != nil {
			return out, e
		}
		switch {
		case !found:
			l.Excluded = "List reference is missing"
		case deleted:
			l.Excluded = "List is archived"
		case !(scope == "client" && owner == c.ClientID) && scope != "shared":
			l.Excluded = "List belongs to a different company"
		}
		if l.Excluded == "" {
			out.IDs = append(out.IDs, l.ID)
		}
		out.Lists = append(out.Lists, l)
	}
	if e = rows.Err(); e != nil {
		return out, e
	}
	if len(out.Lists) > 100 {
		return out, mediaProblem("This proposal links more than 100 location lists; narrow its scope before proximity analysis. No lists were omitted.")
	}
	return out, nil
}
func proximitySource(stream string) string {
	if stream == "grid" {
		return "locations.grid_points"
	}
	return "locations.coverage_points"
}

// Each storage arm performs its own bounded index probe before merging winners.
// A UNION view would sort the complete geography union for every board.
func proximityArms(stream string) [][5]string {
	source := "rfp_coverage.source"
	if stream == "grid" {
		source = "grid_source.source"
	}
	return [][5]string{{source, "proximity.point(z.data->>'latitude',z.data->>'longitude')", "z.source_id", "z.data", `z.snapshot_id=$1 AND z.source_table='location' AND z.data->>'rowStatus'='1' AND(z.data->>'locationListId')::bigint=list_key AND NOT EXISTS(SELECT 1 FROM locations.points overlay WHERE overlay.id=z.source_id)`}, {"locations.native_point_data", "z.geog", "z.id", "z.data", `NOT z.is_deleted AND z.list_id=list_key`}}
}
func proximityNearestArm(arm [5]string) string {
	table, g, id, data, predicate := arm[0], arm[1], arm[2], arm[3], arm[4]
	return `SELECT ` + id + ` id,` + data + ` data,` + g + `<->b.point distance FROM LATERAL(SELECT ` + g + `<->b.point distance FROM ` + table + ` z WHERE ` + predicate + ` AND ` + g + ` IS NOT NULL AND b.point IS NOT NULL ORDER BY ` + g + `<->b.point LIMIT 1)nearest CROSS JOIN LATERAL(SELECT z.* FROM ` + table + ` z WHERE ` + predicate + ` AND ` + g + ` IS NOT NULL AND ST_DWithin(` + g + `,b.point,nearest.distance+0.0000001,false) ORDER BY ` + g + `<->b.point,` + id + ` LIMIT 1)z`
}
func proximityRangeArm(arm [5]string, aggregate bool) string {
	table, g, data, predicate := arm[0], arm[1], arm[3], arm[4]
	projection := data + ` data`
	if aggregate {
		projection = `count(*) n`
	}
	return `SELECT ` + projection + ` FROM ` + table + ` z WHERE ` + predicate + ` AND ` + g + ` IS NOT NULL AND ST_DWithin(` + g + `,b.point,$4,false)`
}
func lookupProximityTx(ctx context.Context, tx *sql.Tx, stream string, scope proximity.Scope, points []proximity.InputPoint, radius float64, counts bool) (map[int64]proximity.Match, error) {
	out := map[int64]proximity.Match{}
	if len(points) == 0 || len(scope.IDs) == 0 {
		return out, nil
	}
	if len(points) > 20000 {
		return nil, mediaProblem("Proximity batch exceeds 20,000 points")
	}
	raw, e := json.Marshal(points)
	if e != nil {
		return out, e
	}
	arms := proximityArms(stream)
	countExpr := "0"
	if counts {
		countExpr = `(SELECT coalesce(sum(hit.n),0) FROM unnest($2::bigint[]) list_key CROSS JOIN LATERAL(` + proximityRangeArm(arms[0], true) + ` UNION ALL ` + proximityRangeArm(arms[1], true) + `)hit)`
	}
	query := `WITH boards AS MATERIALIZED(SELECT id,proximity.point(latitude::text,longitude::text) point FROM jsonb_to_recordset($3::jsonb)p(id bigint,latitude double precision,longitude double precision))
 SELECT b.id,coalesce(n.id,0),coalesce((n.data->>'locationListId')::bigint,0),coalesce(n.data->>'locationName',''),concat_ws(', ',nullif(n.data->>'address',''),nullif(n.data->>'city',''),coalesce(nullif(n.data->>'stateCode',''),nullif(st.code,'')),nullif(n.data->>'zip','')),coalesce(n.data->>'locationNumber',''),n.distance/1609.344,` + countExpr + `
 FROM boards b LEFT JOIN LATERAL(SELECT candidate.* FROM unnest($2::bigint[])list_key CROSS JOIN LATERAL(` + proximityNearestArm(arms[0]) + ` UNION ALL ` + proximityNearestArm(arms[1]) + `)candidate ORDER BY candidate.distance,candidate.id LIMIT 1)n ON true LEFT JOIN crm.states st ON st.id=nullif(n.data->>'state','')::bigint ORDER BY b.id`
	args := []any{scope.Snapshot, pq.Array(scope.IDs), string(raw)}
	if counts {
		args = append(args, radius*proximity.MetersPerMile)
	}
	rows, e := tx.QueryContext(ctx, query, args...)
	if e != nil {
		return out, e
	}
	defer rows.Close()
	for rows.Next() {
		m := proximity.Match{}
		if e = rows.Scan(&m.ID, &m.TargetID, &m.ListID, &m.Name, &m.Address, &m.Number, &m.Miles, &m.InRange); e != nil {
			return out, e
		}
		out[m.ID] = m
	}
	return out, rows.Err()
}
func proximityNamesTx(ctx context.Context, tx *sql.Tx, stream string, scope proximity.Scope, points []proximity.InputPoint, radius float64) (map[int64]string, error) {
	out := map[int64]string{}
	if len(points) == 0 || len(scope.IDs) == 0 {
		return out, nil
	}
	raw, e := json.Marshal(points)
	if e != nil {
		return out, e
	}
	arms := proximityArms(stream)
	rows, e := tx.QueryContext(ctx, `WITH boards AS(SELECT id,proximity.point(latitude::text,longitude::text)point FROM jsonb_to_recordset($3::jsonb)b(id bigint,latitude double precision,longitude double precision)) SELECT b.id,coalesce(string_agg(DISTINCT trim(hit.data->>'locationName'),', ' ORDER BY trim(hit.data->>'locationName'))FILTER(WHERE trim(hit.data->>'locationName')<>''),'') FROM boards b LEFT JOIN LATERAL(SELECT hits.data FROM unnest($2::bigint[])list_key CROSS JOIN LATERAL(`+proximityRangeArm(arms[0], false)+` OFFSET 0)hits UNION ALL SELECT hits.data FROM unnest($2::bigint[])list_key CROSS JOIN LATERAL(`+proximityRangeArm(arms[1], false)+` OFFSET 0)hits)hit ON true GROUP BY b.id`, scope.Snapshot, pq.Array(scope.IDs), string(raw), radius*proximity.MetersPerMile)
	if e != nil {
		return out, e
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var names string
		if e = rows.Scan(&id, &names); e != nil {
			return out, e
		}
		out[id] = names
	}
	return out, rows.Err()
}
