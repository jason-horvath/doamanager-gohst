package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"github.com/lib/pq"
	"gohst/app/confirmation"
	"gohst/app/maildelivery"
	"gohst/app/models"
	"gohst/app/services"
	"sort"
	"strings"
	"time"
)

type MailDelivery struct{ db *sql.DB }

type ConfirmationMail = MailDelivery

func NewMailDelivery(db *sql.DB) *MailDelivery { return &MailDelivery{db} }

func NewConfirmationMail(db *sql.DB) *ConfirmationMail { return &MailDelivery{db} }
func deliveryAccess(ctx context.Context, tx *sql.Tx, a models.StaffProfile, c int64, write bool) (models.Campaign, error) {
	if write {
		if _, e := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock_shared(617230550)`); e != nil {
			return models.Campaign{}, e
		}
		if _, e := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(617230421,$1::integer)`, c); e != nil {
			return models.Campaign{}, e
		}
	}
	if e := libraryAccess(ctx, tx, a); e != nil {
		return models.Campaign{}, e
	}
	return flightCampaign(ctx, tx, c, false)
}

const deliveryState = `CASE WHEN d.state='queued'AND d.available_at>transaction_timestamp()THEN 'scheduled'ELSE coalesce(d.state,CASE WHEN o.state='cancelled'THEN 'cancelled'ELSE 'prepared'END)END`
const deliveryFrom = `mail_queue.envelopes o LEFT JOIN crm.companies co ON co.id=o.company_id LEFT JOIN confirmation.deliveries d ON d.notice_id=o.id`
const deliveryColumns = `o.id,o.campaign_id,o.company_id,coalesce(o.contact_id,0),o.request_id,o.name,o.email,o.subject,o.state,o.revision,o.kind,coalesce(co.name,''),` + deliveryState + `,coalesce(d.revision,0),coalesce(d.attempt,0),o.created_at,d.updated_at,d.accepted_at,d.cancel_requested_at,coalesce(d.error,''),coalesce(d.resolution,''),coalesce(jsonb_array_length(o.payload->'rows'),0),md5(o.payload::text),coalesce(d.actor_id,0),coalesce(d.auth_version,0),coalesce(d.lease_token,''),coalesce(d.config_signature,''),d.available_at,coalesce(d.retry_remaining,0),coalesce(d.retry_limit,0),coalesce(d.last_code,''),coalesce(d.last_stage,''),o.origin,o.source_id,o.request_revision,o.response_due`

