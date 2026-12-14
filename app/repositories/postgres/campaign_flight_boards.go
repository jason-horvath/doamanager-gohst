package postgres

import (
	"context"
	"database/sql"
	"github.com/lib/pq"
	"gohst/app/models"
)

func flightBoards(ctx context.Context, tx *sql.Tx, campaign int64, media []models.CampaignMedia, records []models.FlightRecord) (map[int64]models.FlightBoard, error) {
	out := map[int64]models.FlightBoard{}
	ids := []int64{}
	seen := map[int64]bool{}
	add := func(id int64) {
		if id > 0 && !seen[id] {
			ids = append(ids, id)
			seen[id] = true
		}
	}
	for _, m := range media {
		add(m.UnitID)
	}
	for _, r := range records {
		if r.Kind == "assignment" {
			add(r.Int("billboardId"))
		}
	}
	rows, e := tx.QueryContext(ctx, `SELECT b.id,b.unit_number,b.name,coalesce(v.name,''),b.market,coalesce(raw.data->>'adHeight',''),coalesce(raw.data->>'adWidth',''),coalesce((company.data->>'photoFee')::int,0)=1,coalesce((typ.data->>'isDigital')::int,0)=1
 FROM readmodel.inventory b JOIN legacy.current_snapshot s ON s.snapshot_id=b.snapshot_id
 LEFT JOIN directory_companies v ON v.id=b.company_id
 LEFT JOIN legacy.records raw ON raw.snapshot_id=b.snapshot_id AND raw.source_table='billboard' AND raw.source_id=b.id
 LEFT JOIN legacy.records typ ON typ.snapshot_id=b.snapshot_id AND typ.source_table='lu_advertisingtype' AND typ.source_id=(raw.data->>'typeId')::bigint
 LEFT JOIN legacy.records company ON company.snapshot_id=b.snapshot_id AND company.source_table='company' AND company.source_id=b.company_id
 WHERE b.id=ANY($1)`, pq.Array(ids))
	if e != nil {
		return out, e
	}
	for rows.Next() {
		v := models.FlightBoard{Availability: []models.FlightAvailability{}}
		if e = rows.Scan(&v.ID, &v.Number, &v.Name, &v.Vendor, &v.Market, &v.Height, &v.Width, &v.PhotoFee, &v.Digital); e != nil {
			rows.Close()
			return out, e
		}
		out[v.ID] = v
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		return out, e
	}
	rows, e = tx.QueryContext(ctx, `SELECT a.unit_id,a.id,coalesce(a.start_raw,''),coalesce(a.end_raw,''),coalesce(a.available,0) FROM readmodel.rfp_availability a JOIN legacy.current_snapshot s ON s.snapshot_id=a.snapshot_id WHERE campaign_id=$1 AND row_status=1 AND unit_id=ANY($2) ORDER BY id`, campaign, pq.Array(ids))
	if e != nil {
		return out, e
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var a models.FlightAvailability
		if e = rows.Scan(&id, &a.ID, &a.Start, &a.End, &a.Available); e != nil {
			return out, e
		}
		b := out[id]
		b.Availability = append(b.Availability, a)
		out[id] = b
	}
	return out, rows.Err()
}
