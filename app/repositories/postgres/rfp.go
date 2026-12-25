package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/lib/pq"
	"gohst/app/models"
	"gohst/app/services"
	"net/mail"
	"sort"
	"strings"
	"time"
)

type RFPs struct{ db *sql.DB }

func NewRFPs(db *sql.DB) *RFPs { return &RFPs{db} }

const rfpColumns = `coalesce((SELECT to_char(d.vendor_due,'YYYY-MM-DD HH24:MI:SS') FROM rfp.campaign_settings d WHERE d.campaign_id=q.campaign_id),p.due_raw),q.native,q.id,q.campaign_id,q.company_id,coalesce(p.name,''),c.name,q.state,q.revision,q.message,q.note,q.decline_reason,q.updated_at,q.submitted_at,(SELECT count(*)FROM mail_queue.envelopes e LEFT JOIN confirmation.deliveries d ON d.notice_id=e.id WHERE e.origin='rfp'AND e.request_id=q.id AND e.state='prepared'AND d.notice_id IS NULL)`
const rfpFrom = `rfp.requests q JOIN crm.companies c ON c.id=q.company_id JOIN legacy.current_snapshot snap ON true JOIN readmodel.effective_campaigns p ON p.snapshot_id=snap.snapshot_id AND p.id=q.campaign_id`

func scanRFP(row scanner) (models.RFPRequest, error) {
	var p models.RFPRequest
	err := row.Scan(&p.ResponseDue, &p.Native, &p.ID, &p.CampaignID, &p.CompanyID, &p.CampaignName, &p.CompanyName, &p.State, &p.Revision, &p.Message, &p.Note, &p.DeclineReason, &p.UpdatedAt, &p.SubmittedAt, &p.HeldDeliveries)
	return p, notVendorFound(err)
}
func readRFP(ctx context.Context, tx *sql.Tx, id, company int64, lock bool) (models.RFPRequest, error) {
	suffix := ""
	if lock {
		suffix = " FOR UPDATE OF q"
	}
	return scanRFP(tx.QueryRowContext(ctx, "SELECT "+rfpColumns+" FROM "+rfpFrom+" WHERE q.id=$1 AND q.company_id=$2"+suffix, id, company))
}
func rfpError(message string) error {
	return &services.ValidationError{Fields: map[string]string{"_form": message}}
}

