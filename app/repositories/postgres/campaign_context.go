package postgres

import (
	"context"
	"database/sql"
	"fmt"
	"gohst/app/models"
	"gohst/app/services"
)

// One market key per original ID, including unresolved IDs and the unassigned
// bucket. Requested markets with zero boards remain visible; selected extras
// and deleted/missing inventory are not lost through inner joins.
const campaignMarketsCTE = `WITH requested AS (
 SELECT coalesce(market_id,0) AS id,count(*) AS entries FROM readmodel.effective_campaign_markets
 WHERE snapshot_id=$1 AND campaign_id=$2 GROUP BY coalesce(market_id,0)
), media AS (
 SELECT coalesce(im.market_id,0) AS id,count(*) AS total,
 count(*) FILTER(WHERE d.status=1 AND d.row_status=1) AS selected,
 count(DISTINCT d.unit_id) FILTER(WHERE d.status=1 AND d.row_status=1 AND d.unit_id>0) AS boards,
 count(DISTINCT u.company_id) FILTER(WHERE d.status=1 AND d.row_status=1 AND u.company_id>0) AS vendors,
 count(*) FILTER(WHERE d.status=2 AND d.row_status=1) AS removed,
 count(*) FILTER(WHERE coalesce(d.row_status,0)<>1) AS deleted,
 count(*) FILTER(WHERE d.row_status=1 AND coalesce(d.status,0) NOT IN(1,2)) AS other,
 count(*) FILTER(WHERE d.status=1 AND d.row_status=1 AND u.id IS NULL) AS missing_inventory,
 count(*) FILTER(WHERE d.status=1 AND d.row_status=1 AND u.id IS NOT NULL AND u.row_status<>1) AS deleted_inventory,
 coalesce(string_agg(DISTINCT nullif(u.media_type,''),', ' ORDER BY nullif(u.media_type,'')) FILTER(WHERE d.status=1 AND d.row_status=1),'') AS formats
 FROM readmodel.effective_campaign_media d
 LEFT JOIN readmodel.inventory_markets im ON im.snapshot_id=d.snapshot_id AND im.unit_id=d.unit_id
 LEFT JOIN readmodel.inventory u ON u.snapshot_id=d.snapshot_id AND u.id=d.unit_id
 WHERE d.snapshot_id=$1 AND d.campaign_id=$2 GROUP BY coalesce(im.market_id,0)
), keys AS (SELECT id FROM requested UNION SELECT id FROM media), market_rows AS (
 SELECT k.id,coalesce(nullif(m.short_name,''),m.name,'') AS name,r.id IS NOT NULL AS requested,
 coalesce(r.entries,0) AS request_entries,coalesce(d.selected,0) AS selected,coalesce(d.boards,0) AS boards,
 coalesce(d.vendors,0) AS vendors,coalesce(d.removed,0) AS removed,coalesce(d.deleted,0) AS deleted,
 coalesce(d.other,0) AS other,coalesce(d.missing_inventory,0) AS missing_inventory,
 coalesce(d.deleted_inventory,0) AS deleted_inventory,coalesce(d.total,0) AS total,coalesce(d.formats,'') AS formats
 FROM keys k LEFT JOIN requested r ON r.id=k.id LEFT JOIN media d ON d.id=k.id
 LEFT JOIN readmodel.markets m ON m.snapshot_id=$1 AND m.id=k.id
) `
const marketColumns = "id,name,requested,request_entries,selected,boards,vendors,removed,deleted,other,missing_inventory,deleted_inventory,total,formats"

