package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"github.com/lib/pq"
	"gohst/app/finance"
	"gohst/app/models"
	"time"
)

type Financial struct{ db *sql.DB }

func NewFinancial(db *sql.DB) *Financial { return &Financial{db} }
func (r *Financial) Access(ctx context.Context, a models.StaffProfile, c int64) error {
	tx, e := beginTrackedTx(ctx, r.db, nil, a, "financial.access")
	if e != nil {
		return e
	}
	defer tx.Rollback()
	_, e = mediaAccess(ctx, tx, a, c, true)
	return e
}

const financialColumns = `o.id,coalesce(o.snapshot_id,0),coalesce(o.source_id,0),coalesce(o.statement_id,0),o.item_key,coalesce(o.campaign_id,0),coalesce(o.source_campaign_id,0),o.namespace,o.kind,o.external_id,o.target_kind,o.target_id,o.status,o.number,o.currency,o.amount::text,o.balance::text,o.requested_amount::text,coalesce(o.transaction_date::text,''),coalesce(o.due_date::text,''),o.observed_on::text,o.batch_key,o.party_ref,o.problem,coalesce(o.issuance_document_id,0)`

func scanFinancial(row scanner) (finance.Observation, error) {
	v := finance.Observation{}
	e := row.Scan(&v.ID, &v.SnapshotID, &v.SourceID, &v.StatementID, &v.ItemKey, &v.CampaignID, &v.SourceCampaignID, &v.Namespace, &v.Kind, &v.ExternalID, &v.TargetKind, &v.TargetID, &v.Status, &v.Number, &v.Currency, &v.Amount, &v.Balance, &v.Requested, &v.Date, &v.Due, &v.Observed, &v.BatchKey, &v.PartyRef, &v.Problem, &v.IssuanceDocumentID)
	return v, e
}

const statementColumns = `b.id,b.campaign_id,b.namespace,b.file_digest,b.document_id,b.file_id,b.observed_on::text,b.complete_history,b.fingerprint,b.baseline_fingerprint,b.request_key,b.state,b.reason,b.revision,b.created_by,trim(concat_ws(' ',actor.firstname,actor.lastname)),b.created_at,coalesce(trim(concat_ws(' ',editor.firstname,editor.lastname)),''),b.updated_at,b.is_deleted,b.source_kind,b.scope_hash,b.capture_scope,`
const statementJoins = ` FROM financial.statement_batches b JOIN users actor ON actor.id=b.created_by LEFT JOIN users editor ON editor.id=b.updated_by `