// Every vendor read/command rechecks the explicit membership, contact and account.
// Share locks in write transactions serialize revocation/deletion with submission.
func authorizeRFP(ctx context.Context, tx *sql.Tx, a models.StaffProfile, company int64, write bool) (int64, error) {
	var contact int64
	locks := " FOR SHARE OF m,c,u,ct"
	if write {
		locks = " FOR UPDATE OF u FOR SHARE OF m,c,ct"
	}
	err := tx.QueryRowContext(ctx, `SELECT ct.id FROM portal.memberships m JOIN crm.companies c ON c.id=m.company_id JOIN users u ON u.id=m.account_id JOIN roles role ON role.id=u.role_id JOIN portal.membership_contacts mc ON mc.membership_id=m.id AND mc.company_id=m.company_id JOIN crm.contacts ct ON ct.id=mc.contact_id AND ct.company_id=mc.company_id WHERE m.account_id=$1 AND m.company_id=$2 AND m.state='active' AND u.active AND role.name='vendor' AND u.auth_version=$3 AND `+eligibleVendor+` AND `+eligibleContact+` ORDER BY ct.id LIMIT 1`+locks, a.ID, company, a.AuthVersion).Scan(&contact)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, services.ErrForbidden
	}
	return contact, err
}
func campaignRFPState(ctx context.Context, tx *sql.Tx, campaign int64) (int64, models.RFPBrief, string, error) {
	var b models.RFPBrief
	var s int64
	var stage, row, hidden int
	var rules, complete bool
	err := tx.QueryRowContext(ctx, `SELECT p.snapshot_id,p.name,coalesce(c.name,''),p.start_raw,p.end_raw,coalesce(to_char(settings.vendor_due,'YYYY-MM-DD HH24:MI:SS'),p.due_raw),coalesce(to_char(settings.client_due,'YYYY-MM-DD HH24:MI:SS'),p.client_due_raw),coalesce((SELECT string_agg(DISTINCT coalesce(nullif(m.short_name,''),m.name),' · ') FROM readmodel.effective_campaign_markets cm JOIN readmodel.markets m ON m.snapshot_id=cm.snapshot_id AND m.id=cm.market_id WHERE cm.snapshot_id=p.snapshot_id AND cm.campaign_id=p.id),''),coalesce((SELECT string_agg(t.data->>'content',', ' ORDER BY t.source_id) FROM readmodel.effective_rfp_campaign_rules rr JOIN legacy.records t ON t.snapshot_id=rr.snapshot_id AND t.source_table='lu_advertisingtype' AND t.source_id=ANY(rr.format_ids) WHERE rr.snapshot_id=p.snapshot_id AND rr.campaign_id=p.id),''),coalesce(br.content->>'rfpSpecifics',p.brief->>'rfpSpecifics',''),coalesce(br.content->>'targetAudienceDetails',p.brief->>'targetAudienceDetails',''),coalesce(p.stage_id,0),coalesce(p.row_status,0),coalesce(p.hide_from_vendors,0),(SELECT (metadata->>'version')::integer>=5 FROM legacy.snapshots WHERE id=p.snapshot_id),EXISTS(SELECT 1 FROM readmodel.effective_campaign_markets cm WHERE cm.snapshot_id=p.snapshot_id AND cm.campaign_id=p.id) FROM readmodel.effective_campaigns p JOIN legacy.current_snapshot current ON current.snapshot_id=p.snapshot_id LEFT JOIN crm.companies c ON c.id=p.client_id LEFT JOIN campaign.briefs br ON br.campaign_id=p.id LEFT JOIN rfp.campaign_settings settings ON settings.campaign_id=p.id WHERE p.id=$1`, campaign).Scan(&s, &b.Name, &b.Client, &b.Start, &b.End, &b.Due, &b.ClientDue, &b.Markets, &b.Formats, &b.Specifics, &b.Audience, &stage, &row, &hidden, &complete, &rules)
	if err != nil {
		return s, b, "", notVendorFound(err)
	}
	var content []byte
	if err = tx.QueryRowContext(ctx, `SELECT coalesce(br.content,p.brief),p.budget,coalesce(original.data->>'hardTakeDownDate',''),coalesce(cx.coverage,'') FROM readmodel.effective_campaigns p LEFT JOIN campaign.briefs br ON br.campaign_id=p.id LEFT JOIN readmodel.effective_campaign_context cx ON cx.snapshot_id=p.snapshot_id AND cx.campaign_id=p.id JOIN campaign.effective original ON original.snapshot_id=p.snapshot_id AND original.source_table='proposal' AND original.source_id=p.id WHERE p.snapshot_id=$1 AND p.id=$2`, s, campaign).Scan(&content, &b.Budget, &b.HardTakeDown, &b.Coverage); err != nil {
		return s, b, "", err
	}
	var fields map[string]string
	if err = json.Unmarshal(content, &fields); err != nil {
		return s, b, "", err
	}
	b.Fields = []models.RFPBriefField{}
	for _, field := range []struct{ Key, Label string }{{"addedValueRequirement", "Added value requirements"}, {"creativeDetails", "Creative"}, {"otherMedia", "Other media preference"}, {"restrictedMedia", "Restricted media types"}, {"campaignObjective", "Campaign objectives"}, {"campaignGoal", "Campaign goal / KPI"}, {"reachGoals", "Market TRP / reach goals"}, {"zipCodes", "Target ZIP codes"}, {"counties", "Target counties"}, {"additionalComments", "Additional comments"}} {
		if strings.TrimSpace(fields[field.Key]) != "" {
			b.Fields = append(b.Fields, models.RFPBriefField{Label: field.Label, Content: fields[field.Key]})
		}
	}
	b.Flights = []models.RFPBriefFlight{}
	rows, e := tx.QueryContext(ctx, `SELECT start_raw,end_raw FROM readmodel.effective_campaign_flights WHERE snapshot_id=$1 AND campaign_id=$2 AND row_status=1 ORDER BY start_date,id`, s, campaign)
	if e != nil {
		return s, b, "", e
	}
	for rows.Next() {
		var flight models.RFPBriefFlight
		if e = rows.Scan(&flight.Start, &flight.End); e != nil {
			rows.Close()
			return s, b, "", e
		}
		b.Flights = append(b.Flights, flight)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return s, b, "", err
	}
	blocked := ""
	switch {
	case !complete:
		blocked = "RFP source history has not finished importing yet."
	case row != 1:
		blocked = "This campaign is deleted."
	case hidden == 1:
		blocked = "This campaign is hidden from vendors."
	case stage != 1 && stage != 5 && stage != 6 && stage != 7:
		blocked = "This campaign is closed for RFP responses."
	case !rules:
		blocked = "Select campaign markets before requesting availability."
	}
	return s, b, blocked, nil
}
func rfpDeadline(b models.RFPBrief) string {
	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		return "The campaign deadline could not be verified."
	}
	due, err := time.ParseInLocation("2006-01-02 15:04:05", b.ClientDue, loc)
	if err != nil || !time.Now().Before(due) {
		return "The client RFP deadline has passed or is missing. Contact your DOA team."
	}
	return ""
}
func rfpWritable(q models.RFPRequest, b models.RFPBrief, blocked string) string {
	if blocked != "" {
		return blocked
	}
	if q.State == "submitted" || q.State == "declined" {
		return "This response is submitted and locked. Ask your DOA team to reopen it."
	}
	if q.State == "cancelled" {
		return "This request was cancelled."
	}
	return rfpDeadline(b)
}
func (r *RFPs) Staff(ctx context.Context, campaign, company int64, q string, page int) (models.RFPStaffPage, error) {
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	out := models.RFPStaffPage{CampaignID: campaign, CompanyID: company, Query: q, Page: page, Vendors: []models.RFPVendor{}, Requests: []models.RFPRequest{}, Recipients: []models.RFPRecipient{}}
	tx, err := beginTrackedTx(ctx, r.db, &sql.TxOptions{Isolation: sql.LevelRepeatableRead}, nil, "rfp.go.Staff")
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock_shared($1)`, campaign+711170300000); err != nil {
		return out, err
	}
	s, b, blocked, err := campaignRFPState(ctx, tx, campaign)
	if err != nil {
		return out, err
	}
	out.CampaignName = b.Name
	out.Deadlines = models.RFPDeadlines{VendorDue: b.Due, ClientDue: b.ClientDue}
	e := tx.QueryRowContext(ctx, `SELECT revision FROM rfp.campaign_settings WHERE campaign_id=$1`, campaign).Scan(&out.Deadlines.Revision)
	if e != nil && !errors.Is(e, sql.ErrNoRows) {
		return out, e
	}
	if blocked == "" {
		blocked = rfpDeadline(b)
		if blocked != "" {
			blocked = "The client RFP deadline has passed or is missing. Review the RFP deadlines below before publishing."
		}
	}
	out.BlockReason = blocked
	out.CanRequest = blocked == ""
	if company > 0 {
		if err = tx.QueryRowContext(ctx, `SELECT name FROM crm.companies WHERE id=$1 AND type_id=3`, company).Scan(&out.CompanyName); err != nil {
			return out, notVendorFound(err)
		}
		var eligible int64
		if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM rfp.eligible_units($1,$2,$3,true)`, s, campaign, company).Scan(&eligible); err != nil {
			return out, err
		}
		if eligible == 0 {
			out.CanRequest = false
			out.BlockReason = "This vendor has no eligible inventory for the campaign's markets, formats and exclusions."
		}
		existing, e := scanRFP(tx.QueryRowContext(ctx, "SELECT "+rfpColumns+" FROM "+rfpFrom+" WHERE q.campaign_id=$1 AND q.company_id=$2", campaign, company))
		if e == nil {
			out.Request = &existing
			if existing.State == "submitted" || existing.State == "declined" || existing.State == "cancelled" {
				out.CanRequest = false
				if out.BlockReason == "" {
					out.BlockReason = "Review and reopen this response before publishing another request."
				}
			}
		} else if !errors.Is(e, services.ErrNotFound) {
			return out, e
		}
		rows, e := tx.QueryContext(ctx, `SELECT ct.id,trim(concat_ws(' ',ct.first_name,ct.last_name)),ct.email,coalesce(pc.availability,false),CASE WHEN EXISTS(SELECT 1 FROM legacy.records d WHERE d.snapshot_id=$1 AND d.source_table='company_default_contact' AND (d.data->>'avail')::integer=1 AND (d.data->>'contactId')::bigint IN(SELECT id FROM crm.contacts WHERE company_id=$3)) THEN EXISTS(SELECT 1 FROM legacy.records d WHERE d.snapshot_id=$1 AND d.source_table='company_default_contact' AND (d.data->>'contactId')::bigint=ct.id AND (d.data->>'avail')::integer=1) ELSE coalesce(cr.enabled,false) END FROM crm.contacts ct LEFT JOIN rfp.campaign_contacts pc ON pc.campaign_id=$2 AND pc.contact_id=ct.id LEFT JOIN crm.contact_responsibilities cr ON cr.contact_id=ct.id AND cr.responsibility_key='availability' WHERE ct.company_id=$3 AND ct.business_status=1 AND NOT ct.is_deleted ORDER BY ct.last_name,ct.first_name,ct.id`, s, campaign, company)
		if e != nil {
			return out, e
		}
		for rows.Next() {
			var v models.RFPRecipient
			if e = rows.Scan(&v.ID, &v.Name, &v.Email, &v.Selected, &v.Default); e != nil {
				rows.Close()
				return out, e
			}
			out.Recipients = append(out.Recipients, v)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return out, err
		}
	} else {
		rows, e := tx.QueryContext(ctx, `WITH eligible AS MATERIALIZED(SELECT b.company_id,count(*) n FROM rfp.eligible_units($1,$2,NULL,true) e JOIN readmodel.inventory b ON b.snapshot_id=$1 AND b.id=e.unit_id GROUP BY b.company_id)
 SELECT co.id,co.name,coalesce(eligible.n,0),coalesce(previous.revision,0),coalesce(previous.state,'open'),(SELECT count(*) FROM rfp.campaign_contacts pc JOIN crm.contacts ct ON ct.id=pc.contact_id WHERE pc.campaign_id=$2 AND pc.availability AND ct.company_id=co.id AND ct.business_status=1 AND NOT ct.is_deleted)
 FROM crm.companies co LEFT JOIN eligible ON eligible.company_id=co.id LEFT JOIN rfp.requests previous ON previous.campaign_id=$2 AND previous.company_id=co.id
 WHERE co.type_id=3 AND co.name ILIKE $3 AND (eligible.n>0 OR previous.id IS NOT NULL) ORDER BY co.name,co.id LIMIT 26 OFFSET $4`, s, campaign, literalSearch(q), (page-1)*25)
		if e != nil {
			return out, e
		}
		for rows.Next() {
			var v models.RFPVendor
			if e = rows.Scan(&v.ID, &v.Name, &v.Eligible, &v.Revision, &v.State, &v.SelectedContacts); e != nil {
				rows.Close()
				return out, e
			}
			out.Vendors = append(out.Vendors, v)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return out, err
		}
		if len(out.Vendors) > 25 {
			out.HasMore = true
			out.Vendors = out.Vendors[:25]
		}
	}
	rows, err := tx.QueryContext(ctx, "SELECT "+rfpColumns+" FROM "+rfpFrom+" WHERE q.campaign_id=$1 AND ($2::bigint=0 OR q.company_id=$2) ORDER BY q.updated_at DESC,q.id DESC LIMIT 100", campaign, company)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		v, e := scanRFP(rows)
		if e != nil {
			rows.Close()
			return out, e
		}
		out.Requests = append(out.Requests, v)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return out, err
	}
	return out, tx.Commit()
}
func rfpAudit(ctx context.Context, tx *sql.Tx, a models.StaffProfile, q models.RFPRequest, action string, data any) error {
	raw, err := json.Marshal(data)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO rfp.audit_events(request_id,campaign_id,actor_id,action,metadata) VALUES($1,$2,$3,$4,$5)`, q.ID, q.CampaignID, a.ID, action, string(raw))
	return err
}
func rfpActivity(ctx context.Context, tx *sql.Tx, a models.StaffProfile, q models.RFPRequest, kind, title string) error {
	var owner, csr int64
	if err := tx.QueryRowContext(ctx, `SELECT coalesce(p.owner_id,0),coalesce(p.csr_id,0) FROM readmodel.effective_campaigns p JOIN legacy.current_snapshot c ON c.snapshot_id=p.snapshot_id WHERE p.id=$1`, q.CampaignID).Scan(&owner, &csr); err != nil {
		return err
	}
	category := "vendor"
	if strings.HasPrefix(kind, "rfp_request_") {
		category = "sales"
	}
	_, err := PublishActivity(ctx, tx, models.ActivityDraft{OperationKey: fmt.Sprintf("rfp:%d:%d:%s", q.ID, q.Revision, kind), EventType: kind, Category: category, SubjectType: "proposal", SubjectID: q.CampaignID, CampaignID: q.CampaignID, ActorID: a.ID, Title: title, Summary: q.CompanyName + " · " + q.CampaignName, RelatedLegacyUsers: []int64{owner, csr}, Metadata: map[string]any{"companyId": q.CompanyID, "companyName": q.CompanyName, "vendorName": q.CompanyName, "proposalTitle": q.CampaignName, "proposalId": q.CampaignID, "campaignName": q.CampaignName, "declined": q.State == "declined", "declineReason": q.DeclineReason, "note": q.DeclineReason, "rfpCompanyId": q.CompanyID}})
	return err
}

func (r *RFPs) Create(ctx context.Context, a models.StaffProfile, campaign, company int64, c models.RFPCreate) (models.RFPRequest, error) {
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	var out models.RFPRequest
	tx, err := beginTrackedTx(ctx, r.db, nil, a, "rfp.go.Create")
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	if err = verifyRFPStaff(ctx, tx, a); err != nil {
		return out, err
	}
	out, err = createRFPTx(ctx, tx, a, campaign, company, c, true)
	if err != nil {
		return out, err
	}
	return out, tx.Commit()
}
func createRFPTx(ctx context.Context, tx *sql.Tx, a models.StaffProfile, campaign, company int64, c models.RFPCreate, publishActivity bool) (models.RFPRequest, error) {
	var out models.RFPRequest
	var err error

	if _, err = vendorCompany(ctx, tx, company); err != nil {
		return out, err
	}
	// Serialize recipients and publish/re-publish for the campaign/company pair.
	if _, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,7111702))`, fmt.Sprintf("%d:%d", campaign, company)); err != nil {
		return out, err
	}
	if _, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock_shared($1)`, campaign+711170300000); err != nil {
		return out, err
	}
	s, b, blocked, err := campaignRFPState(ctx, tx, campaign)
	if err != nil {
		return out, err
	}
	if blocked == "" {
		blocked = rfpDeadline(b)
	}
	if blocked != "" {
		return out, rfpError(blocked)
	}
	var count int
	if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM rfp.eligible_units($1,$2,$3,true)`, s, campaign, company).Scan(&count); err != nil {
		return out, err
	}
	if count == 0 {
		return out, rfpError("The vendor has no eligible campaign inventory.")
	}
	rows, err := tx.QueryContext(ctx, `SELECT ct.id,ct.email,trim(concat_ws(' ',ct.first_name,ct.last_name)) FROM crm.contacts ct WHERE ct.company_id=$1 AND ct.id=ANY($2) AND `+eligibleContact+` ORDER BY ct.id FOR SHARE`, company, pq.Array(c.ContactIDs))
	if err != nil {
		return out, err
	}
	recipients := []models.RFPRecipient{}
	for rows.Next() {
		var v models.RFPRecipient
		if err = rows.Scan(&v.ID, &v.Email, &v.Name); err != nil {
			rows.Close()
			return out, err
		}
		parsed, e := mail.ParseAddress(strings.TrimSpace(v.Email))
		if e != nil || parsed.Address != strings.TrimSpace(v.Email) {
			rows.Close()
			return out, rfpError("Every selected contact needs a valid delivery email.")
		}
		recipients = append(recipients, v)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return out, err
	}
	if len(recipients) != len(c.ContactIDs) {
		return out, services.ErrForbidden
	}
	var id, revision int64
	var state string
	err = tx.QueryRowContext(ctx, `SELECT id,revision,state FROM rfp.requests WHERE campaign_id=$1 AND company_id=$2 FOR UPDATE`, campaign, company).Scan(&id, &revision, &state)
	if errors.Is(err, sql.ErrNoRows) {
		if c.Revision != 0 {
			return out, services.ErrConflict
		}
		err = tx.QueryRowContext(ctx, `INSERT INTO rfp.requests(campaign_id,company_id,source_snapshot_id,state,native,message,created_by) VALUES($1,$2,$3,'open',true,$4,$5) RETURNING id`, campaign, company, s, c.Message, a.ID).Scan(&id)
	} else if err == nil {
		if revision != c.Revision {
			return out, services.ErrConflict
		}
		if state == "submitted" || state == "declined" || state == "cancelled" {
			return out, rfpError("Reopen the response before publishing another request.")
		}
		_, err = tx.ExecContext(ctx, `UPDATE rfp.requests SET native=true,message=$1,revision=revision+1,updated_at=now() WHERE id=$2`, c.Message, id)
	}
	if err != nil {
		return out, err
	}
	previousRoles, err := snapshotContactRoles(ctx, tx, campaign, company)
	if err != nil {
		return out, err
	}
	// Apply the final availability choice once, so unchanged recipients do not
	// create false revision conflicts in an open Contacts screen.
	if _, err = tx.ExecContext(ctx, `UPDATE rfp.campaign_contacts pc SET availability=(pc.contact_id=ANY($3)),updated_by=$4 FROM crm.contacts ct WHERE pc.contact_id=ct.id AND pc.campaign_id=$1 AND ct.company_id=$2`, campaign, company, pq.Array(c.ContactIDs), a.ID); err != nil {
		return out, err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM rfp.request_recipients WHERE request_id=$1`, id); err != nil {
		return out, err
	}
	for _, v := range recipients {
		if _, err = tx.ExecContext(ctx, `INSERT INTO rfp.campaign_contacts(campaign_id,contact_id,availability,production,contracts,pop,updated_by) VALUES($1,$2,true,false,false,false,$3) ON CONFLICT(campaign_id,contact_id) DO UPDATE SET availability=true,updated_by=excluded.updated_by`, campaign, v.ID, a.ID); err != nil {
			return out, err
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO rfp.request_recipients(request_id,company_id,contact_id,email,name) VALUES($1,$2,$3,$4,$5)`, id, company, v.ID, v.Email, v.Name); err != nil {
			return out, err
		}
	}
	currentRoles, e := snapshotContactRoles(ctx, tx, campaign, company)
	if e != nil {
		return out, e
	}
	roleChanges := []models.CampaignContactAuditChange{}
	for id, c := range currentRoles {
		c.Before = previousRoles[id].After
		if c.Before != c.After {
			roleChanges = append(roleChanges, c)
		}
	}
	if len(roleChanges) > 0 {
		sort.Slice(roleChanges, func(i, j int) bool { return roleChanges[i].ContactID < roleChanges[j].ContactID })
		if _, err = insertContactRolesAudit(ctx, tx, campaign, a.ID, "rfp_recipients_updated", roleChanges); err != nil {
			return out, err
		}
	}
	out, err = readRFP(ctx, tx, id, company, false)
	if err != nil {
		return out, err
	}
	subject := strings.TrimSpace(c.Subject)
	if subject == "" {
		subject = "New RFP · " + b.Name
	}
	if len([]rune(subject)) > 250 {
		subject = string([]rune(subject)[:250])
	}
	for i, v := range recipients {
		var owner any
		if i == 0 {
			_ = tx.QueryRowContext(ctx, `SELECT owner_id FROM readmodel.effective_campaigns WHERE snapshot_id=$1 AND id=$2`, s, campaign).Scan(&owner)
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO rfp.delivery_outbox(request_id,request_revision,contact_id,recipient_email,recipient_name,from_account_id,cc_owner_id,subject,message,portal_path,payload) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`, id, out.Revision, v.ID, v.Email, v.Name, a.ID, owner, subject, c.Message, fmt.Sprintf("/portal/companies/%d/rfps/%d", company, id), rfpBriefJSON(b)); err != nil {
			return out, err
		}
	}
	if err = rfpAudit(ctx, tx, a, out, "published", map[string]any{"contacts": c.ContactIDs, "message": c.Message, "delivery": "held"}); err != nil {
		return out, err
	}
	if publishActivity {
		if err = rfpActivity(ctx, tx, a, out, "rfp_request_created", "RFP request published"); err != nil {
			return out, err
		}
	}
	out.HeldDeliveries += int64(len(recipients))
	return out, nil
}
func (r *RFPs) List(ctx context.Context, a models.StaffProfile, company int64, page int) ([]models.RFPRequest, error) {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	out := []models.RFPRequest{}
	tx, err := beginTrackedTx(ctx, r.db, &sql.TxOptions{Isolation: sql.LevelRepeatableRead}, a, "rfp.go.List")
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	if _, err = authorizeRFP(ctx, tx, a, company, false); err != nil {
		return out, err
	}

	rows, err := tx.QueryContext(ctx, "SELECT "+rfpColumns+" FROM "+rfpFrom+" WHERE q.company_id=$1 AND p.row_status=1 AND coalesce(p.hide_from_vendors,0)=0 ORDER BY (q.state IN('open','working') AND p.stage_id IN(1,5,6,7)) DESC,q.native DESC,CASE WHEN q.native THEN q.updated_at END DESC NULLS LAST,p.id DESC,q.id DESC LIMIT 26 OFFSET $2", company, (page-1)*25)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		q, e := scanRFP(rows)
		if e != nil {
			rows.Close()
			return out, e
		}
		q.HeldDeliveries = 0
		out = append(out, q)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return out, err
	}
	return out, tx.Commit()
}

func rfpBriefJSON(b models.RFPBrief) string { raw, _ := json.Marshal(b); return string(raw) }
func (r *RFPs) Deadlines(ctx context.Context, a models.StaffProfile, campaign int64, c models.RFPDeadlines) error {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	tx, err := beginTrackedTx(ctx, r.db, nil, a, "rfp.go.Deadlines")
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = verifyRFPStaff(ctx, tx, a); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(617230421,$1::integer)`, campaign); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock($1)`, campaign+711170300000); err != nil {
		return err
	}
	var existing int64
	err = tx.QueryRowContext(ctx, `SELECT revision FROM rfp.campaign_settings WHERE campaign_id=$1 FOR UPDATE`, campaign).Scan(&existing)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if existing != c.Revision {
		return services.ErrConflict
	}
	var oldVendor, oldClient string
	if err = tx.QueryRowContext(ctx, `SELECT p.due_raw,p.client_due_raw FROM readmodel.effective_campaigns p JOIN legacy.current_snapshot s ON s.snapshot_id=p.snapshot_id WHERE p.id=$1 AND p.row_status=1`, campaign).Scan(&oldVendor, &oldClient); err != nil {
		return notVendorFound(err)
	}
	if existing > 0 {
		if err = tx.QueryRowContext(ctx, `SELECT coalesce(vendor_due::text,''),coalesce(client_due::text,'') FROM rfp.campaign_settings WHERE campaign_id=$1`, campaign).Scan(&oldVendor, &oldClient); err != nil {
			return err
		}
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO rfp.campaign_settings(campaign_id,vendor_due,client_due,updated_by) VALUES($1,$2,$3,$4) ON CONFLICT(campaign_id) DO UPDATE SET vendor_due=EXCLUDED.vendor_due,client_due=EXCLUDED.client_due,revision=rfp.campaign_settings.revision+1,updated_by=EXCLUDED.updated_by,updated_at=now()`, campaign, c.VendorDue, c.ClientDue, a.ID); err != nil {
		return err
	}
	raw, _ := json.Marshal(map[string]any{"before_vendor_due": oldVendor, "before_client_due": oldClient, "vendor_due": c.VendorDue, "client_due": c.ClientDue, "revision": existing + 1})
	if _, err = tx.ExecContext(ctx, `INSERT INTO rfp.audit_events(campaign_id,actor_id,action,metadata) VALUES($1,$2,'deadlines_changed',$3)`, campaign, a.ID, string(raw)); err != nil {
		return err
	}
	var owner, csr int64
	var title string
	if err = tx.QueryRowContext(ctx, `SELECT p.name,coalesce(p.owner_id,0),coalesce(p.csr_id,0) FROM readmodel.effective_campaigns p JOIN legacy.current_snapshot s ON s.snapshot_id=p.snapshot_id WHERE p.id=$1`, campaign).Scan(&title, &owner, &csr); err != nil {
		return err
	}
	if _, err = PublishActivity(ctx, tx, models.ActivityDraft{OperationKey: fmt.Sprintf("rfp:deadlines:%d:%d", campaign, existing+1), EventType: "proposal_updated", Category: "sales", SubjectType: "proposal", SubjectID: campaign, CampaignID: campaign, ActorID: a.ID, Title: "RFP deadlines updated", Summary: title, RelatedLegacyUsers: []int64{owner, csr}, Metadata: map[string]any{"changes": []map[string]string{{"label": "Vendor RFP due", "old": oldVendor, "new": c.VendorDue}, {"label": "Client RFP deadline", "old": oldClient, "new": c.ClientDue}}}}); err != nil {
		return err
	}

	return tx.Commit()
}