func scanCampaignMarket(row scanner) (models.CampaignMarket, error) {
	var m models.CampaignMarket
	err := row.Scan(&m.ID, &m.Name, &m.Requested, &m.RequestEntries, &m.Selected, &m.Boards, &m.Vendors, &m.Removed, &m.Deleted, &m.Other, &m.MissingInventory, &m.DeletedInventory, &m.Total, &m.Formats)
	return m, err
}
func campaignMarketContext(ctx context.Context, tx *sql.Tx, snapshot, id int64, w *models.CampaignWorkspace) error {
	if err := tx.QueryRowContext(ctx, "SELECT coalesce(metadata->'columns' ? 'proposal_market',false) FROM legacy.snapshots WHERE id=$1", snapshot).Scan(&w.MarketRequestsAvailable); err != nil {
		return err
	}
	if err := tx.QueryRowContext(ctx, campaignMarketsCTE+`SELECT count(*) FILTER(WHERE requested),count(*) FILTER(WHERE selected>0 AND id<>0),coalesce(sum(selected) FILTER(WHERE id=0),0) FROM market_rows`, snapshot, id).Scan(&w.MarketCounts.Requested, &w.MarketCounts.WithSelected, &w.MarketCounts.UnassignedSelected); err != nil {
		return err
	}
	q := w.Query
	if q.MarketID != nil {
		m, err := scanCampaignMarket(tx.QueryRowContext(ctx, campaignMarketsCTE+"SELECT "+marketColumns+" FROM market_rows WHERE id=$3", snapshot, id, *q.MarketID))
		if err == sql.ErrNoRows {
			if *q.MarketID != 0 {
				return services.ErrNotFound
			}
			m = models.CampaignMarket{ID: 0}
			err = nil
		}
		if err != nil {
			return err
		}
		w.MarketScope = &m
	}
	if q.Section != "overview" && q.Section != "markets" {
		return nil
	}
	result := models.CampaignSection[models.CampaignMarket]{Items: []models.CampaignMarket{}}
	args := []any{snapshot, id}
	where := "true"
	if q.Section == "overview" || q.State != "all" {
		where = "(requested OR selected>0)"
	}
	if q.Query != "" && q.Section == "markets" {
		args = append(args, literalSearch(q.Query))
		where += fmt.Sprintf(" AND concat_ws(' ',name,id::text) ILIKE $%d", len(args))
	}
	if err := tx.QueryRowContext(ctx, campaignMarketsCTE+"SELECT count(*) FROM market_rows WHERE "+where, args...).Scan(&result.Total); err != nil {
		return err
	}
	size, offset := q.PageSize, (q.Page-1)*q.PageSize
	if q.Section == "overview" {
		size, offset = 6, 0
	}
	args = append(args, size, offset)
	rows, err := tx.QueryContext(ctx, campaignMarketsCTE+"SELECT "+marketColumns+" FROM market_rows WHERE "+where+" ORDER BY (selected>0) DESC,requested DESC,(id=0),lower(name),id"+fmt.Sprintf(" LIMIT $%d OFFSET $%d", len(args)-1, len(args)), args...)
	if err != nil {
		return err
	}
	for rows.Next() {
		m, err := scanCampaignMarket(rows)
		if err != nil {
			rows.Close()
			return err
		}
		result.Items = append(result.Items, m)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	if q.Section == "markets" {
		w.Markets = &result
	} else {
		w.MarketPreview = result.Items
	}
	return nil
}
func campaignContext(ctx context.Context, tx *sql.Tx, snapshot, id int64) (models.CampaignContext, error) {
	d := models.CampaignContext{Locations: []models.CampaignLocation{}}
	err := tx.QueryRowContext(ctx, `SELECT coalesce(x.cancellation_id,0),x.cancellation_title,x.cancellation_content,coalesce(x.coverage_id,0),x.coverage,coalesce(x.billing_type_id,0),x.billing_type,coalesce(x.billing_time_id,0),x.billing_time,x.strength,x.client_rate_percent,x.photo_fee,x.hold_until_raw,x.submitted_raw,x.specs_requested,x.pops_requested,x.media_id_format,x.radius1,x.radius2,x.radius3,x.external_id,x.created_by_api,coalesce(trim(concat_ws(' ',buyer.first_name,buyer.last_name)),''),coalesce(buyer.email,''),buyer.id IS NOT NULL
 FROM readmodel.effective_campaign_context x JOIN readmodel.effective_campaigns p ON p.snapshot_id=x.snapshot_id AND p.id=x.campaign_id LEFT JOIN directory_contacts buyer ON buyer.id=p.contact_id WHERE x.snapshot_id=$1 AND x.campaign_id=$2`, snapshot, id).Scan(&d.CancellationID, &d.CancellationTitle, &d.CancellationContent, &d.CoverageID, &d.Coverage, &d.BillingTypeID, &d.BillingType, &d.BillingTimeID, &d.BillingTime, &d.Strength, &d.ClientRatePercent, &d.PhotoFee, &d.HoldUntilRaw, &d.SubmittedRaw, &d.SpecsRequested, &d.POPsRequested, &d.MediaIDFormat, &d.Radius1, &d.Radius2, &d.Radius3, &d.ExternalID, &d.CreatedByAPI, &d.BuyerName, &d.BuyerEmail, &d.BuyerFound)
	if err != nil {
		return d, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT r.id,r.list_id,coalesce(l.title,''),CASE WHEN l.id IS NULL THEN NULL WHEN l.is_deleted THEN 0 ELSE 1 END FROM locations.effective_links r LEFT JOIN locations.effective_lists l ON l.id=r.list_id WHERE $1::bigint>=0 AND r.campaign_id=$2 AND r.role='target' AND NOT r.is_deleted ORDER BY r.id`, snapshot, id)
	if err != nil {
		return d, err
	}
	defer rows.Close()
	for rows.Next() {
		var l models.CampaignLocation
		if err = rows.Scan(&l.ID, &l.ListID, &l.Title, &l.RowStatus); err != nil {
			return d, err
		}
		d.Locations = append(d.Locations, l)
	}
	return d, rows.Err()
}