func scanStatement(row scanner) (finance.Statement, error) {
	v := finance.Statement{}
	var raw []byte
	e := row.Scan(&v.ID, &v.CampaignID, &v.Namespace, &v.FileDigest, &v.DocumentID, &v.FileID, &v.Observed, &v.Complete, &v.Fingerprint, &v.Baseline, &v.RequestKey, &v.State, &v.Reason, &v.Revision, &v.ActorID, &v.Actor, &v.CreatedAt, &v.UpdatedBy, &v.UpdatedAt, &v.Deleted, &v.SourceKind, &v.ScopeHash, &v.CaptureScope, &raw)
	if e == nil {
		e = json.Unmarshal(raw, &v.Rows)
	}
	return v, e
}
func financialInputTx(ctx context.Context, tx *sql.Tx, a models.StaffProfile, c int64, key string) (finance.Input, error) {
	out := finance.Input{Facts: []finance.Observation{}, Statements: []finance.Statement{}, Reviews: []finance.Review{}, Counts: map[string]int64{}, IdentityConflicts: map[string]bool{}}
	if e := libraryAccess(ctx, tx, a); e != nil {
		return out, e
	}
	var e error
	if c > 0 {
		out.Campaign, e = mediaAccess(ctx, tx, a, c, false)
		if e != nil {
			return out, e
		}
	}
	var counts []byte
	e = tx.QueryRowContext(ctx, `SELECT s.id,s.captured_at,s.counts FROM financial.snapshots s JOIN financial.import i ON i.snapshot_id=s.id`).Scan(&out.SnapshotID, &out.CapturedAt, &counts)
	if e != nil && e != sql.ErrNoRows {
		return out, e
	}
	if e == nil {
		if e = json.Unmarshal(counts, &out.Counts); e != nil {
			return out, e
		}
	}
	const active = `WITH active AS NOT MATERIALIZED(SELECT o.* FROM financial.active_observations o WHERE(o.snapshot_id=$2 OR o.statement_id IS NOT NULL OR o.issuance_document_id IS NOT NULL)),owned AS MATERIALIZED(SELECT DISTINCT namespace,kind,external_id FROM active WHERE ($1=0 OR campaign_id=$1) AND kind IN('invoice','bill') AND external_id<>'') `
	rows, e := tx.QueryContext(ctx, active+`SELECT `+financialColumns+` FROM active o WHERE $1=0 OR o.campaign_id=$1 OR o.campaign_id IS NULL AND EXISTS(SELECT 1 FROM owned k WHERE k.namespace=o.namespace AND(k.kind=o.kind AND k.external_id=o.external_id OR o.kind IN('payment','credit') AND k.kind=o.target_kind AND k.external_id=o.target_id)) ORDER BY o.id DESC LIMIT 20001`, c, out.SnapshotID)
	if e != nil {
		return out, e
	}
	for rows.Next() {
		v, err := scanFinancial(rows)
		if err != nil {
			e = err
			break
		}
		out.Facts = append(out.Facts, v)
	}
	if e == nil {
		e = rows.Err()
	}
	rows.Close()
	if e != nil {
		return out, e
	}
	if len(out.Facts) > finance.MaxFacts {
		return out, plannerProblem("More than 20,000 financial observations match. Open a single proposal or reconcile older evidence before expanding the interactive view.")
	}
	// Resolve identity conflicts across campaigns, even when the current view is scoped.
	rows, e = tx.QueryContext(ctx, active+`SELECT o.namespace,o.kind,o.external_id FROM active o JOIN owned k ON k.namespace=o.namespace AND k.kind=o.kind AND k.external_id=o.external_id WHERE o.status='confirmed' AND o.kind IN('invoice','bill') AND o.external_id<>'' GROUP BY o.namespace,o.kind,o.external_id HAVING count(DISTINCT o.campaign_id)>1`, c, out.SnapshotID)
	if e != nil {
		return out, e
	}
	for rows.Next() {
		var namespace, kind, id string
		if e = rows.Scan(&namespace, &kind, &id); e != nil {
			break
		}
		out.IdentityConflicts[finance.Key(namespace, kind, id)] = true
	}
	if e == nil {
		e = rows.Err()
	}
	rows.Close()
	if e != nil {
		return out, e
	}
	if e = tx.QueryRowContext(ctx, `SELECT count(*) FROM financial.observations WHERE snapshot_id=$1 AND campaign_id IS NULL`, out.SnapshotID).Scan(&out.Unassigned); e != nil {
		return out, e
	}
	rows, e = tx.QueryContext(ctx, `SELECT `+statementColumns+`CASE WHEN b.state='confirmed' AND NOT b.is_deleted THEN coalesce((SELECT jsonb_agg(jsonb_build_object('kind',x->>'kind','external_id',x->>'external_id','target_kind',x->>'target_kind','target_id',x->>'target_id')) FROM jsonb_array_elements(b.payload)x),'[]') ELSE '[]' END`+statementJoins+`WHERE($1=0 OR b.campaign_id=$1) ORDER BY b.id DESC LIMIT 1001`, c)
	if e != nil {
		return out, e
	}
	for rows.Next() {
		v, err := scanStatement(rows)
		if err != nil {
			e = err
			break
		}
		out.Statements = append(out.Statements, v)
	}
	if e == nil {
		e = rows.Err()
	}
	rows.Close()
	if e != nil {
		return out, e
	}
	if len(out.Statements) > 1000 {
		return out, plannerProblem("This view exceeds 1,000 statement batches. Open one proposal.")
	}
	rows, e = tx.QueryContext(ctx, `SELECT r.campaign_id,r.document_key,r.fingerprint,r.state,r.reason,r.revision,trim(concat_ws(' ',u.firstname,u.lastname)),coalesce(r.updated_at,r.created_at) FROM financial.reviews r JOIN users u ON u.id=coalesce(r.updated_by,r.created_by) WHERE($1=0 OR r.campaign_id=$1) ORDER BY r.document_key`, c)
	if e != nil {
		return out, e
	}
	for rows.Next() {
		v := finance.Review{}
		if e = rows.Scan(&v.CampaignID, &v.Key, &v.Fingerprint, &v.State, &v.Reason, &v.Revision, &v.Actor, &v.UpdatedAt); e != nil {
			break
		}
		out.Reviews = append(out.Reviews, v)
	}
	if e == nil {
		e = rows.Err()
	}
	rows.Close()
	if e != nil {
		return out, e
	}
	var alias sql.NullString
	e = tx.QueryRowContext(ctx, `SELECT 'qbo:'||environment||':'||realm_id FROM financial.quickbooks_connection WHERE id AND legacy_alias AND NOT is_deleted`).Scan(&alias)
	if e != nil && e != sql.ErrNoRows {
		return out, e
	}
	if alias.Valid {
		for i := range out.Statements {
			if out.Statements[i].Namespace == "legacy-quickbooks" {
				out.Statements[i].Namespace = alias.String
			}
		}
	}
	if key != "" {
		ids := []int64{}
		for _, v := range out.Facts {
			match := finance.Key(v.Namespace, v.Kind, v.ExternalID) == key || v.TargetID != "" && finance.Key(v.Namespace, v.TargetKind, v.TargetID) == key
			if match && len(ids) < 100 {
				ids = append(ids, v.ID)
			}
		}
		if len(ids) > 0 {
			rows, e = tx.QueryContext(ctx, `SELECT id,details FROM financial.observations WHERE id=ANY($1)`, pq.Array(ids))
			if e != nil {
				return out, e
			}
			details := map[int64]json.RawMessage{}
			for rows.Next() {
				var id int64
				var raw []byte
				if e = rows.Scan(&id, &raw); e != nil {
					break
				}
				details[id] = json.RawMessage(raw)
			}
			if e == nil {
				e = rows.Err()
			}
			rows.Close()
			if e != nil {
				return out, e
			}
			for i := range out.Facts {
				out.Facts[i].Details = details[out.Facts[i].ID]
			}
		}
	}
	return out, nil
}
func (r *Financial) Input(ctx context.Context, a models.StaffProfile, c int64, key string) (finance.Input, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	tx, e := beginTrackedTx(ctx, r.db, &sql.TxOptions{Isolation: sql.LevelRepeatableRead}, a, "financial.input")
	if e != nil {
		return finance.Input{}, e
	}
	defer tx.Rollback()
	return financialInputTx(ctx, tx, a, c, key)
}
func (r *Financial) Statement(ctx context.Context, a models.StaffProfile, c, id int64) (finance.Statement, error) {
	tx, e := beginTrackedTx(ctx, r.db, nil, a, "financial.statement")
	if e != nil {
		return finance.Statement{}, e
	}
	defer tx.Rollback()
	if _, e = mediaAccess(ctx, tx, a, c, false); e != nil {
		return finance.Statement{}, e
	}
	v, e := scanStatement(tx.QueryRowContext(ctx, `SELECT `+statementColumns+`b.payload`+statementJoins+`WHERE b.campaign_id=$1 AND b.id=$2`, c, id))
	if e != nil {
		return v, e
	}
	in, e := financialInputTx(ctx, tx, a, c, "")
	if e != nil {
		return v, e
	}
	previewStatement(in, &v)
	return v, nil
}