func verifyRFPStaff(ctx context.Context, tx *sql.Tx, a models.StaffProfile) error {
	var id int64
	err := tx.QueryRowContext(ctx, `SELECT u.id FROM users u JOIN roles r ON r.id=u.role_id WHERE u.id=$1 AND u.active AND r.name='admin' AND u.auth_version=$2`, a.ID, a.AuthVersion).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return services.ErrForbidden
	}
	return err
}
func (r *RFPs) PublishBatch(ctx context.Context, a models.StaffProfile, campaign int64, c models.RFPPublishBatch) ([]models.RFPRequest, error) {
	ctx, cancel := context.WithTimeout(ctx, 22*time.Second)
	defer cancel()
	out := []models.RFPRequest{}
	tx, err := beginTrackedTx(ctx, r.db, nil, a, "rfp.go.PublishBatch")
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	if err = verifyRFPStaff(ctx, tx, a); err != nil {
		return out, err
	}
	c.Vendors = append([]models.RFPBatchTarget(nil), c.Vendors...)
	sort.Slice(c.Vendors, func(i, j int) bool { return c.Vendors[i].CompanyID < c.Vendors[j].CompanyID })
	for _, target := range c.Vendors {
		if err = lockContactVendors(ctx, tx, campaign, []int64{target.CompanyID}); err != nil {
			return out, err
		}
		rows, e := tx.QueryContext(ctx, `SELECT ct.id FROM rfp.campaign_contacts pc JOIN crm.contacts ct ON ct.id=pc.contact_id WHERE pc.campaign_id=$1 AND pc.availability AND ct.company_id=$2 AND ct.business_status=1 AND NOT ct.is_deleted ORDER BY ct.id`, campaign, target.CompanyID)
		if e != nil {
			return out, e
		}
		contacts := []int64{}
		for rows.Next() {
			var id int64
			if e = rows.Scan(&id); e != nil {
				rows.Close()
				return out, e
			}
			contacts = append(contacts, id)
		}
		e = rows.Err()
		rows.Close()
		if e != nil {
			return out, e
		}
		if len(contacts) == 0 {
			return out, rfpError(fmt.Sprintf("Choose availability recipients for vendor #%d before publishing.", target.CompanyID))
		}
		q, e := createRFPTx(ctx, tx, a, campaign, target.CompanyID, models.RFPCreate{Revision: target.Revision, ContactIDs: contacts, Message: c.Message, Subject: c.Subject}, false)
		if e != nil {
			var validation *services.ValidationError
			if errors.As(e, &validation) {
				return out, rfpError(fmt.Sprintf("Vendor #%d: %s", target.CompanyID, validation.Fields["_form"]))
			}
			return out, e
		}
		out = append(out, q)
	}
	// Publish only after all domain rows are locked. Activity's principal lock
	// must not be held while waiting on the next vendor's CRM/request rows.
	for _, q := range out {
		if err = rfpActivity(ctx, tx, a, q, "rfp_request_created", "RFP request published"); err != nil {
			return out, err
		}
	}

	return out, tx.Commit()
}
