package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"gohst/app/models"
	"gohst/app/services"
	"net/mail"
	"strings"
	"time"
)

type Vendors struct{ db *sql.DB }

func NewVendors(db *sql.DB) *Vendors { return &Vendors{db} }

const eligibleVendor = `c.type_id=3 AND c.business_status=1 AND NOT c.is_deleted`
const eligibleContact = `ct.business_status=1 AND NOT ct.is_deleted`
const usableMembership = `m.state='active' AND ` + eligibleVendor + ` AND EXISTS(SELECT 1 FROM portal.membership_contacts mc JOIN crm.contacts ct ON ct.id=mc.contact_id AND ct.company_id=mc.company_id WHERE mc.membership_id=m.id AND ` + eligibleContact + `)`

func vendorCompany(ctx context.Context, tx *sql.Tx, company int64) (string, error) {
	var name string
	err := tx.QueryRowContext(ctx, `SELECT c.name FROM crm.companies c WHERE c.id=$1 AND `+eligibleVendor+` FOR SHARE`, company).Scan(&name)
	if errors.Is(err, sql.ErrNoRows) {
		return "", services.ErrForbidden
	}
	return name, err
}
func portalAudit(ctx context.Context, tx *sql.Tx, member *int64, account *int64, actor int64, action string, metadata map[string]any) error {
	raw, err := json.Marshal(metadata)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO portal.audit_events(membership_id,account_id,actor_id,action,metadata) VALUES($1,$2,$3,$4,$5)`, member, account, actor, action, string(raw))
	return err
}
func (r *Vendors) Access(ctx context.Context, company int64) (models.VendorAccess, error) {
	p := models.VendorAccess{CompanyID: company, Contacts: []models.VendorContactChoice{}, Memberships: []models.VendorMembership{}}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	if err := r.db.QueryRowContext(ctx, `SELECT c.name,(c.business_status=1 AND NOT c.is_deleted) FROM crm.companies c WHERE c.id=$1 AND c.type_id=3`, company).Scan(&p.CompanyName, &p.CanInvite); err != nil {
		return p, notVendorFound(err)
	}
	rows, err := r.db.QueryContext(ctx, `SELECT ct.id,trim(concat_ws(' ',ct.first_name,ct.last_name)),ct.email FROM crm.contacts ct WHERE ct.company_id=$1 AND `+eligibleContact+` ORDER BY ct.last_name,ct.first_name,ct.id`, company)
	if err != nil {
		return p, err
	}
	for rows.Next() {
		var c models.VendorContactChoice
		if err = rows.Scan(&c.ID, &c.Name, &c.Email); err != nil {
			rows.Close()
			return p, err
		}
		p.Contacts = append(p.Contacts, c)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return p, err
	}
	rows, err = r.db.QueryContext(ctx, `SELECT m.id,m.company_id,c.name,m.login_email,m.state,m.revision,m.account_id,coalesce((SELECT string_agg(trim(concat_ws(' ',ct.first_name,ct.last_name)),', ' ORDER BY ct.id) FROM portal.membership_contacts mc JOIN crm.contacts ct ON ct.id=mc.contact_id WHERE mc.membership_id=m.id),''),(SELECT expires_at FROM portal.invitations i WHERE i.membership_id=m.id AND i.accepted_at IS NULL AND i.revoked_at IS NULL) FROM portal.memberships m JOIN crm.companies c ON c.id=m.company_id WHERE m.company_id=$1 ORDER BY m.login_email,m.id`, company)
	if err != nil {
		return p, err
	}
	defer rows.Close()
	for rows.Next() {
		m, err := scanVendorMembership(rows)
		if err != nil {
			return p, err
		}
		p.Memberships = append(p.Memberships, m)
	}
	return p, rows.Err()
}
func notVendorFound(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return services.ErrNotFound
	}
	return err
}
func scanVendorMembership(row scanner) (models.VendorMembership, error) {
	var m models.VendorMembership
	err := row.Scan(&m.ID, &m.CompanyID, &m.CompanyName, &m.Email, &m.State, &m.Revision, &m.AccountID, &m.ContactNames, &m.ExpiresAt)
	return m, err
}
func (r *Vendors) Issue(ctx context.Context, actor, company int64, c models.VendorInviteChanges, hash []byte, expires time.Time) (models.VendorInvitation, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var p models.VendorInvitation
	tx, err := beginTrackedTx(ctx, r.db, nil, actor, "vendor.go.Issue")
	if err != nil {
		return p, err
	}
	defer tx.Rollback()
	p.CompanyName, err = vendorCompany(ctx, tx, company)
	if err != nil {
		return p, err
	}
	p.CompanyID = company
	var email string
	if err = tx.QueryRowContext(ctx, `SELECT ct.email,ct.first_name,ct.last_name FROM crm.contacts ct WHERE ct.id=$1 AND ct.company_id=$2 AND `+eligibleContact+` FOR SHARE`, c.ContactID, company).Scan(&email, &p.FirstName, &p.LastName); err != nil {
		return p, notVendorFound(err)
	}
	email = strings.ToLower(strings.TrimSpace(email))
	parsed, parseErr := mail.ParseAddress(email)
	if parseErr != nil || parsed.Address != email || len(email) > 255 {
		return p, &services.ValidationError{Fields: map[string]string{"_form": "This contact needs a valid delivery email before portal access can be invited."}}
	}
	p.Email = email
	if _, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,7111701))`, email); err != nil {
		return p, err
	}
	var role string
	var activeAccount bool
	err = tx.QueryRowContext(ctx, `SELECT r.name,u.active FROM users u JOIN roles r ON r.id=u.role_id WHERE lower(trim(u.email))=$1`, email).Scan(&role, &activeAccount)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return p, err
	}
	if err == nil && (role != "vendor" || !activeAccount) {
		return p, &services.ValidationError{Fields: map[string]string{"_form": "This email belongs to a staff or inactive account. Ask your DOA administrator to review the login address."}}
	}
	var revision int64
	var state string
	err = tx.QueryRowContext(ctx, `SELECT id,revision,state FROM portal.memberships WHERE company_id=$1 AND login_email=$2 FOR UPDATE`, company, email).Scan(&p.MembershipID, &revision, &state)
	if errors.Is(err, sql.ErrNoRows) {
		if c.Revision != 0 {
			return p, services.ErrConflict
		}
		err = tx.QueryRowContext(ctx, `INSERT INTO portal.memberships(company_id,login_email,state,created_by) VALUES($1,$2,'invited',$3) RETURNING id,revision`, company, email, actor).Scan(&p.MembershipID, &revision)
	} else if err == nil {
		if revision != c.Revision || state == "active" {
			return p, services.ErrConflict
		}
		revision++
		_, err = tx.ExecContext(ctx, `UPDATE portal.memberships SET state='invited',revision=$1,revoked_at=NULL WHERE id=$2`, revision, p.MembershipID)
	}
	if err != nil {
		return p, err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO portal.membership_contacts(membership_id,company_id,contact_id) VALUES($1,$2,$3) ON CONFLICT DO NOTHING`, p.MembershipID, company, c.ContactID); err != nil {
		return p, err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE portal.invitations SET revoked_at=clock_timestamp() WHERE membership_id=$1 AND accepted_at IS NULL AND revoked_at IS NULL`, p.MembershipID); err != nil {
		return p, err
	}
	p.ExpiresAt = expires
	if err = tx.QueryRowContext(ctx, `INSERT INTO portal.invitations(membership_id,contact_id,membership_revision,token_hash,expires_at,created_by) VALUES($1,$2,$3,$4,$5,$6) RETURNING id`, p.MembershipID, c.ContactID, revision, hash, expires, actor).Scan(&p.ID); err != nil {
		return p, err
	}
	if err = portalAudit(ctx, tx, &p.MembershipID, nil, actor, "invited", map[string]any{"invitation_id": p.ID, "contact_id": c.ContactID, "revision": revision}); err != nil {
		return p, err
	}
	if _, err = PublishActivity(ctx, tx, models.ActivityDraft{OperationKey: fmt.Sprintf("vendor-access:invite:%d", p.ID), EventType: "vendor_access_invited", Category: "sales", SubjectType: "company", SubjectID: company, ActorID: actor, Title: "Vendor access invited", Summary: p.CompanyName}); err != nil {
		return p, err
	}
	return p, tx.Commit()
}

