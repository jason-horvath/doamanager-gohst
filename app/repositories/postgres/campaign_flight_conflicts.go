package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"gohst/app/models"
	"gohst/app/services"
)

const flightConflictsSQL = `SELECT DISTINCT m.unit_id,p.id,p.name,coalesce(flag.id,0),coalesce(flag.revision,0),coalesce(NOT flag.is_deleted,false)
 FROM readmodel.effective_campaign_media own JOIN legacy.current_snapshot s ON s.snapshot_id=own.snapshot_id
 JOIN readmodel.effective_campaign_media m ON m.snapshot_id=s.snapshot_id AND m.unit_id=own.unit_id AND m.campaign_id<>own.campaign_id AND m.status=1 AND m.row_status=1
 JOIN readmodel.effective_campaigns p ON p.snapshot_id=s.snapshot_id AND p.id=m.campaign_id AND p.row_status=1 AND p.stage_id NOT IN(3,4)
 JOIN readmodel.effective_campaign_flights other ON other.snapshot_id=s.snapshot_id AND other.campaign_id=p.id AND other.row_status=1
 JOIN readmodel.effective_campaign_flights current ON current.snapshot_id=s.snapshot_id AND current.campaign_id=own.campaign_id AND current.id=$2 AND current.row_status=1
 LEFT JOIN flights.records flag ON flag.kind='conflict' AND (flag.data->>'billboardId')::bigint=m.unit_id AND ((flag.data->>'proposal1Id')::bigint=own.campaign_id AND (flag.data->>'proposal2Id')::bigint=p.id OR (flag.data->>'proposal2Id')::bigint=own.campaign_id AND (flag.data->>'proposal1Id')::bigint=p.id)
 WHERE own.campaign_id=$1 AND own.status=1 AND own.row_status=1 AND other.start_date<=current.end_date AND other.end_date>=current.start_date
 ORDER BY m.unit_id,p.name,p.id`

func flightConflicts(ctx context.Context, tx *sql.Tx, campaign, flight int64) ([]models.FlightConflict, error) {
	out := []models.FlightConflict{}
	rows, e := tx.QueryContext(ctx, flightConflictsSQL, campaign, flight)
	if e != nil {
		return out, e
	}
	defer rows.Close()
	for rows.Next() {
		var v models.FlightConflict
		var id int64
		if e = rows.Scan(&v.BoardID, &v.CampaignID, &v.Name, &id, &v.Revision, &v.Flagged); e != nil {
			return out, e
		}
		out = append(out, v)
	}
	return out, rows.Err()
}
func (r *Flights) Conflict(ctx context.Context, campaign, flight, actor int64, c models.FlightConflictChange) (models.FlightRecord, error) {
	tx, e := beginTrackedTx(ctx, r.db, nil, actor, "campaign_flight_conflicts.go.Conflict")
	if e != nil {
		return models.FlightRecord{}, e
	}
	defer tx.Rollback()
	if _, e = tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(617230422)"); e != nil {
		return models.FlightRecord{}, e
	}
	if _, e = flightCampaign(ctx, tx, campaign, true); e != nil {
		return models.FlightRecord{}, e
	}
	candidates, e := flightConflicts(ctx, tx, campaign, flight)
	if e != nil {
		return models.FlightRecord{}, e
	}
	valid := false
	for _, v := range candidates {
		if v.BoardID == c.BoardID && v.CampaignID == c.CampaignID && v.Revision == c.Revision {
			valid = true
		}
	}
	if !valid {
		return models.FlightRecord{}, services.ErrConflict
	}
	old, e := flightRecord(tx.QueryRowContext(ctx, "SELECT "+flightColumns+` FROM flights.records WHERE kind='conflict' AND (data->>'billboardId')::bigint=$1 AND ((data->>'proposal1Id')::bigint=$2 AND (data->>'proposal2Id')::bigint=$3 OR (data->>'proposal2Id')::bigint=$2 AND (data->>'proposal1Id')::bigint=$3) ORDER BY id LIMIT 1`, c.BoardID, campaign, c.CampaignID))
	if e != nil && e != sql.ErrNoRows {
		return old, e
	}
	var after models.FlightRecord
	if old.ID == 0 {
		if !c.Flagged {
			return old, services.ErrConflict
		}
		data, _ := json.Marshal(map[string]int64{"billboardId": c.BoardID, "proposal1Id": min(campaign, c.CampaignID), "proposal2Id": max(campaign, c.CampaignID)})
		after, e = flightRecord(tx.QueryRowContext(ctx, "INSERT INTO flights.records(kind,campaign_id,data,updated_by,updated_at) VALUES('conflict',$1,$2,$3,clock_timestamp()) RETURNING "+flightColumns, campaign, string(data), actor))
	} else {
		if old.Deleted == !c.Flagged {
			return old, nil
		}
		after, e = flightRecord(tx.QueryRowContext(ctx, "UPDATE flights.records SET is_deleted=$1,deleted_at=CASE WHEN $1 THEN clock_timestamp() ELSE NULL END,revision=revision+1,updated_at=clock_timestamp(),updated_by=$2 WHERE kind='conflict' AND id=$3 RETURNING "+flightColumns, !c.Flagged, actor, old.ID))
	}
	if e != nil {
		return old, e
	}
	audit := after
	audit.CampaignID = campaign
	if e = flightAudit(ctx, tx, actor, "conflict_flag", old, audit); e != nil {
		return old, e
	}
	return after, tx.Commit()
}
