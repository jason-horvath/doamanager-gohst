package postgres

import (
	"context"
	"database/sql"
	"github.com/lib/pq"
	"gohst/app/purchases"
)

// One source/native predicate shared by model capture, Media badges and ledger totals.
// Narrow campaign parties first, then preserve parameterized parent-index access
// through the effective-view UNION (OFFSET 0 prevents flattening it into a broad
// board-history hash join). Native overlays still replace source rows by identity.
func purchaseCampaignCounts(ctx context.Context, tx *sql.Tx, snapshot, campaign, agency, client int64, ids []int64) (map[int64]purchases.Counts, error) {
	agencies, clients := []int64{}, []int64{}
	if agency > 0 {
		agencies = append(agencies, agency)
	}
	if client > 0 {
		clients = append(clients, client)
	}
	return purchaseGroupCounts(ctx, tx, snapshot, campaign, agencies, clients, ids)
}
func purchaseGroupCounts(ctx context.Context, tx *sql.Tx, snapshot, campaign int64, agencies, clients, ids []int64) (map[int64]purchases.Counts, error) {

	out := map[int64]purchases.Counts{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, e := tx.QueryContext(ctx, `WITH parties AS MATERIALIZED(SELECT id,agency_id,client_id,start_date FROM readmodel.effective_campaigns WHERE snapshot_id=$1 AND id<>$2 AND stage_id=2 AND row_status=1 AND(agency_id=ANY($3) OR client_id=ANY($4)))
 SELECT m.unit_id,count(DISTINCT p.id) FILTER(WHERE p.agency_id=ANY($3)),count(DISTINCT p.id) FILTER(WHERE p.client_id=ANY($4)),count(DISTINCT p.id),count(*),(max(p.start_date) FILTER(WHERE p.agency_id=ANY($3)))::text,(max(p.start_date) FILTER(WHERE p.client_id=ANY($4)))::text FROM parties p CROSS JOIN LATERAL(SELECT m.unit_id FROM readmodel.effective_campaign_media m WHERE m.snapshot_id=$1 AND m.campaign_id=p.id AND m.unit_id=ANY($5) AND m.status=1 AND m.row_status=1 OFFSET 0)m GROUP BY m.unit_id`, snapshot, campaign, pq.Array(agencies), pq.Array(clients), pq.Array(ids))
	if e != nil {
		return out, e
	}
	defer rows.Close()
	for rows.Next() {
		var id, ag, cl int64
		v := purchases.Counts{}
		if e = rows.Scan(&id, &ag, &cl, &v.Campaigns, &v.Entries, &v.LastAgencyStart, &v.LastClientStart); e != nil {
			return out, e
		}
		if len(agencies) > 0 {
			v.Agency = &ag
		}
		if len(clients) > 0 {
			v.Client = &cl
		}
		out[id] = v
	}
	if e = rows.Err(); e != nil {
		return out, e
	}
	for _, id := range ids {
		if _, ok := out[id]; !ok {
			v := purchases.Counts{}
			if len(agencies) > 0 || len(clients) > 0 {
				v.Campaigns = new(int64)
				v.Entries = new(int64)
			}
			if len(agencies) > 0 {
				v.Agency = new(int64)
			}
			if len(clients) > 0 {
				v.Client = new(int64)
			}
			out[id] = v
		}
	}
	return out, nil
}