const inspectInvitation = `SELECT i.id,m.id,c.id,c.name,m.login_email,ct.first_name,ct.last_name,i.expires_at,EXISTS(SELECT 1 FROM users u WHERE lower(trim(u.email))=m.login_email)
 FROM portal.invitations i JOIN portal.memberships m ON m.id=i.membership_id JOIN crm.companies c ON c.id=m.company_id JOIN crm.contacts ct ON ct.id=i.contact_id AND ct.company_id=c.id
 WHERE i.token_hash=$1 AND i.accepted_at IS NULL AND i.revoked_at IS NULL AND i.expires_at>clock_timestamp() AND m.state='invited' AND m.revision=i.membership_revision AND ` + eligibleVendor + ` AND ` + eligibleContact

func scanVendorInvitation(row scanner) (models.VendorInvitation, error) {
	var p models.VendorInvitation
	err := row.Scan(&p.ID, &p.MembershipID, &p.CompanyID, &p.CompanyName, &p.Email, &p.FirstName, &p.LastName, &p.ExpiresAt, &p.ExistingAccount)
	if errors.Is(err, sql.ErrNoRows) {
		return p, services.ErrInvitationUnavailable
	}
	return p, err
}
func (r *Vendors) Inspect(ctx context.Context, hash []byte) (models.VendorInvitation, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return scanVendorInvitation(r.db.QueryRowContext(ctx, inspectInvitation, hash))
}
func (r *Vendors) Accept(ctx context.Context, hash []byte, actor models.StaffProfile, c models.VendorAcceptChanges, passwordHash string) (models.StaffProfile, error) {
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	tx, err := beginTrackedTx(ctx, r.db, nil, actor, "vendor.go.Accept")
	if err != nil {
		return actor, err
	}
	defer tx.Rollback()
	inv, err := scanVendorInvitation(tx.QueryRowContext(ctx, inspectInvitation, hash))
	if err != nil {
		return actor, err
	}
	// Lock order is shared by issue/revoke/accept: company, normalized email, membership, invitation.
	if _, err = vendorCompany(ctx, tx, inv.CompanyID); err != nil {
		return actor, services.ErrInvitationUnavailable
	}
	var checkedContact int64
	if err = tx.QueryRowContext(ctx, `SELECT ct.id FROM crm.contacts ct JOIN portal.invitations i ON i.contact_id=ct.id WHERE i.id=$1 AND ct.company_id=$2 AND `+eligibleContact+` FOR SHARE OF ct`, inv.ID, inv.CompanyID).Scan(&checkedContact); err != nil {
		return actor, services.ErrInvitationUnavailable
	}
	if _, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,7111701))`, inv.Email); err != nil {
		return actor, err
	}
	var id int64
	if err = tx.QueryRowContext(ctx, `SELECT id FROM portal.memberships WHERE id=$1 FOR UPDATE`, inv.MembershipID).Scan(&id); err != nil {
		return actor, err
	}
	if err = tx.QueryRowContext(ctx, `SELECT id FROM portal.invitations WHERE id=$1 FOR UPDATE`, inv.ID).Scan(&id); err != nil {
		return actor, err
	}
	inv, err = scanVendorInvitation(tx.QueryRowContext(ctx, inspectInvitation, hash))
	if err != nil {
		return actor, err
	}
	var account models.StaffAccount
	err = tx.QueryRowContext(ctx, accountColumns+`WHERE lower(trim(u.email))=$1 FOR UPDATE OF u`, inv.Email).Scan(&account.ID, &account.FirstName, &account.LastName, &account.Email, &account.PasswordHash, &account.Role, &account.Active, &account.AuthVersion)
	if err == nil {
		if actor.ID != account.ID || actor.Role != "vendor" || account.Role != "vendor" || !account.Active || actor.AuthVersion != account.AuthVersion {
			return models.StaffProfile{}, services.ErrInvitationSignIn
		}
	} else if errors.Is(err, sql.ErrNoRows) {
		if actor.ID != 0 || passwordHash == "" {
			return models.StaffProfile{}, services.ErrInvitationSignIn
		}
		if _, err = tx.ExecContext(ctx, `SELECT set_config('record_audit.actor_kind','self_service',true),set_config('record_audit.actor_label','Invited vendor registration',true)`); err != nil {
			return actor, err
		}
		err = tx.QueryRowContext(ctx, `INSERT INTO users(firstname,lastname,email,password_hash,role_id) SELECT $1,$2,$3,$4,id FROM roles WHERE name='vendor' RETURNING id`, c.FirstName, c.LastName, inv.Email, passwordHash).Scan(&account.ID)
		if err != nil {
			return models.StaffProfile{}, err
		}
		account.FirstName = c.FirstName
		account.LastName = c.LastName
		account.Email = inv.Email
		account.Role = "vendor"
		account.Active = true
		account.AuthVersion = 1
	} else {
		return models.StaffProfile{}, err
	}
	if err = bindTrackedTx(ctx, tx, models.StaffProfile{ID: account.ID, AuthVersion: account.AuthVersion}, "vendor.Accept.validated-account"); err != nil {
		return actor, err
	}

	if _, err = tx.ExecContext(ctx, `UPDATE portal.memberships SET account_id=$1,state='active',accepted_at=clock_timestamp(),revoked_at=NULL,revision=revision+1 WHERE id=$2`, account.ID, inv.MembershipID); err != nil {
		return models.StaffProfile{}, err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE portal.invitations SET accepted_at=clock_timestamp() WHERE id=$1`, inv.ID); err != nil {
		return models.StaffProfile{}, err
	}
	if err = portalAudit(ctx, tx, &inv.MembershipID, &account.ID, account.ID, "accepted", map[string]any{"invitation_id": inv.ID}); err != nil {
		return models.StaffProfile{}, err
	}
	var inviter int64
	if err = tx.QueryRowContext(ctx, `SELECT created_by FROM portal.invitations WHERE id=$1`, inv.ID).Scan(&inviter); err != nil {
		return models.StaffProfile{}, err
	}
	if _, err = PublishActivity(ctx, tx, models.ActivityDraft{OperationKey: fmt.Sprintf("vendor-access:accept:%d", inv.ID), EventType: "vendor_access_accepted", Category: "vendor", SubjectType: "company", SubjectID: inv.CompanyID, ActorID: account.ID, Title: "Vendor access accepted", Summary: inv.CompanyName, DirectAccounts: []int64{inviter}}); err != nil {
		return models.StaffProfile{}, err
	}
	if err = tx.Commit(); err != nil {
		return models.StaffProfile{}, err
	}
	return models.StaffProfile{ID: account.ID, FirstName: account.FirstName, LastName: account.LastName, Email: account.Email, Role: account.Role, AuthVersion: account.AuthVersion}, nil
}
func (r *Vendors) Revoke(ctx context.Context, actor, company, member, revision int64) error {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	tx, err := beginTrackedTx(ctx, r.db, nil, actor, "vendor.go.Revoke")
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// Revocation remains available for deleted/inactive companies; it never grants access.
	var companyName string
	if err = tx.QueryRowContext(ctx, `SELECT name FROM crm.companies WHERE id=$1 FOR SHARE`, company).Scan(&companyName); err != nil {
		return notVendorFound(err)
	}
	var current int64
	var state string
	if err = tx.QueryRowContext(ctx, `SELECT revision,state FROM portal.memberships WHERE id=$1 AND company_id=$2 FOR UPDATE`, member, company).Scan(&current, &state); err != nil {
		return notVendorFound(err)
	}
	if revision != current {
		return services.ErrConflict
	}
	if state == "revoked" {
		return tx.Commit()
	}
	if _, err = tx.ExecContext(ctx, `UPDATE portal.memberships SET state='revoked',revoked_at=clock_timestamp(),revision=revision+1 WHERE id=$1`, member); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE portal.invitations SET revoked_at=clock_timestamp() WHERE membership_id=$1 AND accepted_at IS NULL AND revoked_at IS NULL`, member); err != nil {
		return err
	}
	if err = portalAudit(ctx, tx, &member, nil, actor, "revoked", map[string]any{"revision": revision + 1}); err != nil {
		return err
	}
	if _, err = PublishActivity(ctx, tx, models.ActivityDraft{OperationKey: fmt.Sprintf("vendor-access:revoke:%d:%d", member, revision+1), EventType: "vendor_access_revoked", Category: "sales", SubjectType: "company", SubjectID: company, ActorID: actor, Title: "Vendor access revoked", Summary: companyName}); err != nil {
		return err
	}
	return tx.Commit()
}

const vendorMembershipColumns = `m.id,m.company_id,c.name,m.login_email,m.state,m.revision,m.account_id,''::text,NULL::timestamptz`

func (r *Vendors) Companies(ctx context.Context, user int64) ([]models.VendorMembership, error) {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	out := []models.VendorMembership{}
	rows, err := r.db.QueryContext(ctx, `SELECT `+vendorMembershipColumns+` FROM portal.memberships m JOIN crm.companies c ON c.id=m.company_id JOIN users u ON u.id=m.account_id JOIN roles r ON r.id=u.role_id WHERE m.account_id=$1 AND u.active AND r.name='vendor' AND `+usableMembership+` ORDER BY c.name,c.id`, user)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		m, err := scanVendorMembership(rows)
		if err != nil {
			return out, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}
func (r *Vendors) Home(ctx context.Context, user, company int64) (models.VendorHome, error) {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	var p models.VendorHome
	tx, err := beginTrackedTx(ctx, r.db, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead}, user, "vendor.go.Home")
	if err != nil {
		return p, err
	}
	defer tx.Rollback()
	p.Membership, err = scanVendorMembership(tx.QueryRowContext(ctx, `SELECT `+vendorMembershipColumns+` FROM portal.memberships m JOIN crm.companies c ON c.id=m.company_id JOIN users u ON u.id=m.account_id JOIN roles r ON r.id=u.role_id WHERE m.account_id=$1 AND m.company_id=$2 AND u.active AND r.name='vendor' AND `+usableMembership, user, company))
	if errors.Is(err, sql.ErrNoRows) {
		return p, services.ErrForbidden
	}
	if err != nil {
		return p, err
	}
	if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM readmodel.inventory b JOIN legacy.current_snapshot s ON s.snapshot_id=b.snapshot_id WHERE b.company_id=$1 AND b.row_status=1 AND b.status=1`, company).Scan(&p.InventoryCount); err != nil {
		return p, err
	}
	if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM crm.contacts ct JOIN crm.contact_responsibilities cr ON cr.contact_id=ct.id AND cr.responsibility_key='billing' AND cr.enabled WHERE ct.company_id=$1 AND ct.business_status=1 AND NOT ct.is_deleted)`, company).Scan(&p.BillingContactReady); err != nil {
		return p, err
	}
	return p, tx.Commit()
}
func (r *Vendors) Profile(ctx context.Context, user int64) (models.VendorProfile, error) {
	var p models.VendorProfile
	p.Account.ID = user
	err := r.db.QueryRowContext(ctx, `SELECT u.firstname,u.lastname,u.email,r.name,u.auth_version,u.profile_revision FROM users u JOIN roles r ON r.id=u.role_id WHERE u.id=$1 AND u.active AND r.name='vendor'`, user).Scan(&p.Account.FirstName, &p.Account.LastName, &p.Account.Email, &p.Account.Role, &p.Account.AuthVersion, &p.Revision)
	return p, notVendorFound(err)
}
func (r *Vendors) UpdateProfile(ctx context.Context, actor models.StaffProfile, c models.VendorProfileChanges) (models.VendorProfile, error) {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	var p models.VendorProfile
	tx, err := beginTrackedTx(ctx, r.db, nil, actor, "vendor.go.UpdateProfile")
	if err != nil {
		return p, err
	}
	defer tx.Rollback()
	var revision, version int64
	var first, last string
	if err = tx.QueryRowContext(ctx, `SELECT profile_revision,auth_version,firstname,lastname FROM users WHERE id=$1 AND active AND role_id=(SELECT id FROM roles WHERE name='vendor') FOR UPDATE`, actor.ID).Scan(&revision, &version, &first, &last); err != nil {
		return p, services.ErrAccountInactive
	}
	if version != actor.AuthVersion {
		return p, services.ErrAccountInactive
	}
	if revision != c.Revision {
		return p, services.ErrConflict
	}
	if first != c.FirstName || last != c.LastName {
		if _, err = tx.ExecContext(ctx, `UPDATE users SET firstname=$1,lastname=$2,profile_revision=profile_revision+1 WHERE id=$3`, c.FirstName, c.LastName, actor.ID); err != nil {
			return p, err
		}
		if err = portalAudit(ctx, tx, nil, &actor.ID, actor.ID, "profile_updated", map[string]any{"revision": revision + 1, "previous_first_name": first, "previous_last_name": last, "first_name": c.FirstName, "last_name": c.LastName}); err != nil {
			return p, err
		}
	}
	if err = tx.Commit(); err != nil {
		return p, err
	}
	return r.Profile(ctx, actor.ID)
}
func (r *Vendors) ChangePassword(ctx context.Context, actor models.StaffProfile, hash string) (models.StaffProfile, error) {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	tx, err := beginTrackedTx(ctx, r.db, nil, actor, "vendor.go.ChangePassword")
	if err != nil {
		return actor, err
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx, `UPDATE users SET password_hash=$1,auth_version=auth_version+1,profile_revision=profile_revision+1 WHERE id=$2 AND auth_version=$3 AND active AND role_id=(SELECT id FROM roles WHERE name='vendor')`, hash, actor.ID, actor.AuthVersion)
	if err != nil {
		return actor, err
	}
	n, _ := result.RowsAffected()
	if n != 1 {
		return actor, services.ErrAccountInactive
	}
	if err = portalAudit(ctx, tx, nil, &actor.ID, actor.ID, "password_changed", map[string]any{}); err != nil {
		return actor, err
	}
	if err = tx.Commit(); err != nil {
		return actor, err
	}
	actor.AuthVersion++
	return actor, nil
}
