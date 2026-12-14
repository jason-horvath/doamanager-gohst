package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"gohst/app/models"
	"gohst/app/services"
)

const previewColumns = `id,campaign_id,unit_id,actor_id,auth_version,revision,request_key,fingerprint,action,options,input_key,input_digest,state,result,output_key,error,attempts,created_at`

func scanPreview(row scanner) (models.ImagePreview, error) {
	var p models.ImagePreview
	e := row.Scan(&p.ID, &p.CampaignID, &p.UnitID, &p.ActorID, &p.AuthVersion, &p.Revision, &p.RequestKey, &p.Fingerprint, &p.Action, &p.Options, &p.InputKey, &p.InputDigest, &p.State, &p.Result, &p.OutputKey, &p.Error, &p.Attempts, &p.CreatedAt)
	return p, e
}
func (r *ImageRepair) EnqueuePreview(ctx context.Context, a models.StaffProfile, c, u int64, p models.ImagePreview) (models.ImagePreview, error) {
	tx, e := beginTrackedTx(ctx, r.db, nil, a, "image_previews.go.EnqueuePreview")
	if e != nil {
		return p, e
	}
	defer tx.Rollback()
	if _, e = mediaAccess(ctx, tx, a, c, true); e != nil {
		return p, e
	}
	if _, e = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(617230460)`); e != nil {
		return p, e
	}
	old, e := scanPreview(tx.QueryRowContext(ctx, `SELECT `+previewColumns+` FROM inventory.previews WHERE actor_id=$1 AND request_key=$2`, a.ID, p.RequestKey))
	if e == nil {
		if old.Fingerprint != p.Fingerprint {
			return p, services.ErrConflict
		}
		return old, tx.Commit()
	}
	if e != sql.ErrNoRows {
		return p, e
	}
	i, e := readImageItem(ctx, tx, c, u)
	if e != nil {
		return p, e
	}
	if i.Revision != p.Revision {
		return p, services.ErrConflict
	}
	if i.Value("rowStatus") != "1" {
		return p, services.ErrDeleted
	}
	p, e = scanPreview(tx.QueryRowContext(ctx, `INSERT INTO inventory.previews(campaign_id,unit_id,actor_id,auth_version,revision,request_key,fingerprint,action,options,input_key,input_digest) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11) RETURNING `+previewColumns, c, u, a.ID, a.AuthVersion, p.Revision, p.RequestKey, p.Fingerprint, p.Action, string(p.Options), p.InputKey, p.InputDigest))
	if e != nil {
		return p, e
	}
	return p, tx.Commit()
}
func (r *ImageRepair) Preview(ctx context.Context, a models.StaffProfile, c, u, id int64) (models.ImagePreview, error) {
	tx, e := beginTrackedTx(ctx, r.db, nil, a, "image_previews.go.Preview")
	if e != nil {
		return models.ImagePreview{}, e
	}
	defer tx.Rollback()
	if _, e = mediaAccess(ctx, tx, a, c, false); e != nil {
		return models.ImagePreview{}, e
	}
	if _, e = readImageItem(ctx, tx, c, u); e != nil {
		return models.ImagePreview{}, e
	}
	p, e := scanPreview(tx.QueryRowContext(ctx, `SELECT `+previewColumns+` FROM inventory.previews WHERE id=$1 AND campaign_id=$2 AND unit_id=$3 AND actor_id=$4`, id, c, u, a.ID))
	if e != nil {
		return p, e
	}
	return p, tx.Commit()
}
func (r *ImageRepair) CancelPreview(ctx context.Context, a models.StaffProfile, c, u, id int64) error {
	p, e := r.Preview(ctx, a, c, u, id)
	if e != nil {
		return e
	}
	if p.State != "queued" && p.State != "running" {
		return services.ErrConflict
	}
	res, e := trackedExec(ctx, r.db, a, "postgres.image_previews.go.CancelPreview", `UPDATE inventory.previews SET state='cancelled',updated_at=clock_timestamp() WHERE id=$1 AND state IN('queued','running')`, id)
	if e != nil {
		return e
	}
	n, _ := res.RowsAffected()
	if n != 1 {
		return services.ErrConflict
	}
	return nil
}
func (r *ImageRepair) ClaimPreview(ctx context.Context) (models.ImagePreview, error) {
	return scanPreview(trackedQueryRow(ctx, r.db, nil, "image_previews.ClaimPreview", `UPDATE inventory.previews SET state='running',lease_until=clock_timestamp()+interval '3 minutes',attempts=attempts+1,updated_at=clock_timestamp() WHERE id=(SELECT id FROM inventory.previews WHERE state='queued' OR state='running' AND lease_until<clock_timestamp() ORDER BY id LIMIT 1 FOR UPDATE SKIP LOCKED) RETURNING `+previewColumns))
}
func (r *ImageRepair) FinishPreview(ctx context.Context, p models.ImagePreview, result json.RawMessage, key, message string) error {
	state := "ready"
	if message != "" {
		state = "failed"
	}
	_, e := trackedExec(ctx, r.db, p, "postgres.image_previews.go.FinishPreview", `UPDATE inventory.previews SET state=$3,result=$4,output_key=$5,error=$6,updated_at=clock_timestamp() WHERE id=$1 AND attempts=$2 AND state='running'`, p.ID, p.Attempts, state, string(result), key, message)
	return e
}
