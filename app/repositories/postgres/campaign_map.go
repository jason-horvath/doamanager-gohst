package postgres

import (
	"context"
	"database/sql"
	"github.com/lib/pq"
	"gohst/app/models"
	"strconv"
	"time"
)

type CampaignMap struct{ db *sql.DB }

func NewCampaignMap(db *sql.DB) *CampaignMap { return &CampaignMap{db} }
func (r *CampaignMap) Input(ctx context.Context, a models.StaffProfile, id int64, f models.CampaignMapFilter) (models.CampaignMapInput, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	out := models.CampaignMapInput{Purchases: map[int64]models.MapPurchases{}, Markets: []models.FlightOption{}}
	tx, e := beginTrackedTx(ctx, r.db, &sql.TxOptions{Isolation: sql.LevelRepeatableRead}, a, "campaign.map.input")
	if e != nil {
		return out, e
	}
	defer tx.Rollback()
	out.Snapshot, e = campaignGeographicSnapshot(ctx, tx, a, id, models.CampaignPDFOptions{MarketID: f.MarketID, MapOnly: f.State != "selected", Format: f.Format}, 20001, false)
	if e != nil {
		return out, e
	}
	e = tx.QueryRowContext(ctx, `SELECT (SELECT s.captured_at FROM flights.snapshots s JOIN flights.import i ON i.snapshot_id=s.id),(SELECT s.captured_at FROM rfp_coverage.snapshots s JOIN rfp_coverage.import i ON i.snapshot_id=s.id)`).Scan(&out.HistoryCapturedAt, &out.TargetCapturedAt)
	if e != nil {
		return out, e
	}
	snapshot := out.Snapshot.BaseSnapshotID
	rows, e := tx.QueryContext(ctx, `SELECT DISTINCT coalesce((b.data->>'marketId')::bigint,0),coalesce(nullif(m.short_name,''),m.name,'Unassigned market') FROM readmodel.effective_campaign_media p LEFT JOIN inventory.effective b ON b.snapshot_id=p.snapshot_id AND b.source_table='billboard' AND b.source_id=p.unit_id LEFT JOIN readmodel.markets m ON m.snapshot_id=p.snapshot_id AND m.id=(b.data->>'marketId')::bigint WHERE p.snapshot_id=$2 AND p.campaign_id=$1 AND p.row_status=1 AND(p.status=1 OR EXISTS(SELECT 1 FROM campaign_media.entries n WHERE n.id=p.id AND n.data->>'leaveOnMap'='1') OR EXISTS(SELECT 1 FROM legacy.records r WHERE r.snapshot_id=p.snapshot_id AND r.source_table='proposal_billboard' AND r.source_id=p.id AND r.data->>'leaveOnMap'='1' AND NOT EXISTS(SELECT 1 FROM campaign_media.entries n WHERE n.id=p.id))) ORDER BY 2,1`, id, snapshot)
	if e != nil {
		return out, e
	}
	for rows.Next() {
		var mid int64
		var name string
		if e = rows.Scan(&mid, &name); e != nil {
			break
		}
		if mid == 0 {
			continue
		}
		out.Markets = append(out.Markets, models.FlightOption{Value: strconv.FormatInt(mid, 10), Label: name})
	}
	if e == nil {
		e = rows.Err()
	}
	rows.Close()
	if e != nil {
		return out, e
	}
	ids := []int64{}
	seen := map[int64]bool{}
	for _, m := range out.Snapshot.Markets {
		for _, b := range m.Boards {
			if b.ID > 0 && !seen[b.ID] {
				ids = append(ids, b.ID)
				seen[b.ID] = true
			}
		}
	}
	if len(ids) > 0 && out.HistoryCapturedAt != nil {
		rows, e = tx.QueryContext(ctx, `SELECT (a.data->>'billboardId')::bigint,count(DISTINCT a.campaign_id) FILTER(WHERE p.agency_id=$2 AND $2>0),count(DISTINCT a.campaign_id) FILTER(WHERE p.client_id=$3 AND $3>0) FROM flights.records a JOIN readmodel.effective_campaigns p ON p.snapshot_id=$5 AND p.id=a.campaign_id WHERE a.kind='assignment' AND NOT a.is_deleted AND a.campaign_id<>$1 AND p.row_status=1 AND p.job_stage_id=2 AND(p.agency_id=$2 AND $2>0 OR p.client_id=$3 AND $3>0) AND(a.data->>'billboardId')::bigint=ANY($4) AND EXISTS(SELECT 1 FROM readmodel.effective_campaign_media s WHERE s.snapshot_id=$5 AND s.unit_id=ANY($4) AND s.campaign_id=a.campaign_id AND s.unit_id=(a.data->>'billboardId')::bigint AND s.row_status=1 AND s.status=1) GROUP BY 1`, id, out.Snapshot.Campaign.AgencyID, out.Snapshot.Campaign.ClientID, pq.Array(ids), snapshot)
		if e != nil {
			return out, e
		}
		for rows.Next() {
			var board int64
			var counts models.MapPurchases
			if e = rows.Scan(&board, &counts.Agency, &counts.Client); e != nil {
				break
			}
			out.Purchases[board] = counts
		}
		if e == nil {
			e = rows.Err()
		}
		rows.Close()
		if e != nil {
			return out, e
		}
	}
	return out, tx.Commit()
}
