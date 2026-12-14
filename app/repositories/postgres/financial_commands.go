package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"github.com/lib/pq"
	"gohst/app/finance"
	"gohst/app/models"
	"gohst/app/services"
)

func financialLock(ctx context.Context, tx *sql.Tx, c int64) error {
	_, e := tx.ExecContext(ctx, `SET LOCAL lock_timeout='5s'`)
	if e == nil {
		_, e = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock_shared(617230489),pg_advisory_xact_lock(hashtextextended('financial:'||$1::bigint::text,617230488))`, c)
	}
	return e
}
func (r *Financial) Draft(ctx context.Context, a models.StaffProfile, c int64, v finance.Statement, file models.FlightAsset) (finance.Statement, error) {
	tx, e := beginTrackedTx(ctx, r.db, nil, a, "financial.statement.preview")
	if e != nil {
		return v, e
	}
	defer tx.Rollback()
	if e = financialLock(ctx, tx, c); e != nil {
		return v, e
	}
	if _, e = mediaAccess(ctx, tx, a, c, true); e != nil {
		return v, e
	}
	if v.SourceKind == "" {
		v.SourceKind = "csv"
	}
	if len(v.CaptureScope) == 0 {
		v.CaptureScope = json.RawMessage(`{}`)
	}
	var canonical string
	if e = tx.QueryRowContext(ctx, `SELECT coalesce((SELECT 'qbo:'||environment||':'||realm_id FROM financial.quickbooks_connection WHERE id AND legacy_alias AND NOT is_deleted AND $1='legacy-quickbooks'),$1)`, v.Namespace).Scan(&canonical); e != nil {
		return v, e
	}
	v.Namespace = canonical
	for i := range v.Rows {
		v.Rows[i].Namespace = canonical
	}
	previous, err := scanStatement(tx.QueryRowContext(ctx, `SELECT `+statementColumns+`b.payload`+statementJoins+`WHERE b.campaign_id=$1 AND b.namespace=$2 AND b.file_digest=$3 AND b.observed_on=$4::date AND b.complete_history=$5 AND b.state<>'cancelled'`, c, v.Namespace, v.FileDigest, v.Observed, v.Complete))
	if err == nil {
		if previous.ActorID != a.ID && previous.State == "draft" {
			return v, services.ErrConflict
		}
		return previous, nil
	}
	if err != sql.ErrNoRows {
		return v, err
	}
	in, e := financialInputTx(ctx, tx, a, c, "")
	if e != nil {
		return v, e
	}
	if len(in.Facts)+len(v.Rows) > finance.MaxFacts {
		return v, plannerProblem("This statement would exceed 20,000 proposal observations. Reconcile a smaller scope first.")
	}
	v.Baseline = finance.Reconcile(in, finance.Query{Page: 1}).Fingerprint
	// A stable provider identity already assigned elsewhere cannot be silently moved.
	targets := []map[string]string{}
	for _, row := range v.Rows {
		kind, id := row.Kind, row.ExternalID
		if kind == "payment" || kind == "credit" {
			kind = row.TargetKind
			id = row.TargetID
		}
		if id != "" {
			targets = append(targets, map[string]string{"kind": kind, "id": id})
		}
	}
	raw, _ := json.Marshal(targets)
	var conflict bool
	e = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM jsonb_to_recordset($1) AS x(kind text,id text) JOIN financial.active_observations o ON o.namespace=$2 AND o.kind=x.kind AND o.external_id=x.id LEFT JOIN financial.statement_batches b ON b.id=o.statement_id WHERE o.campaign_id<>$3 AND(o.snapshot_id=(SELECT snapshot_id FROM financial.import) OR b.state='confirmed' AND NOT b.is_deleted OR o.issuance_document_id IS NOT NULL))`, string(raw), v.Namespace, c).Scan(&conflict)
	if e != nil {
		return v, e
	}
	if conflict {
		return v, plannerProblem("A supplied provider document ID is already attributed to another proposal. Correct the IDs or ledger namespace before importing.")
	}
	v.Fingerprint = finance.Hash([]any{v.CampaignID, v.Namespace, v.FileDigest, v.Observed, v.Complete, v.Rows, v.Baseline})
	v.ActorID = a.ID
	document, e := changeDocumentTx(ctx, tx, a, c, 0, 0, "create", models.DocumentChange{RequestKey: v.RequestKey, Title: "Reconciliation statement: " + finance.Safe(file.Name, 80), File: &file})
	if e != nil {
		return v, e
	}
	v.DocumentID = document.ID
	v.FileID = document.File.ID
	payload, _ := json.Marshal(v.Rows)
	if e = tx.QueryRowContext(ctx, `INSERT INTO financial.statement_batches(campaign_id,namespace,file_digest,document_id,file_id,observed_on,complete_history,payload,fingerprint,baseline_fingerprint,request_key,created_by,source_kind,scope_hash,capture_scope)VALUES($1,$2,$3,$4,$5,$6::date,$7,$8,$9,$10,$11,$12,$13,$14,$15)RETURNING id`, c, v.Namespace, v.FileDigest, v.DocumentID, v.FileID, v.Observed, v.Complete, string(payload), v.Fingerprint, v.Baseline, v.RequestKey, a.ID, v.SourceKind, v.ScopeHash, string(v.CaptureScope)).Scan(&v.ID); e != nil {
		return v, e
	}
	v, e = scanStatement(tx.QueryRowContext(ctx, `SELECT `+statementColumns+`b.payload`+statementJoins+`WHERE b.id=$1`, v.ID))
	if e != nil {
		return v, e
	}
	previewStatement(in, &v)
	return v, tx.Commit()
}
func insertStatementFacts(ctx context.Context, tx *sql.Tx, b finance.Statement) error {
	copy, e := tx.PrepareContext(ctx, pq.CopyInSchema("financial", "observations", "statement_id", "item_key", "campaign_id", "source_campaign_id", "namespace", "kind", "external_id", "target_kind", "target_id", "status", "number", "currency", "amount", "balance", "requested_amount", "transaction_date", "due_date", "observed_on", "batch_key", "party_ref", "problem", "details"))
	if e != nil {
		return e
	}
	defer copy.Close()
	nullable := func(s string) any {
		if s == "" {
			return nil
		}
		return s
	}
	for _, v := range b.Rows {
		if _, e = copy.ExecContext(ctx, b.ID, v.ItemKey, b.CampaignID, b.CampaignID, b.Namespace, v.Kind, v.ExternalID, v.TargetKind, v.TargetID, v.Status, v.Number, v.Currency, v.Amount, v.Balance, v.Requested, nullable(v.Date), nullable(v.Due), b.Observed, v.BatchKey, v.PartyRef, v.Problem, string(v.Details)); e != nil {
			return e
		}
	}
	if _, e = copy.ExecContext(ctx); e != nil {
		return e
	}
	return copy.Close()
}

