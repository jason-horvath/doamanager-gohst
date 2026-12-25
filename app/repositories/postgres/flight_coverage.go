package postgres

import (
	"context"
	"database/sql"
	"gohst/app/models"
	"time"
)

func (r *Flights) CoverageSource(ctx context.Context, campaign int64) (models.FlightCoverageSource, error) {
	out := models.FlightCoverageSource{Flights: []models.FlightRange{}, Rows: []models.FlightCoverageRow{}}
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	tx, e := beginTrackedTx(ctx, r.db, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead}, nil, "flight_coverage.go.CoverageSource")
	if e != nil {
		return out, e
	}
	defer tx.Rollback()
	out.Campaign, e = flightCampaign(ctx, tx, campaign, false)
	if e != nil {
		return out, e
	}
	rows, e := tx.QueryContext(ctx, `SELECT start_raw,end_raw FROM readmodel.effective_campaign_flights f JOIN legacy.current_snapshot s ON s.snapshot_id=f.snapshot_id WHERE campaign_id=$1 AND row_status=1 ORDER BY start_date,id`, campaign)
	if e != nil {
		return out, e
	}
	for rows.Next() {
		var v models.FlightRange
		if e = rows.Scan(&v.Start, &v.End); e != nil {
			rows.Close()
			return out, e
		}
		out.Flights = append(out.Flights, v)
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		return out, e
	}
	const common = ` FROM readmodel.effective_campaign_media m JOIN legacy.current_snapshot s ON s.snapshot_id=m.snapshot_id
 JOIN readmodel.inventory b ON b.snapshot_id=s.snapshot_id AND b.id=m.unit_id AND b.row_status=1
 LEFT JOIN directory_companies v ON v.id=b.company_id
 LEFT JOIN legacy.records raw ON raw.snapshot_id=s.snapshot_id AND raw.source_table='billboard' AND raw.source_id=b.id `
	const identity = `b.id,coalesce(b.company_id,0),coalesce((raw.data->>'marketId')::bigint,0),coalesce(v.name,''),b.market,b.unit_number,b.name,`
	query := `SELECT DISTINCT ` + identity + `f.start_raw,f.end_raw,'flight'` + common + `
 JOIN flights.records a ON a.kind='assignment' AND a.campaign_id=m.campaign_id AND (a.data->>'billboardId')::bigint=b.id AND NOT a.is_deleted
 JOIN readmodel.effective_campaign_flights f ON f.snapshot_id=s.snapshot_id AND f.campaign_id=m.campaign_id AND f.id=a.flight_id AND f.row_status=1
 WHERE m.campaign_id=$1 AND m.row_status=1 AND m.status=1
 UNION ALL SELECT DISTINCT ` + identity + `coalesce(nullif(nullif(a.start_raw,'0000-00-00'),''),p.start_raw),coalesce(nullif(nullif(a.end_raw,'0000-00-00'),''),p.end_raw),'availability'` + common + `
 JOIN readmodel.effective_campaigns p ON p.snapshot_id=s.snapshot_id AND p.id=m.campaign_id
 JOIN readmodel.rfp_availability a ON a.snapshot_id=s.snapshot_id AND a.campaign_id=m.campaign_id AND a.unit_id=b.id AND a.row_status=1 AND a.available=1
 JOIN legacy.records availability ON availability.snapshot_id=s.snapshot_id AND availability.source_table='availability' AND availability.source_id=a.id AND coalesce((availability.data->>'hidden')::int,0)=0
 WHERE m.campaign_id=$1 AND m.row_status=1 AND m.status=1 AND NOT EXISTS(SELECT 1 FROM flights.records assigned WHERE assigned.kind='assignment' AND assigned.campaign_id=m.campaign_id AND NOT assigned.is_deleted AND (assigned.data->>'billboardId')::bigint=b.id)`
	rows, e = tx.QueryContext(ctx, query, campaign)
	if e != nil {
		return out, e
	}
	for rows.Next() {
		var v models.FlightCoverageRow
		if e = rows.Scan(&v.UnitID, &v.VendorID, &v.MarketID, &v.Vendor, &v.Market, &v.Number, &v.Name, &v.Start, &v.End, &v.Source); e != nil {
			rows.Close()
			return out, e
		}
		out.Rows = append(out.Rows, v)
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		return out, e
	}
	return out, tx.Commit()
}
