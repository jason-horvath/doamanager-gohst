package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"github.com/lib/pq"
	"gohst/app/maildelivery"
	"gohst/app/models"
	"gohst/app/services"
	"strings"
	"time"
)

func deliveryLockInputs(ctx context.Context, tx *sql.Tx, c int64, ids []int64) error {
	if e := deliveryAttachmentLocks(ctx, tx, c, ids); e != nil {
		return e
	}
	for _, q := range []string{
		`SELECT u.id FROM users u JOIN roles r ON r.id=u.role_id JOIN mail_queue.envelopes e ON e.staff_user_id=u.id WHERE e.campaign_id=$1 AND e.id=ANY($2) ORDER BY u.id FOR SHARE OF u,r`,
		`SELECT r.id FROM rfp.requests r JOIN mail_queue.envelopes o ON o.origin='rfp'AND o.request_id=r.id WHERE o.campaign_id=$1 AND o.id=ANY($2)ORDER BY r.id FOR SHARE OF r`,
		`SELECT pg_advisory_xact_lock_shared(617230460)`,
		`SELECT pg_advisory_xact_lock_shared(617230491)`,
		`SELECT snapshot_id FROM legacy.current_snapshot FOR SHARE`,
		`SELECT snapshot_id FROM grid_source.import FOR SHARE`,
		`SELECT ct.id FROM crm.contacts ct JOIN mail_queue.envelopes o ON o.contact_id=ct.id WHERE o.campaign_id=$1 AND o.id=ANY($2)ORDER BY ct.id FOR SHARE OF ct`,
		`SELECT co.id FROM crm.companies co JOIN mail_queue.envelopes o ON o.company_id=co.id WHERE o.campaign_id=$1 AND o.id=ANY($2)ORDER BY co.id FOR SHARE OF co`,
		`SELECT rc.contact_id FROM rfp.campaign_contacts rc JOIN mail_queue.envelopes o ON o.campaign_id=rc.campaign_id AND o.contact_id=rc.contact_id WHERE o.campaign_id=$1 AND o.id=ANY($2)FOR SHARE OF rc`,
		`SELECT m.id FROM portal.memberships m JOIN portal.membership_contacts mc ON mc.membership_id=m.id JOIN mail_queue.envelopes o ON o.company_id=m.company_id AND o.contact_id=mc.contact_id WHERE o.campaign_id=$1 AND o.id=ANY($2)ORDER BY m.id FOR SHARE OF m,mc`,
		`SELECT u.id FROM users u JOIN portal.memberships m ON m.account_id=u.id JOIN portal.membership_contacts mc ON mc.membership_id=m.id JOIN mail_queue.envelopes o ON o.company_id=m.company_id AND o.contact_id=mc.contact_id WHERE o.campaign_id=$1 AND o.id=ANY($2)ORDER BY u.id FOR SHARE OF u`,
	} {
		args := []any{}
		if strings.Contains(q, "$1") {
			args = []any{c, pq.Array(ids)}
		}
		rows, e := tx.QueryContext(ctx, q, args...)
		if e != nil {
			return e
		}
		for rows.Next() {
		}
		e = rows.Err()
		rows.Close()
		if e != nil {
			return e
		}
	}
	return nil
}
func deliveryConfigRevision(ctx context.Context, tx *sql.Tx, c maildelivery.Config) error {
	var revision int64
	if e := tx.QueryRowContext(ctx, `SELECT coalesce((SELECT revision FROM integration_settings.settings WHERE id),0)`).Scan(&revision); e != nil {
		return e
	}
	if revision != c.Revision {
		return services.ErrConflict
	}
	return nil
}
func (r *ConfirmationMail) Command(ctx context.Context, a models.StaffProfile, c int64, cmd maildelivery.Command, config maildelivery.Config) (maildelivery.Response, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	out := maildelivery.Response{}
	tx, e := beginTrackedTx(ctx, r.db, nil, a, "confirmation.delivery."+cmd.Action)
	if e != nil {
		return out, e
	}
	defer tx.Rollback()
	if _, e = tx.ExecContext(ctx, `SET LOCAL jit=off;SET LOCAL lock_timeout='5s'`); e != nil {
		return out, e
	}
	if !cmd.Preview {
		if _, e = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('confirmation-mail-receipt:'||$1::text||':'||$2,0))`, a.ID, cmd.RequestKey); e != nil {
			return out, e
		}
	}
	campaign, e := deliveryAccess(ctx, tx, a, c, true)
	if e != nil {
		return out, e
	}
	digest := maildelivery.Hash([]any{c, cmd})
	if !cmd.Preview {
		var old string
		var raw []byte
		e = tx.QueryRowContext(ctx, `SELECT digest,result FROM confirmation.delivery_receipts WHERE actor_id=$1 AND request_key=$2`, a.ID, cmd.RequestKey).Scan(&old, &raw)
		if e == nil {
			if old != digest {
				return out, services.ErrConflict
			}
			var result maildelivery.Result
			if e = json.Unmarshal(raw, &result); e != nil {
				return out, e
			}
			out.Result = &result
			return out, tx.Commit()
		}
		if e != sql.ErrNoRows {
			return out, e
		}
	}
	ids := []int64{}
	expected := map[int64]maildelivery.Target{}
	for _, t := range cmd.Targets {
		ids = append(ids, t.ID)
		expected[t.ID] = t
	}
	// Business request before captured envelope, then mutable delivery job.
	if e = deliveryLockInputs(ctx, tx, c, ids); e != nil {
		return out, e
	}
	// Always lock the captured envelope before its mutable delivery job.
	for _, q := range []string{`SELECT id FROM mail_queue.envelopes WHERE campaign_id=$1 AND id=ANY($2)ORDER BY id FOR UPDATE`, `SELECT notice_id FROM confirmation.deliveries WHERE campaign_id=$1 AND notice_id=ANY($2)ORDER BY notice_id FOR UPDATE`} {
		rows, err := tx.QueryContext(ctx, q, c, pq.Array(ids))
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
	dispatch := cmd.Action == "send" || cmd.Action == "retry" || cmd.Action == "schedule"
	notices, e := deliveryRead(ctx, tx, c, ids, dispatch)
	if e != nil {
		return out, e
	}
	if len(notices) != len(ids) {
		return out, services.ErrNotFound
	}
	for i := range notices {
		n := &notices[i]
		t := expected[n.ID]
		if t.Proof != n.Proof || t.Revision != n.Revision {
			return out, services.ErrConflict
		}
		n.Campaign = campaign.DisplayName()
	}
	if dispatch {
		if !config.Ready {
			return out, deliveryProblem(config.Problem)
		}
		if e = deliveryLockInputs(ctx, tx, c, ids); e != nil {
			return out, e
		}
		if e = deliveryConfigRevision(ctx, tx, config); e != nil {
			return out, e
		}
		if e = deliveryDiagnostics(ctx, tx, c, campaign, notices); e != nil {
			return out, e
		}
	}
	scheduled, e := maildelivery.ScheduledTime(cmd.ScheduleAt)
	if e != nil {
		return out, deliveryProblem(e.Error())
	}
	if dispatch && !scheduled.IsZero() {
		var beforeDeadline bool
		if e = tx.QueryRowContext(ctx, `SELECT bool_and($3::timestamptz<(o.response_due AT TIME ZONE 'America/New_York'))FROM mail_queue.envelopes o WHERE o.campaign_id=$1 AND o.id=ANY($2)`, c, pq.Array(ids), scheduled).Scan(&beforeDeadline); e != nil {
			return out, e
		}
		if !beforeDeadline {
			return out, deliveryProblem("Every scheduled attempt must be before its captured response deadline.")
		}
	}
	warnings := []string{}
	bytes := 0
	basis := []string{}
	for i := range notices {
		n := &notices[i]
		basis = append(basis, n.Basis)
		switch cmd.Action {
		case "send":
			if n.State != "prepared" {
				return out, deliveryProblem("Only prepared notices can be approved for their first delivery.")
			}
		case "retry":
			if n.State != "failed" && n.State != "blocked" {
				return out, deliveryProblem("Retry requires a known non-acceptance or a block before sending. Resolve unknown outcomes first.")
			}
		case "schedule":
			if n.State != "queued" && n.State != "scheduled" {
				return out, deliveryProblem("Only queued work can be rescheduled. A claimed or in-flight attempt cannot be moved.")
			}
		case "cancel":
			if n.State == "accepted" || n.State == "closed" || n.OutboxState == "cancelled" {
				return out, deliveryProblem("This notice is already terminal or cancelled; accepted email cannot be recalled.")
			}
		default:
			if n.State != "uncertain" {
				return out, deliveryProblem("Recovery actions apply only to an uncertain completed or expired attempt.")
			}
		}
		if dispatch {
			if len(n.Diagnostics) > 0 {
				return out, deliveryWarning(n.Diagnostics)
			}
			if n.Message == nil {
				m, err := maildelivery.Render(*n, config)
				if len(n.Attachments) > 0 {
					prepared, ok := cmd.Prepared[n.ID]
					if !ok || prepared.Proof != n.Proof || !maildelivery.SameAttachments(prepared.Message.Attachments, n.Attachments) {
						return out, services.ErrConflict
					}
					m = prepared.Message
				}
				if err != nil {
					return out, deliveryProblem(err.Error())
				}
				n.Message = &m
			} else if n.Message.Composition != config.Composition || !maildelivery.CompatibleWorkspace(*n.Message, config) {
				return out, deliveryProblem("The sender or portal content settings changed. Prepare a new notice; retained message bytes cannot be silently replaced.")
			}
			if n.Message.Digest != maildelivery.Digest(n.Message.MIME) {
				return out, deliveryProblem("The retained message integrity check failed.")
			}
			bytes += len(n.Message.MIME)
			n.Content = contentPointerForDelivery(*n.Message)
		}
	}
	if dispatch {
		if e = deliveryProviderDiagnostics(ctx, tx, notices); e != nil {
			return out, e
		}
		for _, n := range notices {
			if len(n.Diagnostics) > 0 {
				return out, deliveryWarning(n.Diagnostics)
			}
		}
	}
	if bytes > 8<<20 {
		return out, deliveryProblem("These messages exceed the 8 MiB delivery approval limit; select fewer notices.")
	}
	if dispatch {
		warnings = append(warnings, fmt.Sprintf("Approved automatic retry budget: %d. Only confirmed temporary non-acceptance may retry; unknown results require recovery.", cmd.RetryLimit))
		if !scheduled.IsZero() {
			warnings = append(warnings, "First eligible attempt: "+scheduled.In(confirmationLocation()).Format("Jan 2, 2006 3:04 PM MST"))
		}
	}
	if dispatch {
		warnings = append(warnings, "Only these captured recipients and exact messages will be queued. Current task/recipient/access/settings are checked again before sending.", "SMTP acceptance is not inbox delivery or a human read. A lost final acknowledgment blocks automatic retry.")
	}
	if cmd.Action == "cancel" {
		warnings = append(warnings, "Unsent notification work will be cancelled. The portal questions and vendor commitments remain active. A message already entering transport may still be accepted and cannot be recalled.")
	}
	if strings.HasPrefix(cmd.Action, "resolve_") {
		warnings = append(warnings, "This records staff-provided external delivery evidence. It does not query the mail server or prove a human read. Prior SMTP attempts remain immutable.")
	}
	if cmd.Action == "close_uncertain" {
		warnings = append(warnings, "This permanently stops retries while retaining an unknown delivery outcome. It does not prove non-delivery or recall a message.")
	}
	semantic := cmd
	semantic.Preview = false
	semantic.ReviewToken = ""
	token := maildelivery.Hash([]any{c, semantic, notices, basis, config.Signature})
	if cmd.Preview {
		out.Review = &maildelivery.Review{Token: token, Action: cmd.Action, Rows: notices, Warnings: warnings}
		return out, tx.Commit()
	}
	if cmd.ReviewToken == "" || cmd.ReviewToken != token {
		return out, services.ErrConflict
	}
	if dispatch {
		messages := []map[string]any{}
		jobs := []map[string]any{}
		for _, n := range notices {
			messages = append(messages, map[string]any{"id": n.ID, "payload": n.Message, "digest": n.Message.Digest, "composition": n.Message.Composition, "transport": n.Message.Transport, "correlation": n.Message.Correlation, "request_digest": n.Message.RequestDigest})
			jobs = append(jobs, map[string]any{"id": n.ID, "company": n.CompanyID})
		}
		if _, e = tx.ExecContext(ctx, `INSERT INTO confirmation.delivery_messages(notice_id,campaign_id,payload,digest,composition,transport,correlation,request_digest)SELECT id,$2,payload,digest,composition,coalesce(nullif(transport,''),'smtp'),nullif(correlation,''),nullif(request_digest,'') FROM jsonb_to_recordset($1)AS x(id bigint,payload jsonb,digest text,composition text,transport text,correlation text,request_digest text)ON CONFLICT(notice_id)DO NOTHING`, confirmationJSON(messages), c); e != nil {
			return out, e
		}
		if _, e = tx.ExecContext(ctx, `INSERT INTO confirmation.deliveries(notice_id,campaign_id,company_id,state,actor_id,auth_version,config_signature,available_at,retry_limit,retry_remaining)SELECT id,$2,company,'queued',$3,$4,$5,coalesce($6::timestamptz,clock_timestamp()),$7,$7 FROM jsonb_to_recordset($1)AS x(id bigint,company bigint)ON CONFLICT(notice_id)DO UPDATE SET state='queued',actor_id=excluded.actor_id,auth_version=excluded.auth_version,config_signature=excluded.config_signature,available_at=excluded.available_at,retry_limit=excluded.retry_limit,retry_remaining=excluded.retry_remaining,revision=confirmation.deliveries.revision+1,error='',resolution='',lease_token=NULL,lease_until=NULL,intent_at=NULL`, confirmationJSON(jobs), c, a.ID, a.AuthVersion, config.Signature, deliveryScheduledValue(scheduled), cmd.RetryLimit); e != nil {
			return out, e
		}
	} else if cmd.Action == "cancel" || cmd.Action == "close_uncertain" {
		if cmd.Action == "close_uncertain" {
			if _, e = tx.ExecContext(ctx, `UPDATE confirmation.deliveries SET state='closed',resolution='closed_unknown',lease_token=NULL,lease_until=NULL,error='Closed by staff; delivery outcome remains unknown.',revision=revision+1 WHERE campaign_id=$1 AND notice_id=ANY($2)`, c, pq.Array(ids)); e != nil {
				return out, e
			}
		}
		if _, e = tx.ExecContext(ctx, `UPDATE mail_queue.envelopes SET state='cancelled',cancel_reason=$3,revision=revision+1 WHERE campaign_id=$1 AND id=ANY($2)AND state='prepared'`, c, pq.Array(ids), cmd.Reason); e != nil {
			return out, e
		}
		if _, e = tx.ExecContext(ctx, `UPDATE confirmation.outbox original SET state='cancelled',cancel_reason=$3,revision=original.revision+1 FROM mail_queue.envelopes e WHERE original.id=e.confirmation_id AND e.campaign_id=$1 AND e.id=ANY($2)AND original.state='prepared'`, c, pq.Array(ids), cmd.Reason); e != nil {
			return out, e
		}
	} else {
		state, resolution := "accepted", "staff_verified_acceptance"
		if cmd.Action == "resolve_not_accepted" {
			state = "failed"
			resolution = "staff_verified_nonacceptance"
		}
		if _, e = tx.ExecContext(ctx, `UPDATE confirmation.deliveries d SET state=CASE WHEN $3='failed'AND o.state='cancelled'THEN 'cancelled'ELSE $3 END,resolution=$4,error='',lease_token=NULL,lease_until=NULL,revision=d.revision+1 FROM mail_queue.envelopes o WHERE d.notice_id=o.id AND d.campaign_id=$1 AND d.notice_id=ANY($2)`, c, pq.Array(ids), state, resolution); e != nil {
			return out, e
		}
	}
	// One set-based append captures selected recipients and the initiating human.
	if _, e = tx.ExecContext(ctx, `INSERT INTO confirmation.delivery_events(notice_id,campaign_id,attempt,action,state,actor_id,actor_label,reason,evidence,next_attempt_at,retry_remaining)SELECT o.id,o.campaign_id,coalesce(d.attempt,0),$3,coalesce(d.state,CASE WHEN o.state='cancelled'THEN 'cancelled'ELSE 'prepared'END),$4,$5,$6,$7,CASE WHEN d.state='queued'THEN d.available_at END,d.retry_remaining FROM mail_queue.envelopes o LEFT JOIN confirmation.deliveries d ON d.notice_id=o.id WHERE o.campaign_id=$1 AND o.id=ANY($2)`, c, pq.Array(ids), cmd.Action, a.ID, strings.TrimSpace(a.FirstName+" "+a.LastName), cmd.Reason, cmd.Evidence); e != nil {
		return out, e
	}
	result := maildelivery.Result{Count: len(notices), Message: "Reviewed delivery changes saved. Preparation and queue approval are not proof of sending."}
	if _, e = tx.ExecContext(ctx, `INSERT INTO confirmation.delivery_receipts(actor_id,request_key,digest,result)VALUES($1,$2,$3,$4)`, a.ID, cmd.RequestKey, digest, confirmationJSON(result)); e != nil {
		return out, e
	}
	out.Result = &result
	return out, tx.Commit()
}
func contentPointerForDelivery(m maildelivery.Message) *maildelivery.Content {
	v := m.Content()
	return &v
}

func deliveryScheduledValue(t time.Time) any {
	if t.IsZero() {
		return nil
	}
	return t
}