func (r *Financial) Command(ctx context.Context, a models.StaffProfile, c int64, command finance.Command) error {
	tx, e := beginTrackedTx(ctx, r.db, nil, a, "financial."+command.Action)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if e = financialLock(ctx, tx, c); e != nil {
		return e
	}
	if _, e = mediaAccess(ctx, tx, a, c, true); e != nil {
		return e
	}
	if command.Action == "review" {
		in, err := financialInputTx(ctx, tx, a, c, "")
		if err != nil {
			return err
		}
		report := finance.Reconcile(in, finance.Query{Page: 1, Key: command.Key})
		if report.Detail == nil {
			return services.ErrNotFound
		}
		if report.Detail.Fingerprint != command.Fingerprint {
			return services.ErrConflict
		}
		var revision int64
		e = tx.QueryRowContext(ctx, `SELECT revision FROM financial.reviews WHERE campaign_id=$1 AND document_key=$2 FOR UPDATE`, c, command.Key).Scan(&revision)
		if e != nil && e != sql.ErrNoRows {
			return e
		}
		if revision != command.Revision {
			return services.ErrConflict
		}
		_, e = tx.ExecContext(ctx, `INSERT INTO financial.reviews(campaign_id,document_key,fingerprint,state,reason,created_by,updated_by)VALUES($1,$2,$3,$4,$5,$6,$6) ON CONFLICT(campaign_id,document_key)DO UPDATE SET fingerprint=excluded.fingerprint,state=excluded.state,reason=excluded.reason,revision=financial.reviews.revision+1,updated_by=$6,updated_at=clock_timestamp()`, c, command.Key, command.Fingerprint, command.State, command.Reason, a.ID)
		if e != nil {
			return e
		}
		return tx.Commit()
	}
	b, e := scanStatement(tx.QueryRowContext(ctx, `SELECT `+statementColumns+`b.payload`+statementJoins+`WHERE b.campaign_id=$1 AND b.id=$2 FOR UPDATE OF b`, c, command.StatementID))
	if e != nil {
		return e
	}
	if command.Action == "confirm" && b.State == "confirmed" && b.ActorID == a.ID && b.Fingerprint == command.Fingerprint && b.Revision == command.Revision+1 && b.Reason == command.Reason {
		return tx.Commit()
	}
	if b.Revision != command.Revision || b.Fingerprint != command.Fingerprint {
		return services.ErrConflict
	}
	switch command.Action {
	case "confirm":
		if b.State != "draft" || b.ActorID != a.ID || b.Deleted {
			return services.ErrConflict
		}
		in, err := financialInputTx(ctx, tx, a, c, "")
		if err != nil {
			return err
		}
		if finance.Reconcile(in, finance.Query{Page: 1}).Fingerprint != b.Baseline {
			return plannerProblem("Financial evidence changed after this preview. Cancel this draft and upload again to review the current reconciliation.")
		}
		if e = financialIdentityCheck(ctx, tx, c, b); e != nil {
			return e
		}
		if b.SourceKind == "quickbooks" {
			if _, e = tx.ExecContext(ctx, `UPDATE financial.statement_batches SET is_deleted=true,reason=$4,revision=revision+1 WHERE campaign_id=$1 AND namespace=$2 AND scope_hash=$3 AND source_kind='quickbooks' AND state='confirmed' AND NOT is_deleted AND id<>$5`, c, b.Namespace, b.ScopeHash, fmt.Sprintf("Superseded by reviewed QuickBooks capture #%d", b.ID), b.ID); e != nil {
				return e
			}
		}
		if e = insertStatementFacts(ctx, tx, b); e != nil {
			return e
		}
		_, e = tx.ExecContext(ctx, `UPDATE financial.statement_batches SET state='confirmed',reason=$2,revision=revision+1 WHERE id=$1`, b.ID, command.Reason)
	case "cancel":
		if b.State != "draft" || b.ActorID != a.ID {
			return services.ErrConflict
		}
		_, e = tx.ExecContext(ctx, `UPDATE financial.statement_batches SET state='cancelled',reason=$2,revision=revision+1 WHERE id=$1`, b.ID, command.Reason)
	case "exclude", "restore":
		if b.State != "confirmed" || b.Deleted != (command.Action == "restore") {
			return services.ErrConflict
		}
		_, e = tx.ExecContext(ctx, `UPDATE financial.statement_batches SET is_deleted=$2,reason=$3,revision=revision+1 WHERE id=$1`, b.ID, command.Action == "exclude", command.Reason)
	default:
		return fmt.Errorf("unsupported financial command")
	}
	if e != nil {
		return e
	}
	return tx.Commit()
}

