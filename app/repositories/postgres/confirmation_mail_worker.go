package postgres

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"gohst/app/maildelivery"
	"gohst/app/models"
	"gohst/app/recordaudit"
	"gohst/app/services"
	"time"
)

func deliveryNonce() (string, error) {
	var value [24]byte
	_, e := rand.Read(value[:])
	return hex.EncodeToString(value[:]), e
}
func deliverySystemTx(ctx context.Context, db *sql.DB, n maildelivery.Notice, operation string) (*sql.Tx, error) {
	ctx = recordaudit.WithSystem(ctx, "confirmation.mail."+operation, n.ActorID)
	tx, e := beginTrackedTx(ctx, db, nil, nil, "confirmation.delivery."+operation)
	if e == nil {
		_, e = tx.ExecContext(ctx, `SET LOCAL jit=off;SET LOCAL lock_timeout='5s'`)
		if e != nil {
			tx.Rollback()
		}
	}
	return tx, e
}
func deliveryWorkerEvent(ctx context.Context, tx *sql.Tx, n maildelivery.Notice, action string, o maildelivery.Outcome) error {
	_, e := tx.ExecContext(ctx, `INSERT INTO confirmation.delivery_events(notice_id,campaign_id,attempt,action,state,requested_by,actor_label,reason,code,stage,next_attempt_at,retry_remaining,provider_id)SELECT $1,$2,$3,$4,$5,$6,'Confirmation mail worker',$7,$8,$9,CASE WHEN state='queued'THEN available_at END,retry_remaining,$10 FROM confirmation.deliveries WHERE notice_id=$1`, n.ID, n.CampaignID, n.Attempt, action, o.State, n.ActorID, o.Message, o.Code, o.Stage, o.ProviderID)
	return e
}
func (r *ConfirmationMail) Claim(ctx context.Context) (maildelivery.Notice, error) {
	tx, e := deliverySystemTx(ctx, r.db, maildelivery.Notice{}, "claim")
	if e != nil {
		return maildelivery.Notice{}, e
	}
	defer tx.Rollback()
	var lock bool
	if e = tx.QueryRowContext(ctx, `SELECT pg_try_advisory_xact_lock(617230502)`).Scan(&lock); e != nil || !lock {
		return maildelivery.Notice{}, e
	}
	// Expired transport intents never return to the queue. Bound recovery work per tick.
	if _, e = tx.ExecContext(ctx, `WITH changed AS(UPDATE confirmation.deliveries d SET state=CASE WHEN d.state='sending'THEN 'uncertain'ELSE 'blocked'END,error=CASE WHEN d.state='sending'THEN 'Worker lease expired after transport intent. Reconcile before any retry.'ELSE 'Worker lease expired before transport intent. Review before retrying.'END,lease_token=NULL,lease_until=NULL,revision=d.revision+1 WHERE notice_id IN(SELECT notice_id FROM confirmation.deliveries WHERE state IN('checking','sending')AND lease_until<clock_timestamp()ORDER BY lease_until LIMIT 100 FOR UPDATE SKIP LOCKED)RETURNING *)INSERT INTO confirmation.delivery_events(notice_id,campaign_id,attempt,action,state,requested_by,actor_label,reason,stage)SELECT notice_id,campaign_id,attempt,'lease_expired',state,actor_id,'Confirmation mail worker',error,'lease_recovery'FROM changed`); e != nil {
		return maildelivery.Notice{}, e
	}
	var active, recent int
	if e = tx.QueryRowContext(ctx, `SELECT(SELECT count(*)FROM confirmation.deliveries WHERE state IN('checking','sending')AND lease_until>clock_timestamp()),(SELECT count(*)FROM confirmation.delivery_events WHERE action='transport_intent'AND created_at>clock_timestamp()-interval '1 minute')`).Scan(&active, &recent); e != nil {
		return maildelivery.Notice{}, e
	}
	if active >= 3 || recent+active >= 60 {
		return maildelivery.Notice{}, tx.Commit()
	}
	var id, c int64
	e = tx.QueryRowContext(ctx, `SELECT d.notice_id,d.campaign_id FROM confirmation.deliveries d JOIN mail_queue.envelopes o ON o.id=d.notice_id WHERE d.state='queued'AND d.available_at<=clock_timestamp()AND o.state='prepared'ORDER BY d.available_at,d.notice_id FOR UPDATE OF d SKIP LOCKED LIMIT 1`).Scan(&id, &c)
	if e == sql.ErrNoRows {
		return maildelivery.Notice{}, tx.Commit()
	}
	if e != nil {
		return maildelivery.Notice{}, e
	}
	rows, e := deliveryRead(ctx, tx, c, []int64{id}, true)
	if e != nil {
		return maildelivery.Notice{}, e
	}
	if len(rows) != 1 || rows[0].Message == nil {
		return maildelivery.Notice{}, services.ErrConflict
	}
	n := rows[0]
	n.Lease, e = deliveryNonce()
	if e != nil {
		return n, e
	}
	n.Attempt++
	if _, e = tx.ExecContext(ctx, `UPDATE confirmation.deliveries SET state='checking',attempt=attempt+1,lease_token=$2,lease_until=clock_timestamp()+interval '90 seconds',revision=revision+1 WHERE notice_id=$1`, n.ID, n.Lease); e != nil {
		return n, e
	}
	if e = deliveryWorkerEvent(ctx, tx, n, "claimed", maildelivery.Outcome{State: "checking", Stage: "preflight", Message: "One lease reserved; no SMTP attempt has started."}); e != nil {
		return n, e
	}
	n.State = "checking"
	return n, tx.Commit()
}
func (r *ConfirmationMail) preflight(ctx context.Context, n maildelivery.Notice, config maildelivery.Config, body bool) error {
	tx, e := deliverySystemTx(ctx, r.db, n, "preflight")
	if e != nil {
		return e
	}
	defer tx.Rollback()
	a := models.StaffProfile{ID: n.ActorID, AuthVersion: n.AuthVersion, Role: "admin"}
	p, e := deliveryAccess(ctx, tx, a, n.CampaignID, true)
	if e != nil {
		return e
	}
	if e = deliveryLockInputs(ctx, tx, n.CampaignID, []int64{n.ID}); e != nil {
		return e
	}
	if e = deliveryConfigRevision(ctx, tx, config); e != nil {
		return e
	}
	var state, token, signature string
	var live bool
	// Outbox first: reset/withdraw cannot cross this committed intent unnoticed.
	if e = tx.QueryRowContext(ctx, `SELECT state FROM mail_queue.envelopes WHERE id=$1 FOR UPDATE`, n.ID).Scan(&state); e != nil {
		return e
	}
	if state != "prepared" {
		return services.ErrConflict
	}
	if e = tx.QueryRowContext(ctx, `SELECT state,coalesce(lease_token,''),config_signature,lease_until>clock_timestamp()AND cancel_requested_at IS NULL FROM confirmation.deliveries WHERE notice_id=$1 FOR UPDATE`, n.ID).Scan(&state, &token, &signature, &live); e != nil {
		return e
	}
	expected := "checking"
	if body {
		expected = "sending"
	}
	if !live || state != expected || token != n.Lease || signature != config.Signature || !config.Ready {
		return services.ErrConflict
	}
	fresh, e := deliveryRead(ctx, tx, n.CampaignID, []int64{n.ID}, true)
	if e != nil {
		return e
	}
	if len(fresh) != 1 || fresh[0].Message == nil || fresh[0].Message.Digest != n.Message.Digest || n.Message.Digest != maildelivery.Digest(n.Message.MIME) || !maildelivery.CompatibleWorkspace(*n.Message, config) {
		return services.ErrConflict
	}
	if e = deliveryDiagnostics(ctx, tx, n.CampaignID, p, fresh); e != nil {
		return e
	}
	if len(fresh[0].Diagnostics) > 0 {
		return deliveryWarning(fresh[0].Diagnostics)
	}
	if !body {
		if _, e = tx.ExecContext(ctx, `UPDATE confirmation.deliveries SET state='sending',intent_at=clock_timestamp(),revision=revision+1 WHERE notice_id=$1`, n.ID); e != nil {
			return e
		}
		if e = deliveryWorkerEvent(ctx, tx, n, "transport_intent", maildelivery.Outcome{State: "sending", Stage: "before_connect", Message: "One SMTP attempt authorized for the retained Message-ID and bytes. This is not server acceptance."}); e != nil {
			return e
		}
	} else {
		if e = deliveryWorkerEvent(ctx, tx, n, "body_started", maildelivery.Outcome{State: "sending", Stage: "body", Message: "Current task and lease rechecked before transferring the message body."}); e != nil {
			return e
		}
	}
	return tx.Commit()
}
func (r *ConfirmationMail) Begin(ctx context.Context, n maildelivery.Notice, c maildelivery.Config) error {
	return r.preflight(ctx, n, c, false)
}
func (r *ConfirmationMail) Body(ctx context.Context, n maildelivery.Notice, c maildelivery.Config) error {
	return r.preflight(ctx, n, c, true)
}
func (r *ConfirmationMail) Finish(ctx context.Context, n maildelivery.Notice, o maildelivery.Outcome) error {
	if o.State != "accepted" && o.State != "failed" && o.State != "uncertain" && o.State != "blocked" {
		return services.ErrInvalidFilter
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	tx, e := deliverySystemTx(ctx, r.db, n, "finish")
	if e != nil {
		return e
	}
	defer tx.Rollback()
	var remaining, limit int
	var deadline *time.Time
	if e = tx.QueryRowContext(ctx, `SELECT d.retry_remaining,d.retry_limit,box.response_due AT TIME ZONE 'America/New_York'FROM confirmation.deliveries d JOIN mail_queue.envelopes box ON box.id=d.notice_id WHERE d.notice_id=$1`, n.ID).Scan(&remaining, &limit, &deadline); e != nil {
		return e
	}
	action := "transport_outcome"
	next := time.Time{}
	state := o.State
	if maildelivery.TemporaryNonAcceptance(o) && remaining > 0 {
		next = time.Now().Add(maildelivery.RetryDelay(n.ID, n.Attempt, limit-remaining))
		if o.RetryNotBefore.After(next) {
			next = o.RetryNotBefore
		}
		if deadline != nil && next.Before(*deadline) {
			state = "queued"
			remaining--
			action = "retry_scheduled"
		} else {
			next = time.Time{}
			action = "retry_deadline"
		}
	} else if maildelivery.TemporaryNonAcceptance(o) && limit > 0 {
		action = "retry_exhausted"
	}
	var actualState string
	e = tx.QueryRowContext(ctx, `UPDATE confirmation.deliveries SET state=CASE WHEN cancel_requested_at IS NOT NULL AND $3 IN('blocked','failed','queued')THEN 'cancelled'ELSE $3 END,error=$4,accepted_at=CASE WHEN $3='accepted'THEN clock_timestamp()ELSE accepted_at END,resolution=CASE WHEN $3='accepted'THEN $9 ELSE resolution END,lease_token=NULL,lease_until=NULL,retry_remaining=$5,available_at=coalesce($6::timestamptz,available_at),last_code=$7,last_stage=$8,revision=revision+1 WHERE notice_id=$1 AND lease_token=$2 AND state IN('checking','sending')AND lease_until>clock_timestamp() RETURNING state`, n.ID, n.Lease, state, o.Message, remaining, deliveryScheduledValue(next), o.Code, o.Stage, map[bool]string{true: "sendgrid_api_accepted", false: "smtp_accepted"}[o.Provider == "sendgrid"]).Scan(&actualState)
	if e == sql.ErrNoRows {
		return services.ErrConflict
	}
	if e != nil {
		return e
	}
	if actualState == "cancelled" {
		action = "transport_outcome"
	}

	if e = deliveryWorkerEvent(ctx, tx, n, "transport_outcome", o); e != nil {
		return e
	}
	if action != "transport_outcome" {
		policy := maildelivery.Outcome{State: state, Code: o.Code, Stage: "retry_policy", Message: map[string]string{"retry_scheduled": "Confirmed temporary non-acceptance. One approved retry was scheduled; exact message bytes remain unchanged.", "retry_deadline": "A further retry would miss the response deadline. Staff attention is required.", "retry_exhausted": "The approved automatic retry budget is exhausted. Staff attention is required."}[action]}
		if e = deliveryWorkerEvent(ctx, tx, n, action, policy); e != nil {
			return e
		}
	}
	if _, e = tx.ExecContext(ctx, `SELECT mail_provider.reconcile($1)`, n.ID); e != nil {
		return e
	}
	return tx.Commit()
}
