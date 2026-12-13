package migration_test

import (
	"context"
	"database/sql"
	"errors"
	"gohst/app/models"
	"gohst/app/repositories/postgres"
	"gohst/app/services"
	"strconv"
	"strings"
	"testing"
)

func verifyCampaignContacts(t *testing.T, db *sql.DB, a models.StaffProfile) {
	ctx := context.Background()
	s := services.NewCampaignContactService(postgres.NewCampaignContacts(db))
	if _, err := db.Exec(`INSERT INTO rfp.campaign_contacts(campaign_id,contact_id,availability,production,contracts,pop) VALUES(101,1,false,true,false,false),(101,3,true,false,true,true)`); err != nil {
		t.Fatal(err)
	}
	p, err := s.List(ctx, a, 101, models.CampaignContactFilter{})
	if err != nil || p.Total != 1 || len(p.Vendors) != 1 || len(p.Vendors[0].Contacts) != 2 {
		t.Fatalf("matrix scope lost contacts: %+v %v", p, err)
	}
	var old models.CampaignContact
	for _, c := range p.Vendors[0].Contacts {
		if c.ID == 1 {
			old = c
		}
	}
	if !old.Defaults.Availability || !old.Defaults.Production || old.Roles.Availability || !old.Roles.Production {
		t.Fatalf("profile defaults conflated with campaign selections: %+v", old)
	}
	changedRoles := models.CampaignContactRoles{Availability: true, Production: true, POP: true}
	result, err := s.Update(ctx, a, 101, models.CampaignContactChanges{Items: []models.CampaignContactChange{{ContactID: old.ID, Revision: old.Revision, Roles: changedRoles}}})
	if err != nil || len(result) != 1 || result[0].Roles != changedRoles || result[0].Revision != old.Revision+1 {
		t.Fatal("matrix update failed", err)
	}
	current := result[0]
	result, err = s.Update(ctx, a, 101, models.CampaignContactChanges{Items: []models.CampaignContactChange{{ContactID: current.ID, Revision: current.Revision, Roles: current.Roles}}})
	if err != nil || result[0].Revision != current.Revision {
		t.Fatal("no-op matrix save changed revision", err)
	}
	h, err := s.History(ctx, a, 101, 1)
	if err != nil || h.Total != 1 {
		t.Fatal("role history count incorrect", err)
	}
	var inactiveAvailability bool
	if err = db.QueryRow("SELECT availability FROM rfp.campaign_contacts WHERE campaign_id=101 AND contact_id=3").Scan(&inactiveAvailability); err != nil || !inactiveAvailability {
		t.Fatal("filtered/inactive selections were cleared", err)
	}
	// A valid change followed by a forbidden row must leave every row untouched.
	_, err = s.Update(ctx, a, 101, models.CampaignContactChanges{Items: []models.CampaignContactChange{{ContactID: 1, Revision: current.Revision, Roles: models.CampaignContactRoles{}}, {ContactID: 2}}})
	if !errors.Is(err, services.ErrForbidden) {
		t.Fatal("cross-type matrix write allowed", err)
	}
	p, _ = s.List(ctx, a, 101, models.CampaignContactFilter{})
	for _, c := range p.Vendors[0].Contacts {
		if c.ID == 1 && c.Roles != current.Roles {
			t.Fatal("partial batch escaped rollback")
		}
	}
	// Existing RFP updates use the same trigger/revision as the Contacts screen.
	if _, err = db.Exec("UPDATE rfp.campaign_contacts SET availability=false,updated_by=$1 WHERE campaign_id=101 AND contact_id=1", a.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Update(ctx, a, 101, models.CampaignContactChanges{Items: []models.CampaignContactChange{{ContactID: 1, Revision: current.Revision, Roles: current.Roles}}}); !errors.Is(err, services.ErrConflict) {
		t.Fatal("RFP change did not invalidate stale matrix", err)
	}
	outcomes := make(chan error, 2)
	for _, roles := range []models.CampaignContactRoles{{Contracts: true}, {Production: true}} {
		go func(roles models.CampaignContactRoles) {
			_, e := s.Update(ctx, a, 101, models.CampaignContactChanges{Items: []models.CampaignContactChange{{ContactID: 1, Revision: current.Revision + 1, Roles: roles}}})
			outcomes <- e
		}(roles)
	}
	e1, e2 := <-outcomes, <-outcomes
	if !((e1 == nil && errors.Is(e2, services.ErrConflict)) || (e2 == nil && errors.Is(e1, services.ErrConflict))) {
		t.Fatal("concurrent matrix update lost changes", e1, e2)
	}
	c := models.CampaignContactCreate{CompanyID: 1, FirstName: "Native", LastName: "Person", Email: "new-person@example.invalid", Roles: changedRoles, RequestKey: strings.Repeat("a", 32)}
	created, err := s.Create(ctx, a, 101, c)
	if err != nil || created.CompanyID != 1 || created.Roles != changedRoles {
		t.Fatal("native CRM contact creation failed", err)
	}
	replay, err := s.Create(ctx, a, 101, c)
	if err != nil || replay.ID != created.ID {
		t.Fatal("creation replay duplicated contact", err)
	}
	c.FirstName = "Different"
	if _, err = s.Create(ctx, a, 101, c); !errors.Is(err, services.ErrConflict) {
		t.Fatal("creation key accepted different payload", err)
	}
	c.RequestKey = strings.Repeat("b", 32)
	if _, err = s.Create(ctx, a, 101, c); err == nil {
		t.Fatal("same-vendor duplicate email silently accepted")
	}
	c.AllowDuplicate = true
	duplicate, err := s.Create(ctx, a, 101, c)
	if err != nil || duplicate.ID == created.ID {
		t.Fatal("explicit same-email contact was merged", err)
	}
	c.CompanyID = 0
	c.NewCompanyName = "New native vendor"
	c.RequestKey = strings.Repeat("c", 32)
	c.AllowDuplicate = false
	foreign, err := s.Create(ctx, a, 101, c)
	if err != nil || foreign.CompanyID == 1 || foreign.ID == created.ID {
		t.Fatal("shared email merged companies", err)
	}
	var legacyID, sourceSnapshot sql.NullInt64
	if err = db.QueryRow("SELECT legacy_id,source_snapshot_id FROM crm.contacts WHERE id=$1", created.ID).Scan(&legacyID, &sourceSnapshot); err != nil || legacyID.Valid || sourceSnapshot.Valid {
		t.Fatal("invented legacy provenance for native contact", err)
	}
	directory := services.NewDirectoryService(postgres.NewDirectory(db))
	profile, err := directory.Contact(ctx, a, created.ID)
	if err != nil || profile.FirstName != "Native" {
		t.Fatal("new contact missing from shared directory", err)
	}
	phone := "Updated native phone"
	crm := services.NewCRMService(postgres.NewCRM(db))
	if _, err = crm.UpdateContact(ctx, a, created.ID, models.ContactChanges{Revision: profile.Revision, OfficePhone: &phone}); err != nil {
		t.Fatal("existing CRM editor cannot edit native contact", err)
	}
	history, err := crm.History(ctx, a, "contact", created.ID, 1)
	if err != nil || history.Total != 2 {
		t.Fatal("native CRM creation/edit audit missing", err)
	}
	if _, err = s.Create(ctx, a, 102, c); !errors.Is(err, services.ErrDeleted) {
		t.Fatal("deleted campaign accepted contact", err)
	}
	if _, err = s.Update(ctx, a, 102, models.CampaignContactChanges{Items: []models.CampaignContactChange{{ContactID: 1}}}); !errors.Is(err, services.ErrDeleted) {
		t.Fatal("deleted campaign accepted selections", err)
	}
	// Audit failure rolls back the company, contact, roles and creation receipt.
	if _, err = db.Exec(`CREATE FUNCTION campaign.reject_contact_audit() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'test audit failure'; END $$;CREATE TRIGGER reject_contact_audit BEFORE INSERT ON campaign.contact_audit FOR EACH ROW EXECUTE FUNCTION campaign.reject_contact_audit()`); err != nil {
		t.Fatal(err)
	}
	c.NewCompanyName = "Must roll back vendor"
	c.RequestKey = strings.Repeat("d", 32)
	if _, err = s.Create(ctx, a, 101, c); err == nil {
		t.Fatal("audit failure accepted new contact")
	}
	var leaked int
	if err = db.QueryRow("SELECT count(*) FROM crm.companies WHERE name='Must roll back vendor'").Scan(&leaked); err != nil || leaked != 0 {
		t.Fatal("creation audit failure leaked company", err)
	}
	if _, err = db.Exec(`DROP TRIGGER reject_contact_audit ON campaign.contact_audit;DROP FUNCTION campaign.reject_contact_audit()`); err != nil {
		t.Fatal(err)
	}
	ids := make(chan int64, 2)
	errs := make(chan error, 2)
	c.NewCompanyName = "Concurrent vendor"
	c.RequestKey = strings.Repeat("e", 32)
	for range 2 {
		go func() { n, e := s.Create(ctx, a, 101, c); ids <- n.ID; errs <- e }()
	}
	first, last := <-ids, <-ids
	if first == 0 || first != last {
		t.Fatal("concurrent create duplicated contacts")
	}
	if e := <-errs; e != nil {
		t.Fatal(e)
	}
	if e := <-errs; e != nil {
		t.Fatal(e)
	}
	for i := range 27 {
		c.NewCompanyName = "Page vendor " + strconv.Itoa(100+i)
		c.RequestKey = strings.Repeat("f", 29) + strconv.Itoa(100+i)
		if _, err = s.Create(ctx, a, 101, c); err != nil {
			t.Fatal(err)
		}
	}
	page1, err := s.List(ctx, a, 101, models.CampaignContactFilter{Query: "Page vendor", Scope: "assigned"})
	if err != nil || page1.Total != 27 || len(page1.Vendors) != 25 {
		t.Fatal("first vendor page incorrect", err)
	}
	page2, err := s.List(ctx, a, 101, models.CampaignContactFilter{Query: "Page vendor", Scope: "assigned", Page: 2})
	if err != nil || page2.Total != 27 || len(page2.Vendors) != 2 || page1.Vendors[24].ID == page2.Vendors[0].ID {
		t.Fatal("vendor pagination repeated/lost rows", err)
	}
	emptyPage, e := s.List(ctx, a, 101, models.CampaignContactFilter{Query: "Page vendor", Scope: "assigned", Page: 3})
	if e != nil || emptyPage.Total != 27 || len(emptyPage.Vendors) != 0 {
		t.Fatal("empty vendor page lost its total", e)
	}
	filtered, err := s.List(ctx, a, 101, models.CampaignContactFilter{Query: "%", Scope: "all"})
	if err != nil || filtered.Total != 0 {
		t.Fatal("vendor literal search became SQL wildcard", err)
	}
	var snapshot int64
	_ = db.QueryRow("SELECT snapshot_id FROM legacy.current_snapshot").Scan(&snapshot)
	if _, err = db.Exec("DELETE FROM readmodel.campaign_markets WHERE snapshot_id=$1 AND campaign_id=101", snapshot); err != nil {
		t.Fatal(err)
	}
	var eligible int
	if err = db.QueryRow("SELECT count(*) FROM rfp.eligible_units($1,101,1,true)", snapshot).Scan(&eligible); err != nil || eligible == 0 {
		t.Fatal("no-market campaign incorrectly excluded every vendor", err)
	}
	// A later reviewed profile edit wins over the source-default correction.
	profile, err = directory.Contact(ctx, a, 1)
	if err != nil {
		t.Fatal(err)
	}
	disabled := false
	if _, err = crm.UpdateContact(ctx, a, 1, models.ContactChanges{Revision: profile.Revision, Availability: &disabled}); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("SELECT crm.correct_availability_defaults()"); err != nil {
		t.Fatal(err)
	}
	profile, err = directory.Contact(ctx, a, 1)
	if err != nil || profile.Responsibilities.Availability {
		t.Fatal("source mapping correction overwrote a deliberate default edit", err)
	}
}