func previewStatement(in finance.Input, b *finance.Statement) {
	report := finance.Reconcile(in, finance.Query{Page: 1})
	b.Stale = b.State == "draft" && report.Fingerprint != b.Baseline
	if b.State == "draft" && b.SourceKind == "quickbooks" {
		excluded := map[int64]bool{}
		for i := range in.Statements {
			old := &in.Statements[i]
			if old.State == "confirmed" && !old.Deleted && old.SourceKind == "quickbooks" && old.Namespace == b.Namespace && old.ScopeHash == b.ScopeHash {
				excluded[old.ID] = true
				old.Deleted = true
			}
		}
		kept := []finance.Observation{}
		for _, v := range in.Facts {
			if !excluded[v.StatementID] {
				kept = append(kept, v)
			}
		}
		in.Facts = kept
	}
	if b.State == "draft" {
		for i, v := range b.Rows {
			v.ID = 1000000000000000 + int64(i)
			v.StatementID = b.ID
			in.Facts = append(in.Facts, v)
		}
		copy := *b
		copy.State = "confirmed"
		in.Statements = append(in.Statements, copy)
		report = finance.Reconcile(in, finance.Query{Page: 1})
	}
	b.Impact = &finance.StatementImpact{Documents: report.DocumentCount, Unapplied: report.UnappliedCount, Totals: report.Totals}
	for _, v := range report.Matching {
		if v.Status == "reconciled" {
			b.Impact.Reconciled++
		} else {
			b.Impact.NeedsReview++
		}
	}
}
func (r *Financial) Source(ctx context.Context, a models.StaffProfile, id int64) ([]byte, error) {
	tx, e := beginTrackedTx(ctx, r.db, nil, a, "financial.source")
	if e != nil {
		return nil, e
	}
	defer tx.Rollback()
	if e = libraryAccess(ctx, tx, a); e != nil {
		return nil, e
	}
	var raw []byte
	e = tx.QueryRowContext(ctx, `SELECT data FROM financial.source WHERE source_table='quickbooks_export' AND source_id=$1 AND snapshot_id=(SELECT snapshot_id FROM financial.import)`, id).Scan(&raw)
	return raw, e
}
