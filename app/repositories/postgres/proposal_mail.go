package postgres

import (
	"context"
	"database/sql"
	"fmt"
	"gohst/app/maildelivery"
	"gohst/app/models"
	"gohst/app/proposalmail"
	"gohst/app/services"
	"time"
)

type ProposalMail struct{ db *sql.DB }

func NewProposalMail(db *sql.DB) *ProposalMail { return &ProposalMail{db} }

const proposalMailAttention = `(m.provider_state IN('bounced','dropped','complaint','unsubscribed')OR m.state IN('failed','blocked','uncertain')OR(m.state IN('queued','scheduled','checking','sending')AND coalesce(m.updated_at,m.prepared_at)<transaction_timestamp()-interval '30 minutes'AND(m.next_attempt_at IS NULL OR m.next_attempt_at<transaction_timestamp())))`
const proposalMailActive = `m.state IN('queued','scheduled','checking','sending','pending')`

func (r *ProposalMail) Page(ctx context.Context, a models.StaffProfile, c int64, q proposalmail.Query, export bool) (proposalmail.Page, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	p := proposalmail.Page{CampaignID: c, Query: q, Rows: []proposalmail.Row{}, Sources: []proposalmail.Count{}, Vendors: []proposalmail.Vendor{}, ReadAt: time.Now()}
	tx, e := beginTrackedTx(ctx, r.db, &sql.TxOptions{Isolation: sql.LevelRepeatableRead}, a, "proposal.mail.queue")
	if e != nil {
		return p, e
	}
	defer tx.Rollback()
	if _, e = tx.ExecContext(ctx, `SET LOCAL jit=off`); e != nil {
		return p, e
	}
	campaign, e := deliveryAccess(ctx, tx, a, c, false)
	if e != nil {
		return p, e
	}
	p.Campaign = campaign.DisplayName()
	if e = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM mail_archive.current a JOIN mail_archive.snapshots s ON s.id=a.snapshot_id AND s.state='complete')`).Scan(&p.HistoricalImported); e != nil {
		return p, e
	}
	var latest *time.Time
	var eventID int64
	if e = tx.QueryRowContext(ctx, `SELECT count(*),count(*)FILTER(WHERE `+proposalMailAttention+`),count(*)FILTER(WHERE `+proposalMailActive+`),count(*)FILTER(WHERE m.state='accepted'),count(*)FILTER(WHERE m.state IN('held','prepared')),count(*)FILTER(WHERE m.state='scheduled'),min(m.prepared_at)FILTER(WHERE `+proposalMailActive+`),min(m.next_attempt_at),max(coalesce(m.updated_at,m.prepared_at))FROM mail_queue.proposal_messages m WHERE m.campaign_id=$1`, c).Scan(&p.Metrics.Total, &p.Metrics.Attention, &p.Metrics.Active, &p.Metrics.Accepted, &p.Metrics.Held, &p.Metrics.Scheduled, &p.Metrics.Oldest, &p.Metrics.Next, &latest); e != nil {
		return p, e
	}
	if e = tx.QueryRowContext(ctx, `SELECT coalesce(max(id),0)FROM confirmation.delivery_events WHERE campaign_id=$1`, c).Scan(&eventID); e != nil {
		return p, e
	}
	p.Token = maildelivery.Hash([]any{p.Metrics, latest, eventID})
	rows, e := tx.QueryContext(ctx, `SELECT source,count(*)FROM mail_queue.proposal_messages WHERE campaign_id=$1 GROUP BY source ORDER BY source`, c)
	if e != nil {
		return p, e
	}
	for rows.Next() {
		var v proposalmail.Count
		if e = rows.Scan(&v.Key, &v.Count); e != nil {
			break
		}
		p.Sources = append(p.Sources, v)
	}
	if e == nil {
		e = rows.Err()
	}
	rows.Close()
	if e != nil {
		return p, e
	}
	rows, e = tx.QueryContext(ctx, `SELECT m.company_id,coalesce(max(v.name),max(nullif(m.vendor_label,'')),'Unresolved vendor')FROM mail_queue.proposal_messages m LEFT JOIN crm.companies v ON v.id=m.company_id WHERE m.campaign_id=$1 GROUP BY m.company_id ORDER BY 2,1`, c)
	if e != nil {
		return p, e
	}
	for rows.Next() {
		var v proposalmail.Vendor
		if e = rows.Scan(&v.ID, &v.Name); e != nil {
			break
		}
		p.Vendors = append(p.Vendors, v)
	}
	if e == nil {
		e = rows.Err()
	}
	rows.Close()
	if e != nil {
		return p, e
	}
	from := ` FROM mail_queue.proposal_messages m LEFT JOIN crm.companies vendor ON vendor.id=m.company_id LEFT JOIN users preparer ON preparer.id=m.prepared_by LEFT JOIN users approver ON approver.id=m.approved_by`
	where := ` WHERE m.campaign_id=$1 AND($2='all'OR m.source=$2)AND($3='all'OR m.purpose=$3)AND($4='all'OR m.state=$4)AND($5='all'OR($5='attention'AND ` + proposalMailAttention + `)OR($5='active'AND ` + proposalMailActive + `)OR($5='accepted'AND m.state='accepted'))AND($6::bigint=0 OR m.company_id=$6)AND($7=''OR concat_ws(' ',m.recipient_name,m.recipient_email,m.subject,coalesce(nullif(m.vendor_label,''),vendor.name))ILIKE $8)AND($9=''OR m.prepared_at>=nullif($9,'')::date AT TIME ZONE 'America/New_York')AND($10=''OR m.prepared_at<(nullif($10,'')::date+1)AT TIME ZONE 'America/New_York')AND($11::bigint=0 OR m.type_id=$11)`
	args := []any{c, q.Source, q.Purpose, q.State, q.View, q.Vendor, q.Search, literalSearch(q.Search), q.From, q.To, q.TypeID}
	if e = tx.QueryRowContext(ctx, `SELECT count(*)`+from+where, args...).Scan(&p.Filtered); e != nil {
		return p, e
	}
	if export && p.Filtered > 10000 {
		return p, deliveryProblem("This export exceeds 10,000 messages. Narrow the filters; no rows were truncated.")
	}
	order := map[string]string{"newest": "m.prepared_at DESC NULLS LAST,m.source,m.source_id DESC", "oldest": "m.prepared_at ASC NULLS LAST,m.source,m.source_id", "next": "m.next_attempt_at ASC NULLS LAST,m.source,m.source_id", "updated": "m.updated_at DESC NULLS LAST,m.source,m.source_id DESC"}[q.Sort]
	limit, offset := 51, (q.Page-1)*50
	if export {
		limit = 10001
		offset = 0
	}
	args = append(args, limit, offset)
	selectCols := `m.source,m.source_id,m.company_id,coalesce(nullif(m.vendor_label,''),vendor.name,'Unresolved vendor'),m.recipient_name,m.recipient_email,m.subject,m.purpose,m.state,m.prepared_at,m.updated_at,m.accepted_at,m.opened_at,m.next_attempt_at,m.attempts,m.retry_remaining,m.error,m.last_code,m.last_stage,coalesce(nullif(m.source_actor,''),nullif(trim(concat_ws(' ',preparer.firstname,preparer.lastname)),''),'Unknown'),coalesce(nullif(trim(concat_ws(' ',approver.firstname,approver.lastname)),''),'Not approved'),m.transport_supported,` + proposalMailAttention + `,m.revision,m.earlier_sent_at,m.delivery_id,m.type_label,m.provider_state,m.provider_delivered_at`
	rows, e = tx.QueryContext(ctx, `SELECT `+selectCols+from+where+` ORDER BY `+order+` LIMIT $12 OFFSET $13`, args...)
	if e != nil {
		return p, e
	}
	for rows.Next() {
		var v proposalmail.Row
		if e = rows.Scan(&v.Source, &v.ID, &v.CompanyID, &v.Vendor, &v.Recipient, &v.Email, &v.Subject, &v.Purpose, &v.State, &v.PreparedAt, &v.UpdatedAt, &v.AcceptedAt, &v.OpenedAt, &v.NextAt, &v.Attempts, &v.Retries, &v.Error, &v.Code, &v.Stage, &v.PreparedBy, &v.ApprovedBy, &v.Supported, &v.Attention, &v.Revision, &v.EarlierSentAt, &v.DeliveryID, &v.TypeLabel, &v.ProviderState, &v.ProviderDeliveredAt); e != nil {
			break
		}
		if v.DeliveryID != nil {
			v.DetailURL = fmt.Sprintf("/campaigns/%d/email-queue/delivery/%d", c, *v.DeliveryID)
			switch v.State {
			case "failed", "blocked":
				v.Action = "Review and retry"
			case "uncertain":
				v.Action = "Reconcile unknown outcome"
			case "scheduled", "queued":
				v.Action = "Review schedule / cancel"
			case "prepared":
				v.Action = "Review and approve"
			default:
				v.Action = "Message and attempt history"
			}
		} else {
			v.DetailURL = fmt.Sprintf("/campaigns/%d/email-queue/history/%d", c, v.ID)
			v.Action = "Original message and source history"
		}
		p.Rows = append(p.Rows, v)
	}
	if e == nil {
		e = rows.Err()
	}
	rows.Close()
	if e != nil {
		return p, e
	}
	p.More = !export && len(p.Rows) > 50
	if p.More {
		p.Rows = p.Rows[:50]
	}

	typeRows, err := tx.QueryContext(ctx, `SELECT DISTINCT type_id,type_label FROM mail_queue.proposal_messages WHERE campaign_id=$1 AND source='legacy'ORDER BY type_label,type_id`, c)
	if err != nil {
		return p, err
	}
	for typeRows.Next() {
		var option proposalmail.TypeOption
		if err = typeRows.Scan(&option.ID, &option.Label); err != nil {
			break
		}
		if option.Label == "" {
			option.Label = fmt.Sprintf("Unresolved type #%d", option.ID)
		}
		p.Types = append(p.Types, option)
	}
	if err == nil {
		err = typeRows.Err()
	}
	typeRows.Close()
	if err != nil {
		return p, err
	}
	return p, tx.Commit()
}

var _ services.ProposalMailRepository = (*ProposalMail)(nil)
