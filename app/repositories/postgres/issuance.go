package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"github.com/lib/pq"
	"gohst/app/issuance"
	"gohst/app/models"
	"gohst/app/services"
	"strconv"
	"time"
)

type Issuance struct{ db *sql.DB }

func NewIssuance(db *sql.DB) *Issuance { return &Issuance{db} }
func issuanceInputTx(ctx context.Context, tx *sql.Tx, a models.StaffProfile, c int64, co issuance.Connection) (issuance.Input, error) {
	in := issuance.Input{Connection: co, Mapping: issuance.Mapping{Namespace: co.Namespace(), Vendors: map[int64]string{}, InvoicePrefix: "DOA-I-", BillPrefix: "DOA-B-"}, Claims: map[string]int64{}, PriorInvoices: map[string][]string{}, Parties: []issuance.Party{}}
	var e error
	in.Preparation, e = preparationInputTx(ctx, tx, a, c)
	if e != nil {
		return in, e
	}
	if co.Ready {
		if e = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM financial.quickbooks_connection WHERE realm_id=$1 AND environment=$2 AND config_fingerprint=$3 AND NOT is_deleted)`, co.Realm, co.Environment, co.Signature).Scan(&in.Connection.Ready); e != nil {
			return in, e
		}
	}
	var raw []byte
	var revision int64
	e = tx.QueryRowContext(ctx, `SELECT configuration,revision FROM financial.issuance_mappings WHERE campaign_id=$1`, c).Scan(&raw, &revision)
	if e != nil && e != sql.ErrNoRows {
		return in, e
	}
	if e == nil {
		if e = json.Unmarshal(raw, &in.Mapping); e != nil {
			return in, e
		}
		in.Mapping.Revision = revision
	}
	if in.Mapping.Vendors == nil {
		in.Mapping.Vendors = map[int64]string{}
	}
	ids := []int64{}
	seen := map[int64]bool{}
	vendors := map[int64]bool{}
	add := func(id int64) {
		if id > 0 && !seen[id] {
			ids = append(ids, id)
			seen[id] = true
		}
	}
	add(in.Preparation.Billing.Campaign.AgencyID)
	for _, l := range in.Preparation.Billing.Source.Lines {
		add(l.VendorID)
		vendors[l.VendorID] = true
	}
	rows, e := tx.QueryContext(ctx, `SELECT c.id,c.name,coalesce(r.data->>'quickbooksCompanyId','') FROM crm.companies c `+preparationAgencyJoin+`WHERE c.id=ANY($1) ORDER BY c.id`, pq.Array(ids))
	if e != nil {
		return in, e
	}
	for rows.Next() {
		p := issuance.Party{}
		if e = rows.Scan(&p.ID, &p.Name, &p.LegacyReference); e != nil {
			break
		}
		p.Customer = p.ID == in.Preparation.Billing.Campaign.AgencyID
		p.Vendor = vendors[p.ID]
		in.Parties = append(in.Parties, p)
	}
	if e == nil {
		e = rows.Err()
	}
	rows.Close()
	if e != nil {
		return in, e
	}
	if e = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM financial.source WHERE snapshot_id=$1 AND source_table='quickbooks_export' AND data->>'proposalId'=$2)`, in.Preparation.SnapshotID, strconv.FormatInt(c, 10)).Scan(&in.LegacyBlocked); e != nil {
		return in, e
	}
	rows, e = tx.QueryContext(ctx, `SELECT claim_key,document_id FROM financial.issuance_claims WHERE campaign_id=$1 AND namespace=$2 AND NOT is_deleted ORDER BY claim_key LIMIT 100001`, c, co.Namespace())
	if e != nil {
		return in, e
	}
	for rows.Next() {
		var key string
		var id int64
		if e = rows.Scan(&key, &id); e != nil {
			break
		}
		in.Claims[key] = id
	}
	if e == nil {
		e = rows.Err()
	}
	rows.Close()
	if e != nil {
		return in, e
	}
	if len(in.Claims) > 100000 {
		return in, fmt.Errorf("More than 100,000 retained issuance claims; use historical reconciliation before expanding this proposal")
	}
	rows, e = tx.QueryContext(ctx, `SELECT d.doc_number,d.snapshot->'events' FROM financial.issuance_documents d WHERE d.campaign_id=$1 AND d.namespace=$2 AND d.kind='invoice' AND d.state='accepted' ORDER BY d.id LIMIT 10001`, c, co.Namespace())
	if e != nil {
		return in, e
	}
	count := 0
	for rows.Next() {
		var number string
		var data []byte
		if e = rows.Scan(&number, &data); e != nil {
			break
		}
		events := []string{}
		if e = json.Unmarshal(data, &events); e != nil {
			break
		}
		for _, key := range events {
			in.PriorInvoices[key] = append(in.PriorInvoices[key], number)
		}
		count++
	}
	if e == nil {
		e = rows.Err()
	}
	rows.Close()
	if e != nil {
		return in, e
	}
	if count > 10000 {
		return in, fmt.Errorf("More than 10,000 accepted invoices; use scoped historical reconciliation")
	}
	return in, nil
}
func (r *Issuance) Input(ctx context.Context, a models.StaffProfile, c int64, co issuance.Connection) (issuance.Input, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	tx, e := beginTrackedTx(ctx, r.db, &sql.TxOptions{Isolation: sql.LevelRepeatableRead}, a, "issuance.Input")
	if e != nil {
		return issuance.Input{}, e
	}
	defer tx.Rollback()
	return issuanceInputTx(ctx, tx, a, c, co)
}

