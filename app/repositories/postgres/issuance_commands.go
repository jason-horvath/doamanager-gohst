package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"gohst/app/issuance"
	"gohst/app/models"
	"gohst/app/services"
	"time"
)

func issuanceBatchLock(ctx context.Context, tx *sql.Tx, a models.StaffProfile, c, b int64) (issuance.Batch, error) {
	if _, e := mediaAccess(ctx, tx, a, c, true); e != nil {
		return issuance.Batch{}, e
	}
	return scanIssuanceBatch(tx.QueryRowContext(ctx, `SELECT `+issuanceBatchColumns+` FROM financial.issuance_batches b JOIN users u ON u.id=b.created_by WHERE b.id=$2 AND b.campaign_id=$1 FOR UPDATE OF b`, c, b))
}
func (r *Issuance) SaveCheck(ctx context.Context, a models.StaffProfile, c, b int64, revision int64, co issuance.Connection, check issuance.Check) error {
	tx, e := beginTrackedTx(ctx, r.db, nil, a, "issuance.Verify")
	if e != nil {
		return e
	}
	defer tx.Rollback()
	packet, e := issuanceBatchLock(ctx, tx, a, c, b)
	if e != nil {
		return e
	}
	if packet.Revision != revision || packet.Connection.Namespace() != co.Namespace() || packet.Connection.Signature != co.Signature || !co.Ready {
		return services.ErrConflict
	}
	docs, e := issuanceDocsTx(ctx, tx, b, false)
	if e != nil {
		return e
	}
	if issuance.Digest(docs) != check.Digest {
		return services.ErrConflict
	}
	issues, _ := json.Marshal(check.Issues)
	evidence := check.Evidence
	if len(evidence) == 0 {
		evidence = json.RawMessage(`[]`)
	}
	_, e = tx.ExecContext(ctx, `INSERT INTO financial.issuance_checks(batch_id,campaign_id,passed,digest,issues,payload,created_by)VALUES($1,$2,$3,$4,$5,$6,$7)`, b, c, check.Passed, check.Digest, string(issues), string(evidence), a.ID)
	if e != nil {
		return e
	}
	return tx.Commit()
}
func validIssuanceCheck(check *issuance.Check, docs []issuance.Document) bool {
	return check != nil && check.Passed && check.CreatedAt.After(time.Now().Add(-10*time.Minute)) && check.Digest == issuance.Digest(docs)
}
func (r *Issuance) Approve(ctx context.Context, a models.StaffProfile, c, b int64, co issuance.Connection, cmd issuance.Command) error {
	tx, e := beginTrackedTx(ctx, r.db, nil, a, "issuance.Approve")
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if e = financialLock(ctx, tx, c); e != nil {
		return e
	}
	packet, e := issuanceBatchLock(ctx, tx, a, c, b)
	if e != nil {
		return e
	}
	if packet.State != "draft" || packet.Revision != cmd.Revision || !co.Ready || co.Namespace() != packet.Connection.Namespace() || co.Signature != packet.Connection.Signature {
		return services.ErrConflict
	}
	in, e := issuanceInputTx(ctx, tx, a, c, co)
	if e != nil {
		return e
	}
	p, e := issuance.Build(in, issuance.Query{})
	if e != nil {
		return e
	}
	if p.InputHash != packet.InputHash {
		return services.ErrConflict
	}
	docs, e := issuanceDocsTx(ctx, tx, b, false)
	if e != nil {
		return e
	}
	check, e := latestIssuanceCheckTx(ctx, tx, b)
	if e != nil {
		return e
	}
	if !validIssuanceCheck(check, docs) {
		return plannerProblem("Run a fresh successful provider check before approving these frozen documents.")
	}
	active := 0
	for _, d := range docs {
		if d.State == "draft" {
			active++
		}
	}
	if active == 0 {
		return services.ErrConflict
	}
	_, e = tx.ExecContext(ctx, `UPDATE financial.issuance_batches SET state='approved',reason=$2,updated_by=$3 WHERE id=$1`, b, cmd.Reason, a.ID)
	if e != nil {
		return e
	}
	_, e = tx.ExecContext(ctx, `UPDATE financial.issuance_documents SET state='queued',actor_id=$2,auth_version=$3,error='',updated_by=$2 WHERE batch_id=$1 AND state='draft'`, b, a.ID, a.AuthVersion)
	if e != nil {
		return e
	}
	return tx.Commit()
}
func (r *Issuance) Cancel(ctx context.Context, a models.StaffProfile, c, b int64, cmd issuance.Command) error {
	tx, e := beginTrackedTx(ctx, r.db, nil, a, "issuance.Cancel")
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if e = financialLock(ctx, tx, c); e != nil {
		return e
	}
	packet, e := issuanceBatchLock(ctx, tx, a, c, b)
	if e != nil {
		return e
	}
	if packet.Revision != cmd.Revision {
		return services.ErrConflict
	}
	docs, e := issuanceDocsTx(ctx, tx, b, false)
	if e != nil {
		return e
	}
	ids := []int64{}
	for _, d := range docs {
		if cmd.DocumentID > 0 && cmd.DocumentID != d.ID {
			continue
		}
		if cmd.DocumentID > 0 && d.Revision != cmd.DocumentRevision {
			return services.ErrConflict
		}
		if d.State == "draft" || (d.State == "queued" || d.State == "blocked") && d.FirstIntent == nil || d.State == "rejected" {
			ids = append(ids, d.ID)
		} else if d.State != "cancelled" {
			return plannerProblem("Accepted, active or uncertain documents cannot be cancelled or have their billing claims released.")
		}
	}
	if len(ids) == 0 {
		return services.ErrConflict
	}
	for _, id := range ids {
		result, e := tx.ExecContext(ctx, `UPDATE financial.issuance_documents SET state='cancelled',error=$2,updated_by=$3 WHERE id=$1 AND(state IN('draft','rejected') OR state IN('queued','blocked') AND first_intent_at IS NULL)`, id, cmd.Reason, a.ID)
		if e != nil {
			return e
		}
		n, _ := result.RowsAffected()
		if n != 1 {
			return services.ErrConflict
		}
		_, e = tx.ExecContext(ctx, `UPDATE financial.issuance_claims SET is_deleted=true,reason=$2,updated_by=$3 WHERE document_id=$1 AND NOT is_deleted`, id, cmd.Reason, a.ID)
		if e != nil {
			return e
		}
		if e = appendIssuanceAttempt(ctx, tx, c, id, a.ID, "cancel", "cancelled", cmd.Reason, issuance.Result{}); e != nil {
			return e
		}
	}
	if cmd.DocumentID == 0 && packet.State == "draft" {
		_, e = tx.ExecContext(ctx, `UPDATE financial.issuance_batches SET state='cancelled',reason=$2,updated_by=$3 WHERE id=$1`, b, cmd.Reason, a.ID)
		if e != nil {
			return e
		}
	}
	return tx.Commit()
}
func appendIssuanceAttempt(ctx context.Context, tx *sql.Tx, c, d, actor int64, action, outcome, message string, result issuance.Result) error {
	body := result.Body
	if len(body) == 0 {
		body = json.RawMessage(`{}`)
	}
	var user any
	if actor > 0 {
		user = actor
	}
	_, e := tx.ExecContext(ctx, `INSERT INTO financial.issuance_attempts(document_id,campaign_id,action,outcome,message,http_status,payload,created_by)VALUES($1,$2,$3,$4,$5,$6,$7,$8)`, d, c, action, outcome, message, result.HTTPStatus, string(body), user)
	return e
}
func (r *Issuance) QueueAgain(ctx context.Context, a models.StaffProfile, c, b int64, co issuance.Connection, cmd issuance.Command) error {
	tx, e := beginTrackedTx(ctx, r.db, nil, a, "issuance.Reauthorize")
	if e != nil {
		return e
	}
	defer tx.Rollback()
	packet, e := issuanceBatchLock(ctx, tx, a, c, b)
	if e != nil {
		return e
	}
	if packet.State != "approved" || packet.Revision != cmd.Revision || !co.Ready || co.Namespace() != packet.Connection.Namespace() || co.Signature != packet.Connection.Signature {
		return services.ErrConflict
	}
	d, e := scanIssuanceDocument(tx.QueryRowContext(ctx, `SELECT `+issuanceDocumentColumns+`d.snapshot,d.payload FROM financial.issuance_documents d JOIN financial.issuance_batches b ON b.id=d.batch_id WHERE d.id=$1 AND d.batch_id=$2 FOR UPDATE OF d`, cmd.DocumentID, b))
	if e != nil {
		return e
	}
	if d.Revision != cmd.DocumentRevision {
		return services.ErrConflict
	}
	if d.State != "blocked" && d.State != "rejected" && d.State != "uncertain" {
		return services.ErrConflict
	}
	docs, e := issuanceDocsTx(ctx, tx, b, false)
	if e != nil {
		return e
	}
	check, e := latestIssuanceCheckTx(ctx, tx, b)
	if e != nil {
		return e
	}
	if !validIssuanceCheck(check, docs) {
		return plannerProblem("Verify remaining documents successfully before reauthorizing a frozen request.")
	}
	if d.State == "uncertain" {
		if d.FirstIntent == nil || d.FirstIntent.Before(time.Now().Add(-30*time.Minute)) || d.ReplayCount >= 1 {
			return plannerProblem("This uncertain request is outside the local one-replay/30-minute guard. Use read-only recovery or provider support; no new request ID is generated.")
		}
		var empty bool
		e = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM financial.issuance_attempts WHERE document_id=$1 AND action='lookup' AND outcome='not_found' AND created_at>clock_timestamp()-interval '10 minutes')`, d.ID).Scan(&empty)
		if e != nil {
			return e
		}
		if !empty {
			return plannerProblem("Run a fresh read-only lookup before authorizing one exact request replay.")
		}
	}
	result, e := tx.ExecContext(ctx, `UPDATE financial.issuance_documents SET state='queued',actor_id=$2,auth_version=$3,lease_token=NULL,lease_until=NULL,error='',replay_count=replay_count+CASE WHEN state='uncertain' THEN 1 ELSE 0 END,updated_by=$2 WHERE id=$1 AND state IN('blocked','rejected','uncertain')`, d.ID, a.ID, a.AuthVersion)
	if e != nil {
		return e
	}
	n, _ := result.RowsAffected()
	if n != 1 {
		return services.ErrConflict
	}
	if e = appendIssuanceAttempt(ctx, tx, c, d.ID, a.ID, "reauthorize", "queued", cmd.Reason, issuance.Result{}); e != nil {
		return e
	}
	return tx.Commit()
}
