package postgres

import (
	"context"
	"gohst/app/models"
	"gohst/app/services"
	"time"
)

const coverageTargets = `WITH targets AS(
 SELECT p.id,'location'::text kind,coalesce(nullif(p.name,''),'Point of interest')label,concat_ws(' ',p.address,p.city,p.state,p.postal)address,coalesce(lm.data->>'dmaShort','')market,l.title list_title,p.latitude::numeric,p.longitude::numeric
 FROM locations.coverage_points p JOIN locations.effective_lists l ON l.id=p.list_id
 LEFT JOIN legacy.records lm ON lm.snapshot_id=(SELECT snapshot_id FROM legacy.current_snapshot) AND lm.source_table='lu_market' AND lm.source_id=p.market_id
 JOIN readmodel.effective_campaigns c ON c.snapshot_id=(SELECT snapshot_id FROM legacy.current_snapshot) AND c.id=$1
 WHERE p.snapshot_id=coalesce((SELECT snapshot_id FROM rfp_coverage.import),0) AND NOT p.is_deleted AND NOT l.is_deleted AND(l.scope='shared' OR l.scope='client' AND l.client_id=c.client_id) AND EXISTS(SELECT 1 FROM locations.effective_links k WHERE k.campaign_id=$1 AND k.role='target' AND k.list_id=l.id AND NOT k.is_deleted)
 UNION ALL SELECT DISTINCT m.source_id,'market',coalesce(nullif(m.data->>'dmaShort',''),m.data->>'dma','Market center'),'',coalesce(m.data->>'dmaShort',''),'',(m.data->>'latitude')::numeric,(m.data->>'longitude')::numeric FROM legacy.records m JOIN legacy.current_snapshot cs ON cs.snapshot_id=m.snapshot_id JOIN readmodel.effective_campaign_markets pm ON pm.snapshot_id=m.snapshot_id AND pm.market_id=m.source_id WHERE m.source_table='lu_market' AND pm.campaign_id=$1 AND m.data->>'rowStatus'='1'
) `

func (r *RFPCoverage) Map(ctx context.Context, a models.StaffProfile, c int64, f models.RFPCoverageFilter, targets bool) (models.RFPCoverageMap, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	d := models.RFPCoverageMap{Points: []models.RFPCoveragePoint{}, Page: f.Page, Targets: targets}
	tx, _, e := r.begin(ctx, a, c)
	if e != nil {
		return d, e
	}
	defer tx.Rollback()
	if targets {
		if e = tx.QueryRowContext(ctx, coverageTargets+`SELECT count(*),count(*) FILTER(WHERE latitude BETWEEN -90 AND 90 AND longitude BETWEEN -180 AND 180 AND(latitude<>0 OR longitude<>0)) FROM targets`, c).Scan(&d.Total, &d.Mapped); e != nil {
			return d, e
		}
		rows, e := tx.QueryContext(ctx, coverageTargets+`SELECT id,kind,label,address,market,list_title,latitude,longitude FROM targets ORDER BY kind,id LIMIT 1000 OFFSET $2`, c, (f.Page-1)*1000)
		if e != nil {
			return d, e
		}
		for rows.Next() {
			var p models.RFPCoveragePoint
			if e = rows.Scan(&p.ID, &p.Type, &p.Label, &p.Address, &p.Market, &p.ListTitle, &p.Latitude, &p.Longitude); e != nil {
				break
			}
			d.Points = append(d.Points, p)
		}
		if e == nil {
			e = rows.Err()
		}
		rows.Close()
		if e != nil {
			return d, e
		}
	} else {
		args := coverageArgs(c, f)
		from := ` FROM scope sc LEFT JOIN crm.companies c ON c.id=sc.company_id` + coverageBoardWhere
		if e = tx.QueryRowContext(ctx, coverageCTE+`SELECT count(*) FILTER(WHERE latitude BETWEEN -90 AND 90 AND longitude BETWEEN -180 AND 180 AND(latitude<>0 OR longitude<>0))`+from, args...).Scan(&d.Mapped); e != nil {
			return d, e
		}
		boards, total, er := coverageBoards(ctx, tx, c, f, 1000)
		if er != nil {
			return d, er
		}
		d.Total = total
		for _, b := range boards {
			d.Points = append(d.Points, models.RFPCoveragePoint{ID: b.ID, Type: "board", Label: b.Vendor + " · " + b.Number, Market: b.Market, Address: b.Address, Latitude: b.Latitude, Longitude: b.Longitude, Available: b.Available})
		}
	}
	// Invalid coordinates are retained in counts and never silently moved to (0,0).
	for i := range d.Points {
		if !services.ValidCoverageCoordinate(d.Points[i].Latitude, d.Points[i].Longitude) {
			d.Points[i].Latitude = nil
			d.Points[i].Longitude = nil
		}
	}
	d.HasMore = int64(f.Page*1000) < d.Total
	return d, tx.Commit()
}