func financialIdentityCheck(ctx context.Context, tx *sql.Tx, c int64, b finance.Statement) error {
	targets := []map[string]string{}
	keys := []string{}
	for _, v := range b.Rows {
		kind, id := v.Kind, v.ExternalID
		if kind == "payment" || kind == "credit" {
			kind = v.TargetKind
			id = v.TargetID
		}
		if id != "" {
			targets = append(targets, map[string]string{"kind": kind, "id": id})
			keys = append(keys, finance.Key(b.Namespace, kind, id))
		}
	}
	if _, e := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended(id,617230490)) FROM(SELECT DISTINCT unnest($1::text[]) id ORDER BY 1)s`, pq.Array(keys)); e != nil {
		return e
	}
	raw, _ := json.Marshal(targets)
	var other bool
	e := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM jsonb_to_recordset($1) AS x(kind text,id text) JOIN financial.active_observations o ON o.namespace=$2 AND o.kind=x.kind AND o.external_id=x.id LEFT JOIN financial.statement_batches b ON b.id=o.statement_id WHERE o.campaign_id<>$3 AND(o.snapshot_id=(SELECT snapshot_id FROM financial.import) OR b.state='confirmed' AND NOT b.is_deleted OR o.issuance_document_id IS NOT NULL))`, string(raw), b.Namespace, c).Scan(&other)
	if e != nil {
		return e
	}
	if other {
		return services.ErrConflict
	}
	return nil
}