const issuanceBatchColumns = `b.id,b.campaign_id,b.namespace,b.realm_id,b.environment,b.company,b.config_fingerprint,b.input_hash,b.selection_hash,b.request_key,b.snapshot,b.state,b.reason,b.revision,b.created_at,trim(concat_ws(' ',u.firstname,u.lastname))`

func scanIssuanceBatch(row scanner) (issuance.Batch, error) {
	b := issuance.Batch{}
	var namespace string
	var raw []byte
	e := row.Scan(&b.ID, &b.CampaignID, &namespace, &b.Connection.Realm, &b.Connection.Environment, &b.Connection.Company, &b.Connection.Signature, &b.InputHash, &b.SelectionHash, &b.RequestKey, &raw, &b.State, &b.Reason, &b.Revision, &b.CreatedAt, &b.Actor)
	if e == nil {
		var snapshot struct {
			Mapping issuance.Mapping `json:"mapping"`
		}
		e = json.Unmarshal(raw, &snapshot)
		b.Mapping = snapshot.Mapping
	}
	return b, e
}

const issuanceDocumentColumns = `d.id,d.batch_id,d.campaign_id,d.kind,d.doc_number,d.payload_digest,d.request_id,d.state,d.provider_id,d.error,d.revision,coalesce(d.actor_id,0),coalesce(d.auth_version,0),d.first_intent_at,coalesce(d.lease_token,''),d.replay_count,(SELECT count(*) FROM financial.issuance_dependencies x WHERE x.document_id=d.id),(SELECT count(*) FROM financial.issuance_dependencies x JOIN financial.issuance_documents i ON i.id=x.invoice_id WHERE x.document_id=d.id AND i.state<>'accepted'),b.state,b.revision,b.realm_id,b.environment,b.company,b.config_fingerprint,`

