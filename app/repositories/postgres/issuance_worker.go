package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"gohst/app/finance"
	"gohst/app/issuance"
	"gohst/app/models"
	"gohst/app/recordaudit"
	"gohst/app/services"
	"strings"
)

func (r *Issuance) Claim(ctx context.Context) (issuance.Document, error) {
	ctx = recordaudit.WithSystem(ctx, "issuance.worker", 0)
	tx, e := beginTrackedTx(ctx, r.db, nil, nil, "issuance.Claim")
	if e != nil {
		return issuance.Document{}, e
	}
	defer tx.Rollback()
	// Never automatically retry an expired transport intent.
	_, e = tx.ExecContext(ctx, `UPDATE financial.issuance_documents SET state=CASE WHEN first_intent_at IS NULL THEN 'blocked' ELSE 'uncertain' END,error=CASE WHEN first_intent_at IS NULL THEN 'Worker stopped before a dispatch intent. Verify and reauthorize.' ELSE 'Worker stopped after a dispatch intent; provider outcome is uncertain. Use recovery.' END,lease_until=NULL,lease_token=NULL WHERE state IN('checking','sending') AND lease_until<clock_timestamp()`)
	if e != nil {
		return issuance.Document{}, e
	}
	d, e := scanIssuanceDocument(tx.QueryRowContext(ctx, `SELECT `+issuanceDocumentColumns+`d.snapshot,d.payload FROM financial.issuance_documents d JOIN financial.issuance_batches b ON b.id=d.batch_id WHERE d.state='queued' AND b.state='approved' AND NOT EXISTS(SELECT 1 FROM financial.issuance_dependencies x JOIN financial.issuance_documents i ON i.id=x.invoice_id WHERE x.document_id=d.id AND i.state<>'accepted') ORDER BY d.id FOR UPDATE OF d SKIP LOCKED LIMIT 1`))
	if e == sql.ErrNoRows {
		return issuance.Document{}, tx.Commit()
	}
	if e != nil {
		return d, e
	}
	lease, e := issuanceNonce()
	if e != nil {
		return d, e
	}
	_, e = tx.ExecContext(ctx, `UPDATE financial.issuance_documents SET state='checking',lease_token=$2,lease_until=clock_timestamp()+interval '120 seconds' WHERE id=$1`, d.ID, lease)
	if e != nil {
		return d, e
	}
	d.Lease = lease
	d.State = "checking"
	return d, tx.Commit()
}
func (r *Issuance) BeginDispatch(ctx context.Context, d issuance.Document) error {
	ctx = recordaudit.WithSystem(ctx, "issuance.dispatch", d.ActorID)
	tx, e := beginTrackedTx(ctx, r.db, nil, nil, "issuance.Intent")
	if e != nil {
		return e
	}
	defer tx.Rollback()
	actor := models.StaffProfile{ID: d.ActorID, AuthVersion: d.AuthVersion, Role: "admin"}
	if e = libraryAccess(ctx, tx, actor); e != nil {
		return e
	}
	var valid bool
	e = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM financial.quickbooks_connection WHERE realm_id=$1 AND environment=$2 AND config_fingerprint=$3 AND NOT is_deleted)`, d.Connection.Realm, d.Connection.Environment, d.Connection.Signature).Scan(&valid)
	if e != nil {
		return e
	}
	if !valid {
		return services.ErrConflict
	}
	docs, e := issuanceDocsTx(ctx, tx, d.BatchID, false)
	if e != nil {
		return e
	}
	check, e := latestIssuanceCheckTx(ctx, tx, d.BatchID)
	if e != nil {
		return e
	}
	if !validIssuanceCheck(check, docs) {
		return plannerProblem("Provider verification expired or changed. Verify and reauthorize the remaining frozen documents.")
	}
	result, e := tx.ExecContext(ctx, `UPDATE financial.issuance_documents SET state='sending',first_intent_at=coalesce(first_intent_at,clock_timestamp()),error='' WHERE id=$1 AND state='checking' AND lease_token=$2 AND lease_until>clock_timestamp()`, d.ID, d.Lease)
	if e != nil {
		return e
	}
	n, _ := result.RowsAffected()
	if n != 1 {
		return services.ErrConflict
	}
	if e = appendIssuanceAttempt(ctx, tx, d.CampaignID, d.ID, d.ActorID, "dispatch_intent", "sending", "Frozen request ID/body reserved for one provider POST; this is not provider acceptance.", issuance.Result{}); e != nil {
		return e
	}
	return tx.Commit()
}
func acceptedIssuanceFactTx(ctx context.Context, tx *sql.Tx, d issuance.Document, result issuance.Result) error {
	entity, e := issuance.Decode(result.Entity)
	if e != nil {
		return e
	}
	balance := result.Balance
	var value any
	if balance != nil {
		value = *balance
	}
	details, e := json.Marshal(map[string]any{"source": "Matched native QuickBooks issuance", "issuance_document_id": d.ID, "provider_entity": entity})
	if e != nil {
		return e
	}
	_, e = tx.ExecContext(ctx, `INSERT INTO financial.observations(issuance_document_id,item_key,campaign_id,source_campaign_id,namespace,kind,external_id,target_kind,status,number,currency,amount,balance,transaction_date,due_date,observed_on,details)VALUES($1,$2,$3,$3,$4,$5,$6,$5,'confirmed',$7,'USD',$8,$9,$10::date,$10::date,(clock_timestamp() AT TIME ZONE 'UTC')::date,$11)ON CONFLICT(issuance_document_id)WHERE issuance_document_id IS NOT NULL DO NOTHING`, d.ID, "issuance:"+d.RequestID, d.CampaignID, d.Connection.Namespace(), d.Kind, result.ProviderID, d.Number, d.Group.Total, value, d.Group.Date, string(details))
	return e
}
func finishIssuanceTx(ctx context.Context, tx *sql.Tx, d issuance.Document, result issuance.Result, action string, actor int64) error {
	if result.State != "accepted" && result.State != "rejected" && result.State != "blocked" && result.State != "uncertain" {
		return services.ErrInvalidFilter
	}
	if d.ReplayCount > 0 && (result.State == "rejected" || result.State == "blocked") {
		result.State = "uncertain"
		result.Message = "Replay did not confirm creation. The original provider outcome remains uncertain; use read-only recovery."
	}
	if result.State == "accepted" {
		entity, e := issuance.Decode(result.Entity)
		if e != nil {
			return e
		}
		if e = issuance.Match(d, entity); e != nil {
			return e
		}
	}
	var outcome string
	var updated int64
	e := tx.QueryRowContext(ctx, `UPDATE financial.issuance_documents SET state=$3,provider_id=CASE WHEN $3='accepted' THEN $4 ELSE provider_id END,error=CASE WHEN $3='accepted' THEN '' ELSE $5 END,lease_token=NULL,lease_until=NULL WHERE id=$1 AND lease_token=$2 AND state IN('checking','sending') RETURNING state,id`, d.ID, d.Lease, result.State, result.ProviderID, finance.Safe(result.Message, 1000)).Scan(&outcome, &updated)
	if e == sql.ErrNoRows {
		return services.ErrConflict
	}
	if e != nil {
		return e
	}
	if e = appendIssuanceAttempt(ctx, tx, d.CampaignID, d.ID, actor, action, outcome, result.Message, result); e != nil {
		return e
	}
	if outcome == "accepted" {
		return acceptedIssuanceFactTx(ctx, tx, d, result)
	}
	return nil
}
func (r *Issuance) Finish(ctx context.Context, d issuance.Document, result issuance.Result, action string) error {
	ctx = recordaudit.WithSystem(ctx, "issuance.worker", d.ActorID)
	tx, e := beginTrackedTx(ctx, r.db, nil, nil, "issuance.Result")
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if e = finishIssuanceTx(ctx, tx, d, result, action, d.ActorID); e != nil {
		return e
	}
	return tx.Commit()
}
func (r *Issuance) RecordLookup(ctx context.Context, a models.StaffProfile, c int64, d issuance.Document, result issuance.Result, reason string) error {
	tx, e := beginTrackedTx(ctx, r.db, nil, a, "issuance.Recovery")
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if _, e = mediaAccess(ctx, tx, a, c, true); e != nil {
		return e
	}
	var state string
	var revision int64
	e = tx.QueryRowContext(ctx, `SELECT state,revision FROM financial.issuance_documents WHERE id=$1 AND campaign_id=$2 FOR UPDATE`, d.ID, c).Scan(&state, &revision)
	if e != nil {
		return e
	}
	if revision != d.Revision || state == "accepted" || state == "cancelled" || state == "checking" || state == "sending" {
		return services.ErrConflict
	}
	outcome := "unresolved"
	if result.LookupEmpty {
		outcome = "not_found"
	}
	if result.State == "accepted" {
		entity, e := issuance.Decode(result.Entity)
		if e != nil {
			return e
		}
		if e = issuance.Match(d, entity); e != nil {
			return e
		}
		outcome = "accepted"
		_, e = tx.ExecContext(ctx, `UPDATE financial.issuance_documents SET state='accepted',provider_id=$2,error='',lease_until=NULL,lease_token=NULL,updated_by=$3 WHERE id=$1`, d.ID, result.ProviderID, a.ID)
		if e != nil {
			return e
		}
		if e = acceptedIssuanceFactTx(ctx, tx, d, result); e != nil {
			return e
		}
	}
	message := strings.TrimSpace(reason) + " · " + result.Message
	if e = appendIssuanceAttempt(ctx, tx, c, d.ID, a.ID, "lookup", outcome, message, result); e != nil {
		return e
	}
	return tx.Commit()
}
