package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"gohst/app/models"
	"gohst/app/services"
	"sort"
	"time"

	"github.com/lib/pq"
)

type CampaignContacts struct{ db *sql.DB }

func NewCampaignContacts(db *sql.DB) *CampaignContacts { return &CampaignContacts{db} }

const contactVendorsCTE = `WITH eligible AS MATERIALIZED (
 SELECT b.company_id,count(DISTINCT e.unit_id) n FROM rfp.eligible_units($1,$2,NULL,true) e
 JOIN readmodel.inventory b ON b.snapshot_id=$1 AND b.id=e.unit_id GROUP BY b.company_id
), media AS MATERIALIZED (
 SELECT b.company_id,count(DISTINCT b.id) n FROM readmodel.effective_campaign_media m
 JOIN readmodel.inventory b ON b.snapshot_id=m.snapshot_id AND b.id=m.unit_id AND b.row_status=1
 WHERE m.snapshot_id=$1 AND m.campaign_id=$2 AND m.status=1 AND m.row_status=1 GROUP BY b.company_id
), assigned AS MATERIALIZED (
 SELECT DISTINCT ct.company_id FROM rfp.campaign_contacts pc JOIN crm.contacts ct ON ct.id=pc.contact_id WHERE pc.campaign_id=$2
), vendor_rows AS (
 SELECT co.id,co.name,co.internal_note,(co.type_id=3 AND co.business_status=1 AND NOT co.is_deleted) active,
 coalesce(e.n,0) eligible,coalesce(m.n,0) selected,a.company_id IS NOT NULL assigned,
 coalesce(q.id,0) request_id,CASE WHEN q.id IS NULL THEN '' WHEN q.native THEN q.state ELSE 'imported_'||q.state END request_state
 FROM crm.companies co LEFT JOIN eligible e ON e.company_id=co.id LEFT JOIN media m ON m.company_id=co.id
 LEFT JOIN assigned a ON a.company_id=co.id LEFT JOIN rfp.requests q ON q.campaign_id=$2 AND q.company_id=co.id
 WHERE (co.type_id=3 AND co.business_status=1 AND NOT co.is_deleted) OR a.company_id IS NOT NULL
)
`

