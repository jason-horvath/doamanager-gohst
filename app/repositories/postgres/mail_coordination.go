package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"github.com/lib/pq"
	"gohst/app/maildelivery"
	"gohst/app/models"
	"gohst/app/services"
	"strings"
	"time"
)

func coordinationProof(id, version int64, name, email string) string {
	return maildelivery.Hash([]any{id, version, name, email})
}
func coordinationParent(ctx context.Context, tx *sql.Tx, c, id int64) (maildelivery.CoordinationPage, error) {
	p := maildelivery.CoordinationPage{CampaignID: c, NoticeID: id, Candidates: []maildelivery.StaffRecipient{}, Copies: []maildelivery.CoordinationCopy{}}
	e := tx.QueryRowContext(ctx, `SELECT e.subject,e.email,co.name,coalesce(m.digest,''),m.notice_id IS NOT NULL FROM mail_queue.envelopes e JOIN crm.companies co ON co.id=e.company_id LEFT JOIN confirmation.delivery_messages m ON m.notice_id=e.id WHERE e.campaign_id=$1 AND e.id=$2 AND e.origin IN('confirmation','rfp')`, c, id).Scan(&p.Subject, &p.Recipient, &p.Vendor, &p.Digest, &p.Captured)
	if e == sql.ErrNoRows {
		e = services.ErrNotFound
	}
	return p, e
}
func (r *MailDelivery) CoordinationPage(ctx context.Context, a models.StaffProfile, c, id int64, q maildelivery.CoordinationQuery) (maildelivery.CoordinationPage, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	tx, e := beginTrackedTx(ctx, r.db, &sql.TxOptions{Isolation: sql.LevelRepeatableRead}, a, "mail.coordination.read")
	if e != nil {
		return maildelivery.CoordinationPage{}, e
	}
	defer tx.Rollback()
	if _, e = deliveryAccess(ctx, tx, a, c, false); e != nil {
		return maildelivery.CoordinationPage{}, e
	}
	p, e := coordinationParent(ctx, tx, c, id)
	if e != nil {
		return p, e
	}
	p.Query = q
	rows, e := tx.QueryContext(ctx, `SELECT u.id,u.auth_version,trim(concat_ws(' ',u.firstname,u.lastname)),u.email,coalesce(e.id,0) FROM users u JOIN roles r ON r.id=u.role_id LEFT JOIN mail_queue.envelopes e ON e.origin='staff'AND e.parent_notice_id=$1 AND e.staff_user_id=u.id AND e.request_revision=u.auth_version AND lower(e.email)=lower(u.email) WHERE u.active AND r.name='admin'AND($2=''OR concat_ws(' ',u.firstname,u.lastname,u.email)ILIKE $3) ORDER BY u.firstname,u.lastname,u.id LIMIT 26 OFFSET $4`, id, q.Search, literalSearch(q.Search), (q.Page-1)*25)
	if e != nil {
		return p, e
	}
	candidateRows := 0
	for rows.Next() {
		candidateRows++
		var v maildelivery.StaffRecipient
		var version int64
		if e = rows.Scan(&v.ID, &version, &v.Name, &v.Email, &v.ExistingID); e != nil {
			break
		}
		if candidateRows <= 25 && maildelivery.SingleAddress(v.Email) {
			v.Proof = coordinationProof(v.ID, version, v.Name, v.Email)
			p.Candidates = append(p.Candidates, v)
		}
	}
	if e == nil {
		e = rows.Err()
	}
	rows.Close()
	if e != nil {
		return p, e
	}
	p.More = candidateRows > 25
	if p.More {
		p.Candidates = p.Candidates[:25]
	}
	rows, e = tx.QueryContext(ctx, `SELECT o.id,o.email,o.name,`+deliveryState+`,coalesce(nullif(trim(concat_ws(' ',u.firstname,u.lastname)),''),'Unknown'),o.created_at::text,o.payload->>'note',o.payload->>'reason' FROM `+deliveryFrom+` LEFT JOIN users u ON u.id=o.created_by WHERE o.parent_notice_id=$1 AND o.origin='staff' ORDER BY o.id DESC LIMIT 26 OFFSET $2`, id, (q.HistoryPage-1)*25)
	if e != nil {
		return p, e
	}
	for rows.Next() {
		var v maildelivery.CoordinationCopy
		if e = rows.Scan(&v.ID, &v.Email, &v.Name, &v.State, &v.Actor, &v.At, &v.Note, &v.Reason); e != nil {
			break
		}
		p.Copies = append(p.Copies, v)
	}
	if e == nil {
		e = rows.Err()
	}
	rows.Close()
	if e != nil {
		return p, e
	}
	p.HistoryMore = len(p.Copies) > 25
	if p.HistoryMore {
		p.Copies = p.Copies[:25]
	}
	return p, tx.Commit()
}
func (r *MailDelivery) PrepareCoordination(ctx context.Context, a models.StaffProfile, c, id int64, cmd maildelivery.CoordinationCommand) (maildelivery.CoordinationResult, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	out := maildelivery.CoordinationResult{IDs: []int64{}}
	tx, e := beginTrackedTx(ctx, r.db, nil, a, "mail.coordination.prepare")
	if e != nil {
		return out, e
	}
	defer tx.Rollback()
	if _, e = deliveryAccess(ctx, tx, a, c, true); e != nil {
		return out, e
	}
	if _, e = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('mail-coordination-receipt:'||$1::text||':'||$2,0))`, a.ID, cmd.RequestKey); e != nil {
		return out, e
	}
	digest := maildelivery.Hash([]any{c, id, cmd})
	var old string
	var raw []byte
	e = tx.QueryRowContext(ctx, `SELECT digest,result FROM mail_queue.coordination_receipts WHERE actor_id=$1 AND request_key=$2`, a.ID, cmd.RequestKey).Scan(&old, &raw)
	if e == nil {
		if old != digest {
			return out, services.ErrConflict
		}
		if e = json.Unmarshal(raw, &out); e != nil {
			return out, e
		}
		return out, tx.Commit()
	}
	if e != sql.ErrNoRows {
		return out, e
	}
	p, e := coordinationParent(ctx, tx, c, id)
	if e != nil {
		return out, e
	}
	if !p.Captured {
		return out, deliveryProblem("Approve the original email first so coordination references its exact retained content.")
	}
	if p.Digest != cmd.ParentDigest {
		return out, services.ErrConflict
	}
	requested := []int64{}
	expected := map[int64]string{}
	for _, v := range cmd.Recipients {
		requested = append(requested, v.ID)
		expected[v.ID] = v.Proof
	}
	// Lock the bounded account set once; no query per selected user. Roles are also locked.
	rows, e := tx.QueryContext(ctx, `SELECT u.id,u.auth_version,trim(concat_ws(' ',u.firstname,u.lastname)),u.email FROM users u JOIN roles r ON r.id=u.role_id WHERE u.id=ANY($1)AND u.active AND r.name='admin' ORDER BY u.id FOR SHARE OF u,r`, pq.Array(requested))
	if e != nil {
		return out, e
	}
	accounts := []map[string]any{}
	for rows.Next() {
		var v maildelivery.StaffRecipient
		var version int64
		if e = rows.Scan(&v.ID, &version, &v.Name, &v.Email); e != nil {
			break
		}
		if expected[v.ID] != coordinationProof(v.ID, version, v.Name, v.Email) || !maildelivery.SingleAddress(v.Email) {
			e = services.ErrConflict
			break
		}
		accounts = append(accounts, map[string]any{"user_id": v.ID, "version": version, "name": v.Name, "email": v.Email})
	}
	if e == nil {
		e = rows.Err()
	}
	rows.Close()
	if e != nil {
		return out, e
	}
	if len(accounts) != len(requested) {
		return out, services.ErrForbidden
	}
	payload := maildelivery.CoordinationPayload{ParentID: id, Digest: p.Digest, Subject: p.Subject, Recipient: p.Recipient, Vendor: p.Vendor, Note: cmd.Note, Reason: cmd.Reason}
	subject := "Staff coordination · " + p.Subject
	if len([]rune(subject)) > 250 {
		subject = string([]rune(subject)[:250])
	}
	subject = strings.ReplaceAll(strings.ReplaceAll(subject, "\r", " "), "\n", " ")
	// Serialize by campaign above. Resolve existing identity and insert all missing envelopes atomically.
	rows, e = tx.QueryContext(ctx, `WITH selected AS(SELECT x.*,e.id existing FROM jsonb_to_recordset($1)AS x(user_id bigint,version bigint,name text,email text)LEFT JOIN mail_queue.envelopes e ON e.origin='staff'AND e.parent_notice_id=$2 AND e.staff_user_id=x.user_id AND e.request_revision=x.version AND lower(e.email)=lower(x.email)),missing AS MATERIALIZED(SELECT nextval('mail_queue.notice_id')id,s.* FROM selected s WHERE existing IS NULL),added AS(INSERT INTO mail_queue.envelopes(id,origin,source_id,parent_notice_id,staff_user_id,campaign_id,company_id,request_id,request_revision,kind,name,email,subject,payload,response_due,state)SELECT x.id,'staff',x.id,$2,x.user_id,p.campaign_id,p.company_id,$2,x.version,'staff_copy',x.name,x.email,$3,$4,(clock_timestamp()+interval '7 days')AT TIME ZONE 'America/New_York','prepared'FROM missing x CROSS JOIN mail_queue.envelopes p WHERE p.id=$2 RETURNING id)SELECT id,true FROM added UNION ALL SELECT existing,false FROM selected WHERE existing IS NOT NULL ORDER BY 1`, confirmationJSON(accounts), id, subject, confirmationJSON(payload))
	if e != nil {
		return out, e
	}
	for rows.Next() {
		var notice int64
		var created bool
		if e = rows.Scan(&notice, &created); e != nil {
			break
		}
		out.IDs = append(out.IDs, notice)
		if created {
			out.Created++
		} else {
			out.Existing++
		}
	}
	if e == nil {
		e = rows.Err()
	}
	rows.Close()
	if e != nil {
		return out, e
	}
	if _, e = tx.ExecContext(ctx, `INSERT INTO mail_queue.coordination_receipts(actor_id,request_key,digest,result)VALUES($1,$2,$3,$4)`, a.ID, cmd.RequestKey, digest, confirmationJSON(out)); e != nil {
		return out, e
	}
	return out, tx.Commit()
}

// Staff delivery depends on current staff identity, not the current vendor response state.
func deliveryCoordinationDiagnostics(ctx context.Context, tx *sql.Tx, c int64, notices []maildelivery.Notice) error {
	ids := []int64{}
	byID := map[int64]*maildelivery.Notice{}
	for i := range notices {
		if notices[i].Kind == "staff_copy" {
			ids = append(ids, notices[i].ID)
			byID[notices[i].ID] = &notices[i]
		}
	}
	if len(ids) == 0 {
		return nil
	}
	rows, e := tx.QueryContext(ctx, `SELECT e.id,coalesce(u.active AND r.name='admin'AND u.auth_version=e.request_revision AND lower(u.email)=lower(e.email),false),coalesce(m.digest=e.payload->>'parent_digest',false),e.response_due>(clock_timestamp()AT TIME ZONE 'America/New_York') FROM mail_queue.envelopes e LEFT JOIN users u ON u.id=e.staff_user_id LEFT JOIN roles r ON r.id=u.role_id LEFT JOIN confirmation.delivery_messages m ON m.notice_id=e.parent_notice_id WHERE e.campaign_id=$1 AND e.id=ANY($2)`, c, pq.Array(ids))
	if e != nil {
		return e
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var active, parent, within bool
		if e = rows.Scan(&id, &active, &parent, &within); e != nil {
			return e
		}
		n := byID[id]
		if !active {
			n.Diagnostics = append(n.Diagnostics, "The staff account, email or authorization changed. Cancel this summary and prepare one for the current staff identity.")
		}
		if !parent {
			n.Diagnostics = append(n.Diagnostics, "The original retained email does not match this summary.")
		}
		if !within {
			n.Diagnostics = append(n.Diagnostics, "This staff summary expired after seven days. Review coordination in the workspace.")
		}
		if n.OutboxState != "prepared" {
			n.Diagnostics = append(n.Diagnostics, "This staff summary was cancelled.")
		}
		if !maildelivery.SingleAddress(n.Email) {
			n.Diagnostics = append(n.Diagnostics, "The staff recipient address is invalid.")
		}
		n.Basis = maildelivery.Hash([]any{n.Proof, active, parent, within, n.Diagnostics})
	}
	return rows.Err()
}

var _ services.MailCoordinationRepository = (*MailDelivery)(nil)
