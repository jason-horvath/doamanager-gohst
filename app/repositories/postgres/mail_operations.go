package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"github.com/lib/pq"
	"gohst/app/maildelivery"
	"gohst/app/mailoperations"
	"gohst/app/models"
	"gohst/app/recordaudit"
	"gohst/app/services"
	"sort"
	"strings"
	"time"
)

type MailOperations struct{ db *sql.DB }

func NewMailOperations(db *sql.DB) *MailOperations { return &MailOperations{db} }
func mailAdminAccess(ctx context.Context, tx *sql.Tx, a models.StaffProfile) error {
	if a.Role != "admin" {
		return services.ErrForbidden
	}
	var valid bool
	if e := tx.QueryRowContext(ctx, `SELECT u.auth_version=$2 AND u.active AND role.name='admin' FROM users u JOIN roles role ON role.id=u.role_id WHERE u.id=$1 FOR SHARE OF u`, a.ID, a.AuthVersion).Scan(&valid); e != nil {
		return e
	}
	if !valid {
		return services.ErrForbidden
	}
	return nil
}
func (r *MailOperations) Page(ctx context.Context, a models.StaffProfile, q string, page int) (mailoperations.Page, error) {
	out := mailoperations.Page{Suppressions: []mailoperations.Suppression{}, Diagnostics: []mailoperations.Diagnostic{}, Query: q, Page: page}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	tx, e := beginTrackedTx(ctx, r.db, &sql.TxOptions{Isolation: sql.LevelRepeatableRead}, a, "mail.operations.read")
	if e != nil {
		return out, e
	}
	defer tx.Rollback()
	if e = mailAdminAccess(ctx, tx, a); e != nil {
		return out, e
	}
	if e = tx.QueryRowContext(ctx, `SELECT (SELECT max(received_at)FROM mail_provider.receipts),(SELECT count(*)FROM mail_provider.events),(SELECT coalesce(sum(ignored),0)FROM mail_provider.receipts),(SELECT count(*)FROM mail_provider.suppressions WHERE active)`).Scan(&out.LastWebhook, &out.Events, &out.Ignored, &out.ActiveSuppressions); e != nil {
		return out, e
	}
	rows, e := tx.QueryContext(ctx, `SELECT email,scope,reason,revision,occurred_at FROM mail_provider.suppressions WHERE active AND($1=''OR email ILIKE $2)ORDER BY occurred_at DESC,email,scope LIMIT 26 OFFSET $3`, q, literalSearch(q), (page-1)*25)
	if e != nil {
		return out, e
	}
	for rows.Next() {
		var s mailoperations.Suppression
		if e = rows.Scan(&s.Email, &s.Scope, &s.Reason, &s.Revision, &s.At); e != nil {
			break
		}
		out.Suppressions = append(out.Suppressions, s)
	}
	if e == nil {
		e = rows.Err()
	}
	rows.Close()
	if e != nil {
		return out, e
	}
	out.More = len(out.Suppressions) > 25
	if out.More {
		out.Suppressions = out.Suppressions[:25]
	}
	rows, e = tx.QueryContext(ctx, `SELECT e.action,trim(concat_ws(' ',u.firstname,u.lastname)),e.created_at,e.receipt->'result'FROM mail_provider.admin_events e JOIN users u ON u.id=e.actor_id ORDER BY e.id DESC LIMIT 25`)
	if e != nil {
		return out, e
	}
	for rows.Next() {
		var d mailoperations.Diagnostic
		if e = rows.Scan(&d.Action, &d.Actor, &d.At, &d.Result); e != nil {
			break
		}
		out.Diagnostics = append(out.Diagnostics, d)
	}
	if e == nil {
		e = rows.Err()
	}
	rows.Close()
	if e != nil {
		return out, e
	}
	return out, tx.Commit()
}
func (r *MailOperations) AdminAction(ctx context.Context, a models.StaffProfile, c mailoperations.Command, result mailoperations.Result) (mailoperations.Result, error) {
	tx, e := beginTrackedTx(ctx, r.db, nil, a, "mail.operations."+c.Action)
	if e != nil {
		return result, e
	}
	defer tx.Rollback()
	if _, e = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(617230550)`); e != nil {
		return result, e
	}
	if e = mailAdminAccess(ctx, tx, a); e != nil {
		return result, e
	}
	digest := maildelivery.Hash(c)
	var previous []byte
	e = tx.QueryRowContext(ctx, `SELECT receipt FROM mail_provider.admin_events WHERE actor_id=$1 AND request_key=$2`, a.ID, c.RequestKey).Scan(&previous)
	if e == nil {
		var old struct {
			Digest string                `json:"digest"`
			Result mailoperations.Result `json:"result"`
		}
		if json.Unmarshal(previous, &old) != nil || old.Digest != digest {
			return result, services.ErrConflict
		}
		old.Result.Duplicate = true
		return old.Result, tx.Commit()
	}
	if e != sql.ErrNoRows {
		return result, e
	}
	switch c.Action {
	case "probe":
		var recent int
		if e = tx.QueryRowContext(ctx, `SELECT count(*)FROM mail_provider.admin_events WHERE action='probe'AND created_at>clock_timestamp()-interval '15 seconds'`).Scan(&recent); e != nil {
			return result, e
		}
		if recent > 0 {
			return result, deliveryProblem("Wait 15 seconds before another provider validation.")
		}
	case "probe_result":
		var exists bool
		if e = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM mail_provider.admin_events WHERE actor_id=$1 AND request_key=$2 AND action='probe')`, a.ID, strings.TrimSuffix(c.RequestKey, ":result")).Scan(&exists); e != nil {
			return result, e
		}
		if !exists {
			return result, services.ErrConflict
		}
	case "clear_suppression":
		res, err := tx.ExecContext(ctx, `UPDATE mail_provider.suppressions SET active=false,cleared_at=clock_timestamp(),revision=revision+1 WHERE email=lower($1)AND scope=$2 AND active AND revision=$3`, c.Email, c.Scope, c.Revision)
		if err != nil {
			return result, err
		}
		n, _ := res.RowsAffected()
		if n != 1 {
			return result, services.ErrConflict
		}
	default:
		return result, services.ErrInvalidFilter
	}
	if _, e = tx.ExecContext(ctx, `INSERT INTO mail_provider.admin_events(actor_id,action,reason,evidence,request_key,receipt)VALUES($1,$2,$3,$4,$5,$6)`, a.ID, c.Action, c.Reason, c.Evidence, c.RequestKey, confirmationJSON(map[string]any{"digest": digest, "result": result})); e != nil {
		return result, e
	}
	return result, tx.Commit()
}
func (r *MailOperations) Ingest(ctx context.Context, b mailoperations.Batch) (mailoperations.IngestResult, error) {
	out := mailoperations.IngestResult{}
	ctx, cancel := context.WithTimeout(recordaudit.WithSystem(ctx, "Verified SendGrid webhook", 0), 25*time.Second)
	defer cancel()
	tx, e := beginTrackedTx(ctx, r.db, nil, nil, "mail.provider.events")
	if e != nil {
		return out, e
	}
	defer tx.Rollback()
	if _, e = tx.ExecContext(ctx, `SET LOCAL jit=off;SET LOCAL lock_timeout='5s';SELECT pg_advisory_xact_lock(617230550)`); e != nil {
		return out, e
	}
	var exists bool
	if e = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM mail_provider.receipts WHERE digest=$1)`, b.Digest).Scan(&exists); e != nil {
		return out, e
	}
	if exists {
		out.Duplicates = len(b.Events)
		return out, tx.Commit()
	}
	candidates := []map[string]any{}
	seen := map[string]bool{}
	events := map[string]mailoperations.Event{}
	for _, ev := range b.Events {
		if ev.ID == "" || !oneOfProvider(ev.Kind) || ev.GroupID < 0 {
			out.Ignored++
			continue
		}
		if seen[ev.ID] {
			out.Duplicates++
			continue
		}
		seen[ev.ID] = true
		events[ev.ID] = ev
		candidates = append(candidates, map[string]any{"id": ev.ID, "correlation": ev.Correlation, "email": ev.Email, "at": time.Unix(ev.Timestamp, 0)})
	}
	type binding struct{ id, campaign int64 }
	bindings := map[string]binding{}
	campaigns := map[int64]bool{}
	ids := []int64{}
	if len(candidates) > 0 {
		rows, err := tx.QueryContext(ctx, `SELECT x.id,e.id,e.campaign_id FROM jsonb_to_recordset($1)AS x(id text,correlation text,email text,at timestamptz)JOIN confirmation.delivery_messages m ON m.correlation=x.correlation AND m.transport='sendgrid'JOIN mail_queue.envelopes e ON e.id=m.notice_id AND lower(e.email)=x.email WHERE x.at>=e.created_at-interval '5 minutes'`, confirmationJSON(candidates))
		if err != nil {
			return out, err
		}
		for rows.Next() {
			var id string
			var v binding
			if e = rows.Scan(&id, &v.id, &v.campaign); e != nil {
				break
			}
			bindings[id] = v
			campaigns[v.campaign] = true
			ids = append(ids, v.id)
		}
		if e == nil {
			e = rows.Err()
		}
		rows.Close()
		if e != nil {
			return out, e
		}
	}
	out.Ignored += len(candidates) - len(bindings)
	ordered := []int64{}
	for c := range campaigns {
		ordered = append(ordered, c)
	}
	sort.Slice(ordered, func(i, j int) bool { return ordered[i] < ordered[j] })
	for _, c := range ordered {
		if _, e = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(617230421,$1::integer)`, c); e != nil {
			return out, e
		}
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	if len(ids) > 0 {
		for _, q := range []string{`SELECT id FROM mail_queue.envelopes WHERE id=ANY($1)ORDER BY id FOR SHARE`, `SELECT notice_id FROM confirmation.deliveries WHERE notice_id=ANY($1)ORDER BY notice_id FOR UPDATE`} {
			rows, err := tx.QueryContext(ctx, q, pq.Array(ids))
			if err != nil {
				return out, err
			}
			for rows.Next() {
			}
			err = rows.Err()
			rows.Close()
			if err != nil {
				return out, err
			}
		}
	}
	payload := []map[string]any{}
	for key, v := range bindings {
		ev := events[key]
		payload = append(payload, map[string]any{"event": ev.ID, "notice": v.id, "campaign": v.campaign, "email": ev.Email, "kind": ev.Kind, "at": time.Unix(ev.Timestamp, 0), "provider": ev.ProviderID, "reason": ev.Reason, "group": ev.GroupID, "machine": ev.Machine, "raw": json.RawMessage(ev.Raw)})
	}
	fresh := []int64{}
	if len(payload) > 0 {
		rows, err := tx.QueryContext(ctx, `INSERT INTO mail_provider.events(event_id,notice_id,campaign_id,email,kind,occurred_at,provider_id,reason,group_id,machine_open,raw,receipt_digest)SELECT event,notice,campaign,email,kind,at,provider,reason,"group",machine,raw,$2 FROM jsonb_to_recordset($1)AS x(event text,notice bigint,campaign bigint,email text,kind text,at timestamptz,provider text,reason text,"group" bigint,machine boolean,raw jsonb)ON CONFLICT(event_id)DO NOTHING RETURNING id`, confirmationJSON(payload), b.Digest)
		if err != nil {
			return out, err
		}
		for rows.Next() {
			var id int64
			if e = rows.Scan(&id); e != nil {
				break
			}
			fresh = append(fresh, id)
		}
		if e == nil {
			e = rows.Err()
		}
		rows.Close()
		if e != nil {
			return out, e
		}
	}
	out.Matched = len(fresh)
	out.Duplicates += len(payload) - len(fresh)
	if len(fresh) > 0 {
		if _, e = tx.ExecContext(ctx, `INSERT INTO mail_provider.status(notice_id,state,state_at,accepted_evidence_at,delivered_at,opened_at,last_event_at)
 SELECT notice_id,coalesce((array_agg(CASE kind WHEN 'processed'THEN 'processed'WHEN 'delivered'THEN 'delivered'WHEN 'deferred'THEN 'deferred'WHEN 'bounce'THEN 'bounced'WHEN 'dropped'THEN 'dropped'WHEN 'spamreport'THEN 'complaint'WHEN 'unsubscribe'THEN 'unsubscribed'WHEN 'group_unsubscribe'THEN 'unsubscribed'END ORDER BY occurred_at DESC,CASE kind WHEN 'unsubscribe'THEN 60 WHEN 'group_unsubscribe'THEN 60 WHEN 'spamreport'THEN 50 WHEN 'bounce'THEN 40 WHEN 'dropped'THEN 40 WHEN 'delivered'THEN 30 WHEN 'deferred'THEN 20 ELSE 10 END DESC,id DESC)FILTER(WHERE kind IN('processed','delivered','deferred','bounce','dropped','spamreport','unsubscribe','group_unsubscribe')))[1],'unknown'),coalesce(max(occurred_at)FILTER(WHERE kind IN('processed','delivered','deferred','bounce','dropped','spamreport','unsubscribe','group_unsubscribe')),'-infinity'),min(occurred_at)FILTER(WHERE kind IN('processed','delivered','deferred','bounce','dropped')),min(occurred_at)FILTER(WHERE kind='delivered'),min(occurred_at)FILTER(WHERE kind='open'),max(occurred_at)FROM mail_provider.events WHERE id=ANY($1)GROUP BY notice_id
 ON CONFLICT(notice_id)DO UPDATE SET state=CASE WHEN excluded.state_at>mail_provider.status.state_at OR(excluded.state_at=mail_provider.status.state_at AND CASE excluded.state WHEN 'unsubscribed'THEN 60 WHEN 'complaint'THEN 50 WHEN 'bounced'THEN 40 WHEN 'dropped'THEN 40 WHEN 'delivered'THEN 30 WHEN 'deferred'THEN 20 ELSE 10 END>=CASE mail_provider.status.state WHEN 'unsubscribed'THEN 60 WHEN 'complaint'THEN 50 WHEN 'bounced'THEN 40 WHEN 'dropped'THEN 40 WHEN 'delivered'THEN 30 WHEN 'deferred'THEN 20 ELSE 10 END)THEN excluded.state ELSE mail_provider.status.state END,state_at=greatest(excluded.state_at,mail_provider.status.state_at),accepted_evidence_at=least(excluded.accepted_evidence_at,mail_provider.status.accepted_evidence_at),delivered_at=least(excluded.delivered_at,mail_provider.status.delivered_at),opened_at=least(excluded.opened_at,mail_provider.status.opened_at),last_event_at=greatest(excluded.last_event_at,mail_provider.status.last_event_at),updated_at=clock_timestamp()`, pq.Array(fresh)); e != nil {
			return out, e
		}
		if _, e = tx.ExecContext(ctx, `INSERT INTO mail_provider.suppressions(email,scope,reason,event_id,occurred_at,active)
 SELECT DISTINCT ON(email,scope)email,scope,kind,id,occurred_at,kind<>'group_resubscribe'FROM(SELECT *,CASE WHEN kind IN('group_unsubscribe','group_resubscribe')THEN 'group:'||group_id ELSE 'all'END scope FROM mail_provider.events WHERE id=ANY($1)AND(kind IN('spamreport','unsubscribe')OR(kind='bounce'AND coalesce(raw->>'type','bounce')<>'blocked')OR(kind IN('group_unsubscribe','group_resubscribe')AND group_id>0)))x ORDER BY email,scope,occurred_at DESC,id DESC
 ON CONFLICT(email,scope)DO UPDATE SET reason=excluded.reason,event_id=excluded.event_id,occurred_at=excluded.occurred_at,active=excluded.active,revision=mail_provider.suppressions.revision+1 WHERE excluded.occurred_at>greatest(mail_provider.suppressions.occurred_at,coalesce(mail_provider.suppressions.cleared_at,'-infinity'))`, pq.Array(fresh)); e != nil {
			return out, e
		}
		if _, e = tx.ExecContext(ctx, `SELECT mail_provider.reconcile(n)FROM(SELECT DISTINCT notice_id n FROM mail_provider.events WHERE id=ANY($1)ORDER BY notice_id)x`, pq.Array(fresh)); e != nil {
			return out, e
		}
	}
	if _, e = tx.ExecContext(ctx, `INSERT INTO mail_provider.receipts(digest,signature_key,verification_key,signature,raw_body,header_timestamp,matched,ignored,duplicates)VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)`, b.Digest, b.KeyFingerprint, b.Key, b.Signature, b.Raw, b.HeaderAt, out.Matched, out.Ignored, out.Duplicates); e != nil {
		return out, e
	}
	return out, tx.Commit()
}
func oneOfProvider(v string) bool {
	switch v {
	case "processed", "delivered", "deferred", "bounce", "dropped", "spamreport", "unsubscribe", "group_unsubscribe", "group_resubscribe", "open", "click":
		return true
	}
	return false
}

var _ services.MailOperationsRepository = (*MailOperations)(nil)