func scanIssuanceDocument(row scanner) (issuance.Document, error) {
	d := issuance.Document{}
	var snapshot, payload []byte
	e := row.Scan(&d.ID, &d.BatchID, &d.CampaignID, &d.Kind, &d.Number, &d.Digest, &d.RequestID, &d.State, &d.ProviderID, &d.Error, &d.Revision, &d.ActorID, &d.AuthVersion, &d.FirstIntent, &d.Lease, &d.ReplayCount, &d.DependencyCount, &d.DependenciesWaiting, &d.BatchState, &d.BatchRevision, &d.Connection.Realm, &d.Connection.Environment, &d.Connection.Company, &d.Connection.Signature, &snapshot, &payload)
	if e == nil {
		e = json.Unmarshal(snapshot, &d.Group)
		d.Payload = payload
		d.Connection.Ready = true
	}
	return d, e
}
func issuanceDocsTx(ctx context.Context, tx *sql.Tx, b int64, full bool) ([]issuance.Document, error) {
	projection := `d.snapshot-'lines'-'claims'-'events','{}'::text`
	if full {
		projection = `d.snapshot,d.payload`
	}
	rows, e := tx.QueryContext(ctx, `SELECT `+issuanceDocumentColumns+projection+` FROM financial.issuance_documents d JOIN financial.issuance_batches b ON b.id=d.batch_id WHERE d.batch_id=$1 ORDER BY d.id LIMIT 101`, b)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := []issuance.Document{}
	for rows.Next() {
		d, err := scanIssuanceDocument(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	if len(out) > 100 {
		return nil, services.ErrInvalidFilter
	}
	return out, rows.Err()
}
func latestIssuanceCheckTx(ctx context.Context, tx *sql.Tx, b int64) (*issuance.Check, error) {
	out := issuance.Check{}
	var issues []byte
	e := tx.QueryRowContext(ctx, `SELECT id,passed,digest,created_at,issues FROM financial.issuance_checks WHERE batch_id=$1 ORDER BY id DESC LIMIT 1`, b).Scan(&out.ID, &out.Passed, &out.Digest, &out.CreatedAt, &issues)
	if e == sql.ErrNoRows {
		return nil, nil
	}
	if e != nil {
		return nil, e
	}
	e = json.Unmarshal(issues, &out.Issues)
	return &out, e
}
func (r *Issuance) Batch(ctx context.Context, a models.StaffProfile, c, b int64, full bool) (issuance.Batch, error) {
	tx, e := beginTrackedTx(ctx, r.db, &sql.TxOptions{Isolation: sql.LevelRepeatableRead}, a, "issuance.Batch")
	if e != nil {
		return issuance.Batch{}, e
	}
	defer tx.Rollback()
	if _, e = mediaAccess(ctx, tx, a, c, false); e != nil {
		return issuance.Batch{}, e
	}
	out, e := scanIssuanceBatch(tx.QueryRowContext(ctx, `SELECT `+issuanceBatchColumns+` FROM financial.issuance_batches b JOIN users u ON u.id=b.created_by WHERE b.campaign_id=$1 AND b.id=$2`, c, b))
	if e != nil {
		return out, e
	}
	out.Documents, e = issuanceDocsTx(ctx, tx, b, full)
	if e != nil {
		return out, e
	}
	for _, d := range out.Documents {
		out.TotalDocuments++
		if d.State == "accepted" {
			out.Accepted++
		}
		if d.State == "uncertain" || d.State == "sending" {
			out.Uncertain++
		}
	}
	out.Check, e = latestIssuanceCheckTx(ctx, tx, b)
	return out, e
}
func (r *Issuance) History(ctx context.Context, a models.StaffProfile, c int64) ([]issuance.Batch, error) {
	tx, e := beginTrackedTx(ctx, r.db, nil, a, "issuance.History")
	if e != nil {
		return nil, e
	}
	defer tx.Rollback()
	if _, e = mediaAccess(ctx, tx, a, c, false); e != nil {
		return nil, e
	}
	rows, e := tx.QueryContext(ctx, `SELECT b.id,b.state,b.revision,b.created_at,trim(concat_ws(' ',u.firstname,u.lastname)),count(d.id),count(d.id)FILTER(WHERE d.state='accepted'),count(d.id)FILTER(WHERE d.state IN('uncertain','sending')) FROM financial.issuance_batches b JOIN users u ON u.id=b.created_by LEFT JOIN financial.issuance_documents d ON d.batch_id=b.id WHERE b.campaign_id=$1 GROUP BY b.id,u.firstname,u.lastname ORDER BY b.id DESC LIMIT 30`, c)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := []issuance.Batch{}
	for rows.Next() {
		b := issuance.Batch{CampaignID: c}
		if e = rows.Scan(&b.ID, &b.State, &b.Revision, &b.CreatedAt, &b.Actor, &b.TotalDocuments, &b.Accepted, &b.Uncertain); e != nil {
			return nil, e
		}
		out = append(out, b)
	}
	return out, rows.Err()
}
func (r *Issuance) Document(ctx context.Context, a models.StaffProfile, c, id int64) (issuance.Document, error) {
	tx, e := beginTrackedTx(ctx, r.db, &sql.TxOptions{Isolation: sql.LevelRepeatableRead}, a, "issuance.Document")
	if e != nil {
		return issuance.Document{}, e
	}
	defer tx.Rollback()
	if _, e = mediaAccess(ctx, tx, a, c, false); e != nil {
		return issuance.Document{}, e
	}
	d, e := scanIssuanceDocument(tx.QueryRowContext(ctx, `SELECT `+issuanceDocumentColumns+`d.snapshot,d.payload FROM financial.issuance_documents d JOIN financial.issuance_batches b ON b.id=d.batch_id WHERE d.campaign_id=$1 AND d.id=$2`, c, id))
	if e != nil {
		return d, e
	}
	rows, e := tx.QueryContext(ctx, `SELECT x.id,x.action,x.outcome,x.message,x.http_status,octet_length(x.payload),x.created_at,coalesce(trim(concat_ws(' ',u.firstname,u.lastname)),'System') FROM financial.issuance_attempts x LEFT JOIN users u ON u.id=x.created_by WHERE x.document_id=$1 ORDER BY x.id DESC LIMIT 50`, id)
	if e != nil {
		return d, e
	}
	defer rows.Close()
	d.Attempts = []issuance.Attempt{}
	for rows.Next() {
		v := issuance.Attempt{}
		if e = rows.Scan(&v.ID, &v.Action, &v.Outcome, &v.Message, &v.HTTPStatus, &v.BodyBytes, &v.CreatedAt, &v.Actor); e != nil {
			return d, e
		}
		d.Attempts = append(d.Attempts, v)
	}
	return d, rows.Err()
}

// Attempt loads one private response on demand, keeping document histories bounded.
func (r *Issuance) Attempt(ctx context.Context, a models.StaffProfile, c, documentID, attemptID int64) (json.RawMessage, error) {
	tx, e := beginTrackedTx(ctx, r.db, &sql.TxOptions{Isolation: sql.LevelRepeatableRead}, a, "issuance.Attempt")
	if e != nil {
		return nil, e
	}
	defer tx.Rollback()
	if _, e = mediaAccess(ctx, tx, a, c, false); e != nil {
		return nil, e
	}
	var raw []byte
	e = tx.QueryRowContext(ctx, `SELECT x.payload FROM financial.issuance_attempts x JOIN financial.issuance_documents d ON d.id=x.document_id WHERE d.campaign_id=$1 AND d.id=$2 AND x.id=$3`, c, documentID, attemptID).Scan(&raw)
	return json.RawMessage(raw), e
}
