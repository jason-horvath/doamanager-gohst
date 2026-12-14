package postgres

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"gohst/app/models"
	"gohst/app/services"
	"time"
)

// Native CRM creation writes the same profile/address/responsibility tables and
// audit used by the existing editors. It never creates authentication identities.
func createVendorTx(ctx context.Context, tx *sql.Tx, actor int64, name string) (int64, error) {
	if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended(lower($1),7111708))`, name); err != nil {
		return 0, err
	}
	var exists bool
	if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM crm.companies WHERE type_id=3 AND lower(name)=lower($1))", name).Scan(&exists); err != nil {
		return 0, err
	}
	if exists {
		return 0, &services.ValidationError{Fields: map[string]string{"new_company_name": "A vendor with this name already exists. Choose the existing vendor or review its profile."}}
	}
	var id int64
	if err := tx.QueryRowContext(ctx, `INSERT INTO crm.companies(name,type_id,email,phone,business_status,is_deleted,updated_at,updated_by) VALUES($1,3,'','',1,false,clock_timestamp(),$2) RETURNING id`, name, actor).Scan(&id); err != nil {
		return 0, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO crm.company_addresses(company_id,kind,address1,address2,city,postal_code) VALUES($1,'primary','','','',''),($1,'billing','','','','')`, id); err != nil {
		return 0, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO crm.company_billing(company_id,email,phone) VALUES($1,'','')`, id); err != nil {
		return 0, err
	}
	profile, err := scanCompany(tx.QueryRowContext(ctx, "SELECT "+companyColumns+" FROM directory_companies d WHERE d.id=$1", id))
	if err != nil {
		return 0, err
	}
	raw, err := json.Marshal(profile)
	if err != nil {
		return 0, err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO crm.audit_events(entity_type,entity_id,revision,action,actor_id,before_state,after_state) VALUES('company',$1,1,'created',$2,'{}',$3)`, id, actor, string(raw))
	return id, err
}
func createContactTx(ctx context.Context, tx *sql.Tx, actor, company int64, c models.CampaignContactCreate) (int64, error) {
	if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1::text||':'||lower($2),7111709))`, company, c.Email); err != nil {
		return 0, err
	}
	var duplicate bool
	if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM crm.contacts WHERE company_id=$1 AND lower(btrim(email))=lower($2))", company, c.Email).Scan(&duplicate); err != nil {
		return 0, err
	}
	if duplicate && !c.AllowDuplicate {
		return 0, &services.ValidationError{Fields: map[string]string{"email": "This email already appears at this vendor. Review the existing contact or explicitly allow another person with the same email."}}
	}
	var id int64
	if err := tx.QueryRowContext(ctx, `INSERT INTO crm.contacts(company_id,source_company_id,first_name,last_name,title,email,office_phone,mobile_phone,home_phone,fax_phone,business_status,is_deleted,updated_at,updated_by)
 SELECT co.id,coalesce(co.legacy_id,0),$2,$3,'',$4,$5,$6,'','',1,false,clock_timestamp(),$7 FROM crm.companies co WHERE co.id=$1 RETURNING id`, company, c.FirstName, c.LastName, c.Email, c.OfficePhone, c.MobilePhone, actor).Scan(&id); err != nil {
		return 0, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO crm.contact_addresses(contact_id,address1,address2,city,postal_code) VALUES($1,'','','','')`, id); err != nil {
		return 0, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO crm.contact_business_notes(contact_id,responsibilities) VALUES($1,'')`, id); err != nil {
		return 0, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO crm.contact_responsibilities(contact_id,responsibility_key,enabled) SELECT $1,key,key='availability' FROM crm.responsibility_catalog`, id); err != nil {
		return 0, err
	}
	profile, err := scanContact(tx.QueryRowContext(ctx, "SELECT "+contactColumns+" FROM "+contactFrom+" WHERE d.id=$1", id))
	if err != nil {
		return 0, err
	}
	raw, err := json.Marshal(profile)
	if err != nil {
		return 0, err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO crm.audit_events(entity_type,entity_id,revision,action,actor_id,before_state,after_state) VALUES('contact',$1,1,'created',$2,'{}',$3)`, id, actor, string(raw))
	return id, err
}
func (r *CampaignContacts) Create(ctx context.Context, campaign, actor int64, c models.CampaignContactCreate) (models.CampaignContact, error) {
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	var out models.CampaignContact
	tx, err := beginTrackedTx(ctx, r.db, nil, actor, "campaign_contact_create.go.Create")
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `SET LOCAL lock_timeout='5s'`); err != nil {
		return out, err
	}
	if _, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,7111710))`, c.RequestKey); err != nil {
		return out, err
	}
	snapshot, err := contactWritableCampaign(ctx, tx, campaign)
	if err != nil {
		return out, err
	}
	raw, err := json.Marshal(c)
	if err != nil {
		return out, err
	}
	digest := sha256.Sum256(raw)
	fingerprint := hex.EncodeToString(digest[:])
	var previousCampaign, previousActor, id int64
	var previousFingerprint string
	err = tx.QueryRowContext(ctx, `SELECT campaign_id,actor_id,fingerprint,contact_id FROM campaign.contact_creations WHERE request_key=$1`, c.RequestKey).Scan(&previousCampaign, &previousActor, &previousFingerprint, &id)
	if err == nil {
		if previousCampaign != campaign || previousActor != actor || previousFingerprint != fingerprint {
			return out, services.ErrConflict
		}
		var company int64
		if err = tx.QueryRowContext(ctx, "SELECT company_id FROM crm.contacts WHERE id=$1", id).Scan(&company); err != nil {
			return out, err
		}
		contacts, e := campaignContactsForVendors(ctx, tx, snapshot, campaign, []int64{company})
		if e != nil {
			return out, e
		}
		for _, n := range contacts {
			if n.ID == id {
				return n, tx.Commit()
			}
		}
		return out, services.ErrNotFound
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return out, err
	}
	company := c.CompanyID
	if company == 0 {
		company, err = createVendorTx(ctx, tx, actor, c.NewCompanyName)
		if err != nil {
			return out, err
		}
	}
	if err = lockContactVendors(ctx, tx, campaign, []int64{company}); err != nil {
		return out, err
	}
	var found int64
	if err = tx.QueryRowContext(ctx, `SELECT id FROM crm.companies WHERE id=$1 AND type_id=3 AND business_status=1 AND NOT is_deleted FOR SHARE`, company).Scan(&found); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return out, services.ErrForbidden
		}
		return out, err
	}
	id, err = createContactTx(ctx, tx, actor, company, c)
	if err != nil {
		return out, err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO rfp.campaign_contacts(campaign_id,contact_id,availability,production,contracts,pop,updated_by,updated_at) VALUES($1,$2,$3,$4,$5,$6,$7,clock_timestamp())`, campaign, id, c.Roles.Availability, c.Roles.Production, c.Roles.Contracts, c.Roles.POP, actor); err != nil {
		return out, err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO campaign.contact_creations(request_key,campaign_id,actor_id,fingerprint,contact_id) VALUES($1,$2,$3,$4,$5)`, c.RequestKey, campaign, actor, fingerprint, id); err != nil {
		return out, err
	}
	out.ID = id
	out.CompanyID = company
	out.Name = c.FirstName + " " + c.LastName
	if err = contactRolesAudit(ctx, tx, campaign, actor, "contact_created", []models.CampaignContactAuditChange{{ContactID: id, CompanyID: company, Name: out.Name, After: c.Roles}}); err != nil {
		return out, err
	}
	contacts, err := campaignContactsForVendors(ctx, tx, snapshot, campaign, []int64{company})
	if err != nil {
		return out, err
	}
	for _, n := range contacts {
		if n.ID == id {
			return n, tx.Commit()
		}
	}
	return out, services.ErrNotFound
}