func deliveryScan(row scanner) (maildelivery.Notice, error) {
	var n maildelivery.Notice
	var originalRevision int64
	var bodyDigest string
	e := row.Scan(&n.ID, &n.CampaignID, &n.CompanyID, &n.ContactID, &n.RequestID, &n.Name, &n.Email, &n.Subject, &n.OutboxState, &originalRevision, &n.Kind, &n.Vendor, &n.State, &n.Revision, &n.Attempt, &n.CreatedAt, &n.UpdatedAt, &n.AcceptedAt, &n.CancelRequestedAt, &n.Error, &n.Resolution, &n.Items, &bodyDigest, &n.ActorID, &n.AuthVersion, &n.Lease, &n.ConfigSignature, &n.AvailableAt, &n.RetryRemaining, &n.RetryLimit, &n.LastCode, &n.LastStage, &n.Origin, &n.SourceID, &n.RequestRevision, &n.ResponseDue)
	n.Diagnostics = []string{}
	n.Proof = maildelivery.Hash([]any{n.ID, originalRevision, n.Revision, n.State, n.OutboxState, bodyDigest})
	return n, e
}
func deliveryRead(ctx context.Context, tx *sql.Tx, c int64, ids []int64, full bool) ([]maildelivery.Notice, error) {
	rows, e := tx.QueryContext(ctx, `SELECT `+deliveryColumns+` FROM `+deliveryFrom+` WHERE o.campaign_id=$1 AND o.id=ANY($2)ORDER BY o.id`, c, pq.Array(ids))
	if e != nil {
		return nil, e
	}
	out := []maildelivery.Notice{}
	for rows.Next() {
		n, err := deliveryScan(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, n)
	}
	e = rows.Err()
	rows.Close()
	if e == nil {
		e = deliveryAttachmentState(ctx, tx, out)
	}
	if e != nil || !full {
		return out, e
	}
	var size int64
	if e = tx.QueryRowContext(ctx, `SELECT coalesce(sum(octet_length(o.payload::text)+coalesce(octet_length(m.payload::text),0)),0)FROM mail_queue.envelopes o LEFT JOIN confirmation.delivery_messages m ON m.notice_id=o.id WHERE o.campaign_id=$1 AND o.id=ANY($2)`, c, pq.Array(ids)).Scan(&size); e != nil {
		return nil, e
	}
	if size > 32<<20 {
		return nil, deliveryProblem("These messages exceed the 32 MiB retained-content review limit; select fewer notices.")
	}
	byID := map[int64]*maildelivery.Notice{}
	for i := range out {
		byID[out[i].ID] = &out[i]
	}
	raw, e := tx.QueryContext(ctx, `SELECT o.id,o.payload,m.payload FROM mail_queue.envelopes o LEFT JOIN confirmation.delivery_messages m ON m.notice_id=o.id WHERE o.campaign_id=$1 AND o.id=ANY($2)`, c, pq.Array(ids))
	if e != nil {
		return nil, e
	}
	defer raw.Close()
	for raw.Next() {
		var id int64
		var payload, message []byte
		if e = raw.Scan(&id, &payload, &message); e != nil {
			return nil, e
		}
		n := byID[id]
		n.Payload = payload
		if len(message) > 0 {
			var m maildelivery.Message
			if e = json.Unmarshal(message, &m); e != nil {
				return nil, e
			}
			n.Message = &m
			v := m.Content()
			n.Content = &v
		}
	}
	return out, raw.Err()
}
func (r *ConfirmationMail) Page(ctx context.Context, a models.StaffProfile, c int64, q maildelivery.Query, id int64, h int) (maildelivery.Page, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	p := maildelivery.Page{CampaignID: c, Query: q, Rows: []maildelivery.Notice{}, Counts: []maildelivery.Count{}, Vendors: []maildelivery.Vendor{}, History: []maildelivery.Event{}, HistoryPage: h}
	tx, e := beginTrackedTx(ctx, r.db, &sql.TxOptions{Isolation: sql.LevelRepeatableRead}, a, "confirmation.delivery.read")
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
	groups, e := tx.QueryContext(ctx, `SELECT `+deliveryState+`,count(*)FROM `+deliveryFrom+` WHERE o.campaign_id=$1 GROUP BY 1 ORDER BY 1`, c)
	if e != nil {
		return p, e
	}
	for groups.Next() {
		var v maildelivery.Count
		if e = groups.Scan(&v.State, &v.Total); e != nil {
			break
		}
		p.Counts = append(p.Counts, v)
	}
	if e == nil {
		e = groups.Err()
	}
	groups.Close()
	if e != nil {
		return p, e
	}
	vendors, e := tx.QueryContext(ctx, `SELECT DISTINCT o.company_id,coalesce(co.name,'')FROM mail_queue.envelopes o LEFT JOIN crm.companies co ON co.id=o.company_id WHERE o.campaign_id=$1 ORDER BY 2,1`, c)
	if e != nil {
		return p, e
	}
	for vendors.Next() {
		var v maildelivery.Vendor
		if e = vendors.Scan(&v.ID, &v.Name); e != nil {
			break
		}
		p.Vendors = append(p.Vendors, v)
	}
	if e == nil {
		e = vendors.Err()
	}
	vendors.Close()
	if e != nil {
		return p, e
	}
	where := ` WHERE o.campaign_id=$1 AND($2='all'OR ` + deliveryState + `=$2)AND($3='all'OR o.kind=$3)AND($4::bigint=0 OR o.company_id=$4)AND($5=''OR concat_ws(' ',o.name,o.email,o.subject,co.name)ILIKE $6)`
	args := []any{c, q.State, q.Kind, q.Vendor, q.Search, literalSearch(q.Search)}
	if e = tx.QueryRowContext(ctx, `SELECT count(*)FROM `+deliveryFrom+where, args...).Scan(&p.Filtered); e != nil {
		return p, e
	}
	args = append(args, (q.Page-1)*50)
	rows, e := tx.QueryContext(ctx, `SELECT `+deliveryColumns+` FROM `+deliveryFrom+where+` ORDER BY o.id DESC LIMIT 51 OFFSET $7`, args...)
	if e != nil {
		return p, e
	}
	for rows.Next() {
		n, err := deliveryScan(rows)
		if err != nil {
			e = err
			break
		}
		p.Rows = append(p.Rows, n)
	}
	if e == nil {
		e = rows.Err()
	}
	rows.Close()
	if e != nil {
		return p, e
	}
	if e = deliveryAttachmentState(ctx, tx, p.Rows); e != nil {
		return p, e
	}
	p.HasMore = len(p.Rows) > 50
	if p.HasMore {
		p.Rows = p.Rows[:50]
	}
	if id > 0 {
		items, err := deliveryRead(ctx, tx, c, []int64{id}, true)
		if err != nil {
			return p, err
		}
		if len(items) != 1 {
			return p, sql.ErrNoRows
		}
		items[0].Campaign = p.Campaign
		if e = deliveryDiagnostics(ctx, tx, c, campaign, items); e != nil {
			return p, e
		}
		p.Detail = &items[0]
		if e = deliveryProviderHistory(ctx, tx, &p, id, q.ProviderPage); e != nil {
			return p, e
		}
		p.History, e = deliveryHistory(ctx, tx, c, id, h)
		if e != nil {
			return p, e
		}
		p.HistoryMore = len(p.History) > 25
		if p.HistoryMore {
			p.History = p.History[:25]
		}
	}
	return p, tx.Commit()
}
func deliveryHistory(ctx context.Context, tx *sql.Tx, c, id int64, page int) ([]maildelivery.Event, error) {
	rows, e := tx.QueryContext(ctx, `SELECT id,notice_id,attempt,action,state,actor_label,reason,evidence,code,stage,created_at,next_attempt_at,retry_remaining FROM confirmation.delivery_events WHERE campaign_id=$1 AND notice_id=$2 ORDER BY id DESC LIMIT 26 OFFSET $3`, c, id, (page-1)*25)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := []maildelivery.Event{}
	for rows.Next() {
		var v maildelivery.Event
		if e = rows.Scan(&v.ID, &v.NoticeID, &v.Attempt, &v.Action, &v.State, &v.Actor, &v.Reason, &v.Evidence, &v.Code, &v.Stage, &v.At, &v.NextAt, &v.Retries); e != nil {
			return nil, e
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// Two candidate reads (one per kind), not one database request per recipient or question.
func deliveryDiagnostics(ctx context.Context, tx *sql.Tx, c int64, p models.Campaign, notices []maildelivery.Notice) error {
	ids := []int64{}
	kindIDs := map[string][]int64{}
	items := map[int64][]maildelivery.Item{}
	unique := map[string]map[int64]bool{}
	for i := range notices {
		n := &notices[i]
		ids = append(ids, n.ID)
		if n.Kind == "rfp" || n.Kind == "staff_copy" {
			continue
		}
		var payload maildelivery.Payload
		if json.Unmarshal(n.Payload, &payload) != nil || len(payload.Rows) == 0 {
			return deliveryProblem("A captured message has invalid question data.")
		}
		items[n.ID] = payload.Rows
		if unique[n.Kind] == nil {
			unique[n.Kind] = map[int64]bool{}
		}
		for _, item := range payload.Rows {
			unique[n.Kind][item.ID] = true
		}
		if n.OutboxState != "prepared" {
			n.Diagnostics = append(n.Diagnostics, "This original notice was cancelled.")
		}
		if p.RowStatus != 1 || p.HideFromVendors != 0 || p.StageID == 3 || p.StageID == 4 || n.Kind == "reconfirm" && p.StageID == 2 {
			n.Diagnostics = append(n.Diagnostics, "This campaign no longer accepts this confirmation workflow.")
		}
	}
	for k, values := range unique {
		if len(values) > 5000 {
			return deliveryProblem("Review at most 5,000 distinct questions of each kind in one operation.")
		}
		for id := range values {
			kindIDs[k] = append(kindIDs[k], id)
		}
		sort.Slice(kindIDs[k], func(i, j int) bool { return kindIDs[k][i] < kindIDs[k][j] })
	}
	current := map[string]map[int64]confirmation.Row{}
	for kind, targets := range kindIDs {
		rows, _, e := readConfirmationRows(ctx, tx, c, confirmation.Query{Kind: kind, State: "all", Page: 1}, targets, true)
		if e != nil {
			return e
		}
		current[kind] = map[int64]confirmation.Row{}
		for _, row := range rows {
			current[kind][row.Question.TargetID] = row
		}
	}
	type identity struct{ contact, company, role, portal bool }
	valid := map[int64]identity{}
	rows, e := tx.QueryContext(ctx, `SELECT o.id,coalesce(ct.company_id=o.company_id AND ct.business_status=1 AND NOT ct.is_deleted AND lower(ct.email)=lower(o.email),false),coalesce(co.type_id=3 AND co.business_status=1 AND NOT co.is_deleted,false),EXISTS(SELECT 1 FROM rfp.campaign_contacts rc WHERE rc.campaign_id=o.campaign_id AND rc.contact_id=o.contact_id AND rc.availability),EXISTS(SELECT 1 FROM portal.memberships m JOIN portal.membership_contacts mc ON mc.membership_id=m.id AND mc.company_id=m.company_id JOIN users u ON u.id=m.account_id JOIN roles ur ON ur.id=u.role_id WHERE m.company_id=o.company_id AND m.state='active'AND mc.contact_id=o.contact_id AND u.active AND ur.name='vendor'AND lower(u.email)=lower(o.email)) FROM mail_queue.envelopes o LEFT JOIN crm.contacts ct ON ct.id=o.contact_id LEFT JOIN crm.companies co ON co.id=o.company_id WHERE o.campaign_id=$1 AND o.id=ANY($2)`, c, pq.Array(ids))
	if e != nil {
		return e
	}
	for rows.Next() {
		var id int64
		var v identity
		if e = rows.Scan(&id, &v.contact, &v.company, &v.role, &v.portal); e != nil {
			break
		}
		valid[id] = v
	}
	if e == nil {
		e = rows.Err()
	}
	rows.Close()
	if e != nil {
		return e
	}
	for i := range notices {
		n := &notices[i]
		if n.Kind == "staff_copy" {
			continue
		}
		v := valid[n.ID]
		if !maildelivery.SingleAddress(n.Email) {
			n.Diagnostics = append(n.Diagnostics, "The captured recipient is not a single valid email address.")
		}
		if !v.contact {
			n.Diagnostics = append(n.Diagnostics, "Contact ownership, active state or email changed; prepare a fresh notice.")
		}
		if !v.company {
			n.Diagnostics = append(n.Diagnostics, "The vendor company is unavailable.")
		}
		if !v.role {
			n.Diagnostics = append(n.Diagnostics, "The contact no longer has this campaign's availability responsibility.")
		}
		if !v.portal {
			n.Diagnostics = append(n.Diagnostics, "The recipient needs an active vendor portal account linked to this contact.")
		}
		if n.Kind == "rfp" {
			continue
		}
		invalid := 0
		proofs := []string{}
		for _, item := range items[n.ID] {
			row, ok := current[n.Kind][item.ID]
			if !ok || row.RequestID != n.RequestID || row.Generation != item.Generation || row.State != "pending" || row.Stale || row.Expired || !row.Question.Available || row.Question.CompanyID != n.CompanyID {
				invalid++
			}
			proofs = append(proofs, row.Proof)
		}
		if invalid > 0 {
			n.Diagnostics = append(n.Diagnostics, confirmationID(int64(invalid))+" captured questions changed, were answered, expired or were withdrawn. Prepare a new notice for current pending questions.")
		}
		n.Basis = maildelivery.Hash([]any{n.Proof, proofs, n.Diagnostics})
	}
	if e := deliveryRFPBatchDiagnostics(ctx, tx, c, notices); e != nil {
		return e
	}
	if e := deliveryCoordinationDiagnostics(ctx, tx, c, notices); e != nil {
		return e
	}
	return deliveryProviderDiagnostics(ctx, tx, notices)
}
func deliveryWarning(diagnostics []string) error {
	return deliveryProblem(strings.Join(diagnostics, " "))
}

func deliveryProblem(message string) error {
	return &services.ValidationError{Fields: map[string]string{"_form": message}}
}