// Fetch all contacts for the current page of vendors in one query. Raw source
// occurrence rows remain in the archive; canonical role flags are the OR of
// those rows until deliberately changed by an audited command.
func campaignContactsForVendors(ctx context.Context, tx *sql.Tx, snapshot, campaign int64, vendors []int64) ([]models.CampaignContact, error) {
	out := []models.CampaignContact{}
	rows, err := tx.QueryContext(ctx, `WITH dc AS MATERIALIZED (
 SELECT (r.data->>'contactId')::bigint id,bool_or(coalesce((r.data->>'avail')::integer,0)>0) availability,
 bool_or(coalesce((r.data->>'prod')::integer,0)>0) production,bool_or(coalesce((r.data->>'contract')::integer,0)>0) contracts,
 bool_or(coalesce((r.data->>'pop')::integer,0)>0) pop
 FROM legacy.records r WHERE r.snapshot_id=$1 AND r.source_table='company_default_contact' GROUP BY (r.data->>'contactId')::bigint
), overrides AS MATERIALIZED (
 SELECT ct.company_id,bool_or(dc.availability) availability,bool_or(dc.production) production,bool_or(dc.contracts) contracts,bool_or(dc.pop) pop
 FROM dc JOIN crm.contacts ct ON ct.id=dc.id WHERE ct.business_status=1 AND NOT ct.is_deleted GROUP BY ct.company_id
), responded AS MATERIALIZED (
 SELECT DISTINCT created_contact_id id FROM readmodel.rfp_availability WHERE snapshot_id=$1 AND campaign_id=$2 AND row_status=1 AND created_contact_id>0
)
 SELECT ct.id,ct.company_id,trim(concat_ws(' ',ct.first_name,ct.last_name)),ct.email,ct.office_phone,ct.mobile_phone,ct.internal_note,
 (ct.business_status=1 AND NOT ct.is_deleted AND co.type_id=3 AND co.business_status=1 AND NOT co.is_deleted),responded.id IS NOT NULL,coalesce(pc.revision,0),
 coalesce(pc.availability,false),coalesce(pc.production,false),coalesce(pc.contracts,false),coalesce(pc.pop,false),
 CASE WHEN coalesce(ov.availability,false) THEN coalesce(dc.availability,false) ELSE d.availability END,
 CASE WHEN coalesce(ov.production,false) THEN coalesce(dc.production,false) ELSE d.production END,
 CASE WHEN coalesce(ov.contracts,false) THEN coalesce(dc.contracts,false) ELSE d.contracts END,
 CASE WHEN coalesce(ov.pop,false) THEN coalesce(dc.pop,false) ELSE d.pop END,
 d.availability,d.production,d.contracts,d.pop
 FROM crm.contacts ct JOIN crm.companies co ON co.id=ct.company_id
 JOIN directory_contacts d ON d.id=ct.id
 LEFT JOIN rfp.campaign_contacts pc ON pc.campaign_id=$2 AND pc.contact_id=ct.id
 LEFT JOIN dc ON dc.id=ct.id LEFT JOIN overrides ov ON ov.company_id=ct.company_id LEFT JOIN responded ON responded.id=ct.id
 WHERE ct.company_id=ANY($3) AND ((ct.business_status=1 AND NOT ct.is_deleted) OR pc.contact_id IS NOT NULL)
 ORDER BY ct.company_id,lower(ct.last_name),lower(ct.first_name),ct.id`, snapshot, campaign, pq.Array(vendors))
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var c models.CampaignContact
		if err = rows.Scan(&c.ID, &c.CompanyID, &c.Name, &c.Email, &c.OfficePhone, &c.MobilePhone, &c.InternalNote, &c.Active, &c.Responded, &c.Revision,
			&c.Roles.Availability, &c.Roles.Production, &c.Roles.Contracts, &c.Roles.POP,
			&c.Defaults.Availability, &c.Defaults.Production, &c.Defaults.Contracts, &c.Defaults.POP,
			&c.ContactDefaults.Availability, &c.ContactDefaults.Production, &c.ContactDefaults.Contracts, &c.ContactDefaults.POP); err != nil {
			return out, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}
func (r *CampaignContacts) List(ctx context.Context, id int64, f models.CampaignContactFilter) (models.CampaignContactsPage, error) {
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	out := models.CampaignContactsPage{Vendors: []models.CampaignContactVendor{}, Filter: f}
	tx, err := beginTrackedTx(ctx, r.db, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead}, nil, "campaign_contact.go.List")
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	snapshot, _, err := campaignSnapshot(ctx, tx)
	if err != nil {
		return out, err
	}
	out.Campaign, err = scanCampaign(tx.QueryRowContext(ctx, "SELECT "+campaignColumns+" FROM "+campaignFrom+" WHERE p.snapshot_id=$1 AND p.id=$2", snapshot, id))
	if err != nil {
		return out, err
	}
	if f.Scope == "" {
		f.Scope = "eligible"
		if out.Campaign.StageID == 1 || out.Campaign.StageID == 5 {
			f.Scope = "media"
		}
	}
	out.Filter = f
	where := map[string]string{"eligible": "(v.eligible>0 OR v.assigned)", "media": "v.selected>0", "assigned": "v.assigned", "all": "true"}[f.Scope]
	where += ` AND (v.name ILIKE $3 OR EXISTS(SELECT 1 FROM crm.contacts c WHERE c.company_id=v.id AND concat_ws(' ',c.first_name,c.last_name,c.email) ILIKE $3))`
	args := []any{snapshot, id, literalSearch(f.Query)}
	args = append(args, f.PageSize, (f.Page-1)*f.PageSize)
	// Count the filtered vendors in the same pass as pagination. Eligibility
	// scans the full inventory policy and must not run twice on ordinary pages.
	rows, err := tx.QueryContext(ctx, contactVendorsCTE+`SELECT count(*) OVER(),v.id,v.name,v.internal_note,v.active,v.eligible,v.selected,v.request_id,v.request_state FROM vendor_rows v WHERE `+where+` ORDER BY lower(v.name),v.id LIMIT $4 OFFSET $5`, args...)
	if err != nil {
		return out, err
	}
	ids := []int64{}
	positions := map[int64]int{}
	for rows.Next() {
		v := models.CampaignContactVendor{Contacts: []models.CampaignContact{}}
		if err = rows.Scan(&out.Total, &v.ID, &v.Name, &v.Note, &v.Active, &v.EligibleUnits, &v.SelectedBoards, &v.RequestID, &v.RequestState); err != nil {
			rows.Close()
			return out, err
		}
		ids = append(ids, v.ID)
		positions[v.ID] = len(out.Vendors)
		out.Vendors = append(out.Vendors, v)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return out, err
	}
	if len(out.Vendors) == 0 && f.Page > 1 {
		// An out-of-range page has no row carrying the window count. Preserve
		// its real total so Previous still returns to the existing result set.
		if err = tx.QueryRowContext(ctx, contactVendorsCTE+"SELECT count(*) FROM vendor_rows v WHERE "+where, args[:3]...).Scan(&out.Total); err != nil {
			return out, err
		}
	}
	if len(ids) > 0 {
		contacts, e := campaignContactsForVendors(ctx, tx, snapshot, id, ids)
		if e != nil {
			return out, e
		}
		for _, c := range contacts {
			at := positions[c.CompanyID]
			out.Vendors[at].Contacts = append(out.Vendors[at].Contacts, c)
		}
	}
	return out, tx.Commit()
}
func lockContactVendors(ctx context.Context, tx *sql.Tx, campaign int64, vendors []int64) error {
	sort.Slice(vendors, func(i, j int) bool { return vendors[i] < vendors[j] })
	var previous int64
	for _, id := range vendors {
		if id == previous {
			continue
		}
		previous = id
		if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,7111702))`, fmt.Sprintf("%d:%d", campaign, id)); err != nil {
			return err
		}
	}
	_, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock_shared($1)`, campaign+711170300000)
	return err
}
func contactWritableCampaign(ctx context.Context, tx *sql.Tx, campaign int64) (int64, error) {
	var snapshot int64
	if err := tx.QueryRowContext(ctx, "SELECT snapshot_id FROM legacy.current_snapshot FOR SHARE").Scan(&snapshot); err != nil {
		return 0, err
	}
	var status int
	if err := tx.QueryRowContext(ctx, "SELECT row_status FROM readmodel.effective_campaigns WHERE snapshot_id=$1 AND id=$2", snapshot, campaign).Scan(&status); err != nil {
		return 0, err
	}
	if status != 1 {
		return 0, services.ErrDeleted
	}
	return snapshot, nil
}
func contactRolesAudit(ctx context.Context, tx *sql.Tx, campaign, actor int64, action string, changes []models.CampaignContactAuditChange) error {
	id, err := insertContactRolesAudit(ctx, tx, campaign, actor, action, changes)
	if err != nil {
		return err
	}
	return publishContactRolesActivity(ctx, tx, campaign, actor, id, action, len(changes))
}
func insertContactRolesAudit(ctx context.Context, tx *sql.Tx, campaign, actor int64, action string, changes []models.CampaignContactAuditChange) (int64, error) {
	raw, err := json.Marshal(changes)
	if err != nil {
		return 0, err
	}
	var id int64
	if err = tx.QueryRowContext(ctx, `INSERT INTO campaign.contact_audit(campaign_id,actor_id,action,changes) VALUES($1,$2,$3,$4) RETURNING id`, campaign, actor, action, string(raw)).Scan(&id); err != nil {
		return 0, err
	}
	return id, nil
}
func publishContactRolesActivity(ctx context.Context, tx *sql.Tx, campaign, actor, id int64, action string, changed int) error {
	var title string
	var owner, csr int64
	if err := tx.QueryRowContext(ctx, `SELECT p.name,coalesce(p.owner_id,0),coalesce(p.csr_id,0) FROM readmodel.effective_campaigns p JOIN legacy.current_snapshot s ON s.snapshot_id=p.snapshot_id WHERE p.id=$1`, campaign).Scan(&title, &owner, &csr); err != nil {
		return err
	}
	eventType, eventTitle := "campaign_contacts_updated", "Campaign contact selections updated"
	if action == "contact_created" {
		eventType, eventTitle = "campaign_contact_created", "Campaign contact added"
	}
	_, err := PublishActivity(ctx, tx, models.ActivityDraft{OperationKey: fmt.Sprintf("campaign:contacts:%d", id), EventType: eventType, Category: "sales", SubjectType: "proposal", SubjectID: campaign, CampaignID: campaign, ActorID: actor, Title: eventTitle, Summary: title, RelatedLegacyUsers: []int64{owner, csr}, Metadata: map[string]any{"proposalTitle": title, "changedContacts": changed}})
	return err
}

