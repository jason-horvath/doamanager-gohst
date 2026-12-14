package postgres

import (
	"context"
	"database/sql"
	"gohst/app/creative"
	"gohst/app/models"
	"gohst/app/services"
	"strings"
)

func (r *Flights) AddAsset(ctx context.Context, campaign, actor int64, a models.FlightAsset) (models.FlightAsset, error) {
	tx, e := beginTrackedTx(ctx, r.db, nil, actor, "campaign_flight_assets.go.AddAsset")
	if e != nil {
		return a, e
	}
	defer tx.Rollback()
	if _, e = flightCampaign(ctx, tx, campaign, true); e != nil {
		return a, e
	}
	a.CampaignID = campaign
	e = tx.QueryRowContext(ctx, `INSERT INTO flights.assets(campaign_id,storage_key,name,mime,size,digest,created_by,width,height) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9) RETURNING id`, campaign, a.StorageKey, a.Name, a.MIME, a.Size, a.Digest, actor, a.Width, a.Height).Scan(&a.ID)
	if e != nil {
		return a, e
	}
	return a, tx.Commit()
}
func (r *Flights) Asset(ctx context.Context, campaign, id int64) (models.FlightAsset, error) {
	var a models.FlightAsset
	e := r.db.QueryRowContext(ctx, `SELECT id,campaign_id,storage_key,name,mime,size,digest,width,height FROM flights.assets WHERE campaign_id=$1 AND id=$2`, campaign, id).Scan(&a.ID, &a.CampaignID, &a.StorageKey, &a.Name, &a.MIME, &a.Size, &a.Digest, &a.Width, &a.Height)
	return a, e
}
func (r *Flights) LegacyAsset(ctx context.Context, campaign, flight int64, kind string, id int64) (string, error) {
	tx, e := beginTrackedTx(ctx, r.db, &sql.TxOptions{ReadOnly: true}, nil, "campaign_flight_assets.go.LegacyAsset")
	if e != nil {
		return "", e
	}
	defer tx.Rollback()
	if kind != "creative" && kind != "assignment" && kind != "variant" {
		return "", services.ErrNotFound
	}
	v, e := readFlight(ctx, tx, campaign, kind, id)
	if e != nil {
		return "", e
	}
	if v.FlightID != flight {
		return "", services.ErrNotFound
	}
	key := ""
	if asset := v.Int("assetId"); asset > 0 {
		e = tx.QueryRowContext(ctx, "SELECT storage_key FROM flights.assets WHERE id=$1 AND campaign_id=$2", asset, campaign).Scan(&key)
	} else if kind == "creative" {
		key = v.Value("filename")
	} else {
		e = tx.QueryRowContext(ctx, `SELECT data->>'document' FROM legacy.records r JOIN legacy.current_snapshot s ON s.snapshot_id=r.snapshot_id WHERE source_table='document' AND source_id=$1`, v.Int("documentId")).Scan(&key)
	}
	if e != nil {
		return "", e
	}
	if v.Int("assetId") > 0 && strings.HasPrefix(key, "native/") {
		return key, tx.Commit()
	}
	key = creative.SourceAssetKey(key)
	if key == "" {
		return "", sql.ErrNoRows
	}
	return key, tx.Commit()
}

func flightFileVersions(ctx context.Context, tx *sql.Tx, campaign, flight int64) ([]models.FlightAsset, error) {
	out := []models.FlightAsset{}
	rows, e := tx.QueryContext(ctx, `SELECT id,name,mime,size,digest,created_at FROM flights.assets WHERE campaign_id=$1 AND id IN(
 SELECT nullif(data->>'assetId','')::bigint FROM flights.records WHERE campaign_id=$1 AND flight_id=$2
 UNION SELECT nullif(before_state->'data'->>'assetId','')::bigint FROM flights.audit WHERE campaign_id=$1 AND (before_state->'data'->>'flightDateId')::bigint=$2
 UNION SELECT nullif(after_state->'data'->>'assetId','')::bigint FROM flights.audit WHERE campaign_id=$1 AND (after_state->'data'->>'flightDateId')::bigint=$2
 ) ORDER BY id DESC`, campaign, flight)
	if e != nil {
		return out, e
	}
	defer rows.Close()
	for rows.Next() {
		a := models.FlightAsset{CampaignID: campaign}
		if e = rows.Scan(&a.ID, &a.Name, &a.MIME, &a.Size, &a.Digest, &a.CreatedAt); e != nil {
			return out, e
		}
		out = append(out, a)
	}
	return out, rows.Err()
}
