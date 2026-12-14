package migration_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"gohst/app/models"
	"gohst/app/repositories/postgres"
	"gohst/app/services"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
)

func TestRealVendorAccess(t *testing.T) {
	if os.Getenv("DOA_VENDOR_FIXTURE") == "" {
		t.Skip("run scripts/verify_vendor_real_data.py")
	}
	db, err := sql.Open("postgres", os.Getenv("DOA_TEST_DATABASE_DSN"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	var name string
	if err = db.QueryRow("SELECT current_database()").Scan(&name); err != nil || !strings.HasPrefix(name, "doamanager_slice_test_") {
		t.Fatal("requires disposable database")
	}
	id := func(key string) int64 {
		v, _ := strconv.ParseInt(os.Getenv("DOA_VENDOR_"+key), 10, 64)
		if v <= 0 {
			t.Fatal("missing real sample " + key)
		}
		return v
	}
	ca, cb, cc, ta, tb := id("COMPANY_A"), id("COMPANY_B"), id("COMPANY_C"), id("CONTACT_A"), id("CONTACT_B")
	accounts, err := services.NewAccountService(postgres.NewAccounts(db))
	if err != nil {
		t.Fatal(err)
	}
	repo := postgres.NewVendors(db)
	service := services.NewVendorService(repo, accounts, "http://localhost")
	var adminID int64
	if err = db.QueryRow("SELECT id FROM users WHERE email=$1", os.Getenv("DOA_BROWSER_STAFF_EMAIL")).Scan(&adminID); err != nil {
		t.Fatal(err)
	}
	admin, err := accounts.Profile(ctx, adminID)
	if err != nil {
		t.Fatal(err)
	}
	var sourceEmailA, sourceEmailB, sourceName string
	if err = db.QueryRow("SELECT lower(trim(email)),first_name FROM crm.contacts WHERE id=$1", ta).Scan(&sourceEmailA, &sourceName); err != nil {
		t.Fatal(err)
	}
	if err = db.QueryRow("SELECT lower(trim(email)) FROM crm.contacts WHERE id=$1", tb).Scan(&sourceEmailB); err != nil || sourceEmailA != sourceEmailB || ca == cb {
		t.Fatal("requires real same-email contacts across companies")
	}
	access, err := service.Access(ctx, admin, ca)
	if err != nil || !access.CanInvite || len(access.Memberships) != 0 {
		t.Fatal("source access state", err)
	}
	if _, err = service.Issue(ctx, admin, ca, models.VendorInviteChanges{ContactID: tb}); err == nil {
		t.Fatal("cross-company contact invited")
	}
	issue := func(company, contact, revision int64) models.VendorIssuedInvitation {
		t.Helper()
		p, err := service.Issue(ctx, admin, company, models.VendorInviteChanges{ContactID: contact, Revision: revision})
		if err != nil {
			t.Fatal(err)
		}
		if p.EmailSent {
			t.Fatal("claimed an email was sent")
		}
		return p
	}
	token := func(p models.VendorIssuedInvitation) string { u, _ := url.Parse(p.Link); return u.Query().Get("token") }
	first := issue(ca, ta, 0)
	for range 2 {
		if _, err = service.Inspect(ctx, token(first)); err != nil {
			t.Fatal("scanner GET consumed invitation", err)
		}
	}
	second := issue(ca, ta, 1)
	if _, err = service.Inspect(ctx, token(first)); !errors.Is(err, services.ErrInvitationUnavailable) {
		t.Fatal("reissue left old invitation valid", err)
	}
	input := models.VendorAcceptChanges{Token: token(second), FirstName: "Vendor", LastName: "Verification", Password: os.Getenv("DOA_VENDOR_INITIAL_PASSWORD"), PasswordConfirmation: "mismatched"}
	if _, err = service.Accept(ctx, models.StaffProfile{}, input); err == nil {
		t.Fatal("password mismatch accepted")
	}
	input.PasswordConfirmation = input.Password
	type outcome struct {
		p   models.StaffProfile
		err error
	}
	results := make(chan outcome, 2)
	var wg sync.WaitGroup
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			p, err := service.Accept(ctx, models.StaffProfile{}, input)
			results <- outcome{p, err}
		}()
	}
	wg.Wait()
	close(results)
	var vendor models.StaffProfile
	success, rejected := 0, 0
	for o := range results {
		if o.err == nil {
			success++
			vendor = o.p
		} else if errors.Is(o.err, services.ErrInvitationUnavailable) {
			rejected++
		} else {
			t.Fatal(o.err)
		}
	}
	if success != 1 || rejected != 1 || vendor.Role != "vendor" {
		t.Fatal("concurrent invitation did not converge")
	}
	var count int
	if err = db.QueryRow("SELECT count(*) FROM users WHERE lower(trim(email))=$1", sourceEmailA).Scan(&count); err != nil || count != 1 {
		t.Fatal("duplicate login accounts created", err)
	}
	if _, err = service.Inspect(ctx, token(second)); !errors.Is(err, services.ErrInvitationUnavailable) {
		t.Fatal("accepted invitation replayed", err)
	}
	var hashBefore, hashAfter string
	if err = db.QueryRow("SELECT password_hash FROM users WHERE id=$1", vendor.ID).Scan(&hashBefore); err != nil {
		t.Fatal(err)
	}
	another := issue(cb, tb, 0)
	input.Token = token(another)
	if _, err = service.Accept(ctx, models.StaffProfile{}, input); !errors.Is(err, services.ErrInvitationSignIn) {
		t.Fatal("existing-account password could be overwritten", err)
	}
	vendor, err = service.Accept(ctx, vendor, input)
	if err != nil {
		t.Fatal("existing account could not join second company", err)
	}
	if err = db.QueryRow("SELECT password_hash FROM users WHERE id=$1", vendor.ID).Scan(&hashAfter); err != nil || hashBefore != hashAfter {
		t.Fatal("company invitation changed existing password", err)
	}
	companies, err := service.Companies(ctx, vendor)
	if err != nil || len(companies) != 2 {
		t.Fatal("company memberships missing", err)
	}
	if _, err = service.Home(ctx, vendor, cc); !errors.Is(err, services.ErrForbidden) {
		t.Fatal("uninvited company accessible", err)
	}
	if _, err = services.NewDirectoryService(postgres.NewDirectory(db)).Companies(ctx, vendor, models.DirectoryFilter{}); !errors.Is(err, services.ErrForbidden) {
		t.Fatal("vendor entered staff directory", err)
	}
	home, err := service.Home(ctx, vendor, ca)
	if err != nil {
		t.Fatal(err)
	}
	var legacyBilling bool
	if err = db.QueryRow(`SELECT EXISTS(SELECT 1 FROM legacy.records WHERE source_table='contacts' AND (data->>'companyId')::bigint=$1 AND data->>'status'='1' AND data->>'rowStatus'='1' AND data->>'billingContact'='2')`, ca).Scan(&legacyBilling); err != nil || legacyBilling != home.BillingContactReady {
		t.Fatal("legacy billing-contact requirement changed", err)
	}

	safe, _ := json.Marshal(home)
	for _, private := range []string{"password", "internal_note", "billing_email", "token_hash"} {
		if strings.Contains(string(safe), private) {
			t.Fatal("staff data leaked to vendor")
		}
	}
	own, err := service.Profile(ctx, vendor)
	if err != nil {
		t.Fatal(err)
	}
	updated, err := service.UpdateProfile(ctx, vendor, models.VendorProfileChanges{Revision: own.Revision, FirstName: "Vendor", LastName: "Updated verification"})
	if err != nil || updated.Revision != own.Revision+1 {
		t.Fatal("self profile update", err)
	}
	if _, err = service.UpdateProfile(ctx, vendor, models.VendorProfileChanges{Revision: own.Revision, FirstName: "Stale", LastName: "Overwrite"}); !errors.Is(err, services.ErrConflict) {
		t.Fatal("stale profile accepted", err)
	}
	var unchangedName string
	if err = db.QueryRow("SELECT first_name FROM crm.contacts WHERE id=$1", ta).Scan(&unchangedName); err != nil || unchangedName != sourceName {
		t.Fatal("login profile rewrote CRM contact", err)
	}
	oldVersion := vendor.AuthVersion
	vendor, err = service.ChangePassword(ctx, vendor, models.VendorPasswordChanges{CurrentPassword: os.Getenv("DOA_VENDOR_INITIAL_PASSWORD"), Password: os.Getenv("DOA_VENDOR_PASSWORD"), PasswordConfirmation: os.Getenv("DOA_VENDOR_PASSWORD")})
	if err != nil {
		t.Fatal("self password change", err)
	}
	if _, err = accounts.SessionProfile(ctx, vendor.ID, oldVersion); !errors.Is(err, services.ErrAccountInactive) {
		t.Fatal("old account sessions survived password change", err)
	}
	if _, err = accounts.Authenticate(ctx, sourceEmailA, os.Getenv("DOA_VENDOR_INITIAL_PASSWORD")); !errors.Is(err, services.ErrInvalidCredentials) {
		t.Fatal("old password survived")
	}
	if _, err = accounts.Authenticate(ctx, sourceEmailA, os.Getenv("DOA_VENDOR_PASSWORD")); err != nil {
		t.Fatal(err)
	}
	access, err = service.Access(ctx, admin, ca)
	if err != nil {
		t.Fatal(err)
	}
	member := access.Memberships[0]
	if err = service.Revoke(ctx, admin, ca, member.ID, 1); !errors.Is(err, services.ErrConflict) {
		t.Fatal("stale revoke accepted", err)
	}
	if err = service.Revoke(ctx, admin, ca, member.ID, member.Revision); err != nil {
		t.Fatal(err)
	}
	if _, err = service.Home(ctx, vendor, ca); !errors.Is(err, services.ErrForbidden) {
		t.Fatal("revoked company accessible")
	}
	if _, err = service.Home(ctx, vendor, cb); err != nil {
		t.Fatal("revocation removed other company", err)
	}
	pending := issue(ca, ta, member.Revision+1)
	if _, err = db.Exec(`UPDATE portal.invitations SET created_at=clock_timestamp()-interval '2 days',expires_at=clock_timestamp()-interval '1 day' WHERE id=$1`, pending.Invitation.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = service.Inspect(ctx, token(pending)); !errors.Is(err, services.ErrInvitationUnavailable) {
		t.Fatal("expired invitation accepted")
	}
	valid := issue(ca, ta, member.Revision+2)
	input.Token = token(valid)
	vendor, err = service.Accept(ctx, vendor, input)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("UPDATE crm.contacts SET is_deleted=true WHERE id=$1", tb); err != nil {
		t.Fatal(err)
	}
	if _, err = service.Home(ctx, vendor, cb); !errors.Is(err, services.ErrForbidden) {
		t.Fatal("deleted contact retained access")
	}
	if _, err = db.Exec("UPDATE crm.contacts SET is_deleted=false WHERE id=$1", tb); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("UPDATE crm.companies SET is_deleted=true WHERE id=$1", cb); err != nil {
		t.Fatal(err)
	}
	if _, err = service.Home(ctx, vendor, cb); !errors.Is(err, services.ErrForbidden) {
		t.Fatal("deleted company retained access")
	}
	if _, err = db.Exec("UPDATE crm.companies SET is_deleted=false WHERE id=$1", cb); err != nil {
		t.Fatal(err)
	}
	if _, err = service.Home(ctx, vendor, cb); err != nil {
		t.Fatal("restored explicit company membership unavailable", err)
	}
	var rawContacts, canonicalContacts int
	if err = db.QueryRow(`SELECT (SELECT count(*) FROM legacy.records WHERE source_table='contacts'),(SELECT count(*) FROM crm.contacts)`).Scan(&rawContacts, &canonicalContacts); err != nil || rawContacts != canonicalContacts {
		t.Fatal("source contacts lost", err)
	}
	t.Logf("real duplicate-address contacts retained (%d); one login, two explicit company grants; scanner/reissue/replay/expiry/concurrency, revocation, profile/password/session and source-isolation checks passed", canonicalContacts)
}