func snapshotContactRoles(ctx context.Context, tx *sql.Tx, campaign, company int64) (map[int64]models.CampaignContactAuditChange, error) {
	out := map[int64]models.CampaignContactAuditChange{}
	rows, err := tx.QueryContext(ctx, `SELECT ct.id,ct.company_id,trim(concat_ws(' ',ct.first_name,ct.last_name)),pc.availability,pc.production,pc.contracts,pc.pop FROM rfp.campaign_contacts pc JOIN crm.contacts ct ON ct.id=pc.contact_id WHERE pc.campaign_id=$1 AND ct.company_id=$2`, campaign, company)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var c models.CampaignContactAuditChange
		if err = rows.Scan(&c.ContactID, &c.CompanyID, &c.Name, &c.After.Availability, &c.After.Production, &c.After.Contracts, &c.After.POP); err != nil {
			return out, err
		}
		out[c.ContactID] = c
	}
	return out, rows.Err()
}
func (r *CampaignContacts) Update(ctx context.Context, campaign, actor int64, items []models.CampaignContactChange) ([]models.CampaignContact, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	out := []models.CampaignContact{}
	tx, err := beginTrackedTx(ctx, r.db, nil, actor, "campaign_contact.go.Update")
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `SET LOCAL lock_timeout='5s'`); err != nil {
		return out, err
	}
	snapshot, err := contactWritableCampaign(ctx, tx, campaign)
	if err != nil {
		return out, err
	}
	ids := []int64{}
	for _, v := range items {
		ids = append(ids, v.ContactID)
	}
	vendors := []int64{}
	rows, err := tx.QueryContext(ctx, "SELECT DISTINCT company_id FROM crm.contacts WHERE id=ANY($1) AND company_id IS NOT NULL", pq.Array(ids))
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var v int64
		if err = rows.Scan(&v); err != nil {
			rows.Close()
			return out, err
		}
		vendors = append(vendors, v)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return out, err
	}
	if err = lockContactVendors(ctx, tx, campaign, vendors); err != nil {
		return out, err
	}
	// Lock and recheck mutable CRM eligibility after obtaining the same vendor
	// locks as RFP publication. Hidden/page-excluded contacts are never cleared.
	rows, err = tx.QueryContext(ctx, `SELECT ct.id FROM crm.contacts ct JOIN crm.companies co ON co.id=ct.company_id WHERE ct.id=ANY($1) AND ct.business_status=1 AND NOT ct.is_deleted AND co.type_id=3 AND co.business_status=1 AND NOT co.is_deleted ORDER BY ct.id FOR SHARE OF ct,co`, pq.Array(ids))
	if err != nil {
		return out, err
	}
	found := 0
	for rows.Next() {
		var id int64
		if err = rows.Scan(&id); err != nil {
			rows.Close()
			return out, err
		}
		found++
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return out, err
	}
	if found != len(items) {
		return out, services.ErrForbidden
	}
	contacts, err := campaignContactsForVendors(ctx, tx, snapshot, campaign, vendors)
	if err != nil {
		return out, err
	}
	byID := map[int64]models.CampaignContact{}
	for _, c := range contacts {
		byID[c.ID] = c
	}
	changes := []models.CampaignContactAuditChange{}
	for _, v := range items {
		old, ok := byID[v.ContactID]
		if !ok {
			return out, services.ErrForbidden
		}
		if old.Revision != v.Revision {
			return out, services.ErrConflict
		}
		if old.Roles == v.Roles {
			continue
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO rfp.campaign_contacts(campaign_id,contact_id,availability,production,contracts,pop,updated_by,updated_at) VALUES($1,$2,$3,$4,$5,$6,$7,clock_timestamp()) ON CONFLICT(campaign_id,contact_id) DO UPDATE SET availability=excluded.availability,production=excluded.production,contracts=excluded.contracts,pop=excluded.pop,updated_by=excluded.updated_by`, campaign, v.ContactID, v.Roles.Availability, v.Roles.Production, v.Roles.Contracts, v.Roles.POP, actor); err != nil {
			return out, err
		}
		changes = append(changes, models.CampaignContactAuditChange{ContactID: old.ID, CompanyID: old.CompanyID, Name: old.Name, Before: old.Roles, After: v.Roles})
	}
	if len(changes) > 0 {
		if err = contactRolesAudit(ctx, tx, campaign, actor, "roles_updated", changes); err != nil {
			return out, err
		}
	}
	contacts, err = campaignContactsForVendors(ctx, tx, snapshot, campaign, vendors)
	if err != nil {
		return out, err
	}
	selected := map[int64]bool{}
	for _, id := range ids {
		selected[id] = true
	}
	for _, c := range contacts {
		if selected[c.ID] {
			out = append(out, c)
		}
	}
	return out, tx.Commit()
}
func (r *CampaignContacts) Vendors(ctx context.Context, q string, id int64) ([]models.CampaignVendorOption, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out := []models.CampaignVendorOption{}
	rows, err := r.db.QueryContext(ctx, `SELECT id,name FROM crm.companies WHERE type_id=3 AND business_status=1 AND NOT is_deleted AND (($2>0 AND id=$2) OR($2=0 AND name ILIKE $1)) ORDER BY lower(name),id LIMIT 25`, literalSearch(q), id)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var v models.CampaignVendorOption
		if err = rows.Scan(&v.ID, &v.Name); err != nil {
			return out, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}
func (r *CampaignContacts) History(ctx context.Context, campaign int64, page int) (models.CampaignContactHistory, error) {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	out := models.CampaignContactHistory{Items: []models.CampaignContactAudit{}, Page: page}
	tx, err := beginTrackedTx(ctx, r.db, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead}, nil, "campaign_contact.go.History")
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	out.Campaign, err = noteCampaign(ctx, tx, campaign)
	if err != nil {
		return out, err
	}
	if err = tx.QueryRowContext(ctx, "SELECT count(*) FROM campaign.contact_audit WHERE campaign_id=$1", campaign).Scan(&out.Total); err != nil {
		return out, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT a.id,concat_ws(' ',u.firstname,u.lastname),a.action,a.created_at,a.changes FROM campaign.contact_audit a JOIN users u ON u.id=a.actor_id WHERE a.campaign_id=$1 ORDER BY a.id DESC LIMIT 50 OFFSET $2`, campaign, (page-1)*50)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var a models.CampaignContactAudit
		var raw []byte
		if err = rows.Scan(&a.ID, &a.ActorName, &a.Action, &a.CreatedAt, &raw); err != nil {
			rows.Close()
			return out, err
		}
		if err = json.Unmarshal(raw, &a.Changes); err != nil {
			rows.Close()
			return out, err
		}
		out.Items = append(out.Items, a)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return out, err
	}
	return out, tx.Commit()
}
