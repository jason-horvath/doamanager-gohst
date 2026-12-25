package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"gohst/app/models"
	"gohst/app/proximity"
	"gohst/app/services"
)

func mediaEntryEvidence(ctx context.Context, tx *sql.Tx, c int64, e *models.MediaEntry) error {
	if frozen := e.Value("selectionQuote"); frozen != "" {
		var selected models.MediaQuote
		if err := json.Unmarshal([]byte(frozen), &selected); err != nil {
			return err
		}
		e.SelectedQuote = &selected
	}
	var raw []byte
	err := tx.QueryRowContext(ctx, mediaQuotesCTE+`SELECT jsonb_build_object('origin',origin,'id',id,'available',available,'rate',rate,'production',production,'installation',installation,'spots',spots,'start',start_date,'end',end_date,'notes',notes,'forced_production',forced_production) FROM quotes WHERE unit_id=$2`, c, e.UnitID).Scan(&raw)
	if err != nil && err != sql.ErrNoRows {
		return err
	}
	if err == nil {
		var quote models.MediaQuote
		if err = json.Unmarshal(raw, &quote); err != nil {
			return err
		}
		quote.Fingerprint = mediaHash(quote)
		e.Quote = &quote
		if quote.Origin == "source" {
			var original []byte
			if err = tx.QueryRowContext(ctx, `SELECT r.data FROM legacy.records r JOIN legacy.current_snapshot cs ON cs.snapshot_id=r.snapshot_id WHERE r.source_table='availability' AND r.source_id=$1`, quote.ID).Scan(&original); err != nil {
				return err
			}
			v := mediaValues(original)
			e.Reconfirmed = v["isReconfirmed"] != "" && v["isReconfirmed"] != "0" && v["isReconfirmed"] != "null"
			e.ReconfirmationRequested = v["reconfirmationRequestedAt"]
		}
	}
	if e.Value("reconfirmationRequestedAt") > e.ReconfirmationRequested {
		e.ReconfirmationRequested = e.Value("reconfirmationRequestedAt")
	}
	var requested string
	var reconfirmed bool
	nativeErr := tx.QueryRowContext(ctx, `SELECT requested_at,reconfirmed FROM confirmation.availability($1)WHERE unit_id=$2`, c, e.UnitID).Scan(&requested, &reconfirmed)
	if nativeErr != nil && nativeErr != sql.ErrNoRows {
		return nativeErr
	}
	if nativeErr == nil {
		e.Reconfirmed = reconfirmed
		e.ReconfirmationRequested = requested
	}
	list := []models.MediaEntry{*e}
	if err = mediaProximity(ctx, tx, c, list); err != nil {
		return err
	}
	e.Closest = list[0].Closest
	return nil
}
func mediaProximity(ctx context.Context, tx *sql.Tx, c int64, entries []models.MediaEntry) error {
	points := []proximity.InputPoint{}
	for _, e := range entries {
		if services.ValidCoverageCoordinate(e.Board.Latitude, e.Board.Longitude) {
			points = append(points, proximity.InputPoint{ID: e.ID, Latitude: *e.Board.Latitude, Longitude: *e.Board.Longitude})
		}
	}
	if len(points) == 0 {
		return nil
	}
	campaign, e := flightCampaign(ctx, tx, c, false)
	if e != nil {
		return e
	}
	scope, e := targetScopeTx(ctx, tx, campaign, "coverage")
	if e != nil {
		return e
	}
	matches, e := lookupProximityTx(ctx, tx, "coverage", scope, points, 0, false)
	if e != nil {
		return e
	}
	for i := range entries {
		entries[i].Closest = matches[entries[i].ID].Miles
	}
	return nil
}

func mediaPreviousPurchases(ctx context.Context, tx *sql.Tx, p models.Campaign, entries []models.MediaEntry) error {
	var snapshot int64
	if e := tx.QueryRowContext(ctx, `SELECT snapshot_id FROM legacy.current_snapshot`).Scan(&snapshot); e != nil {
		return e
	}
	ids := []int64{}
	for _, v := range entries {
		if v.UnitID > 0 {
			ids = append(ids, v.UnitID)
		}
	}
	counts, e := purchaseCampaignCounts(ctx, tx, snapshot, p.ID, p.AgencyID, p.ClientID, ids)
	if e != nil {
		return e
	}
	for i := range entries {
		v := counts[entries[i].UnitID]
		entries[i].PreviousAgency = v.Agency
		entries[i].PreviousClient = v.Client
	}

	return nil
}
func (r *CampaignMedia) History(ctx context.Context, a models.StaffProfile, c int64, page int) (models.MediaWorkspace, error) {
	tx, e := beginTrackedTx(ctx, r.db, &sql.TxOptions{Isolation: sql.LevelRepeatableRead}, a, "campaign_media_evidence.go.History")
	if e != nil {
		return models.MediaWorkspace{}, e
	}
	defer tx.Rollback()
	d, e := mediaBase(ctx, tx, a, c, models.MediaQuery{})
	if e != nil {
		return d, e
	}
	d.History.Page = page
	d.AuditEntries = []models.MediaAudit{}
	if e = tx.QueryRowContext(ctx, `SELECT count(*) FROM campaign_media.audit WHERE campaign_id=$1`, c).Scan(&d.History.Total); e != nil {
		return d, e
	}
	rows, e := tx.QueryContext(ctx, `SELECT a.id,a.kind,a.record_id,a.revision,a.action,a.actor_id,concat_ws(' ',u.firstname,u.lastname),a.created_at,a.before_state,a.after_state,a.reason FROM campaign_media.audit a JOIN users u ON u.id=a.actor_id WHERE a.campaign_id=$1 ORDER BY a.id DESC LIMIT 50 OFFSET $2`, c, (page-1)*50)
	if e != nil {
		return d, e
	}
	for rows.Next() {
		var v models.MediaAudit
		if e = rows.Scan(&v.ID, &v.Kind, &v.RecordID, &v.Revision, &v.Action, &v.ActorID, &v.ActorName, &v.CreatedAt, &v.Before, &v.After, &v.Reason); e != nil {
			break
		}
		d.AuditEntries = append(d.AuditEntries, v)
	}
	if e == nil {
		e = rows.Err()
	}
	rows.Close()
	if e != nil {
		return d, e
	}
	return d, tx.Commit()
}
