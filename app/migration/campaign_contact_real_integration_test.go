package migration_test

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"gohst/app/models"
	"gohst/app/repositories/postgres"
	"gohst/app/services"
	"os"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestRealCampaignContacts(t *testing.T) {
	if os.Getenv("DOA_ALLOW_CONTACT_MUTATIONS") != "1" {
		t.Skip("run scripts/verify_campaign_contacts.py")
	}
	db, err := sql.Open("postgres", os.Getenv("DOA_TEST_DATABASE_DSN"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	var name string
	if err = db.QueryRow("SELECT current_database()").Scan(&name); err != nil || !strings.HasPrefix(name, "doamanager_slice_test_") {
		t.Fatal("refusing non-disposable database", err)
	}
	number := func(key string) int64 {
		v, e := strconv.ParseInt(os.Getenv("DOA_RFP_"+key), 10, 64)
		if e != nil || v <= 0 {
			t.Fatal("missing real fixture ID", key)
		}
		return v
	}
	campaign, company, contact := number("CAMPAIGN"), number("COMPANY"), number("CONTACT")
	a := models.StaffProfile{Role: "admin"}
	if err = db.QueryRow("SELECT id,auth_version FROM users WHERE email='rfp-verification@example.invalid'").Scan(&a.ID, &a.AuthVersion); err != nil {
		t.Fatal(err)
	}
	file, err := os.Open(os.Getenv("DOA_RFP_FIXTURE"))
	if err != nil {
		t.Fatal(err)
	}
	scanner := bufio.NewScanner(file)
	scanner.Scan()
	var header struct {
		Expected []int64 `json:"fixture_expected_contact_vendors"`
	}
	err = json.Unmarshal(scanner.Bytes(), &header)
	file.Close()
	if err != nil || len(header.Expected) == 0 {
		t.Fatal("missing independent MySQL eligibility fixture", err)
	}
	type profile struct {
		CompanyID    int64 `json:"companyId"`
		Status       int   `json:"status"`
		RowStatus    int   `json:"rowStatus"`
		Availability int   `json:"availabilityContact"`
		Production   int   `json:"prodContact"`
		Contracts    int   `json:"contractContact"`
		POP          int   `json:"locationContact"`
	}
	profiles := map[int64]profile{}
	profileDefaults := map[int64]models.CampaignContactRoles{}
	rows, err := db.Query(`SELECT source_id,data FROM legacy.records WHERE snapshot_id=(SELECT snapshot_id FROM legacy.current_snapshot) AND source_table='contacts'`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var id int64
		var raw []byte
		var p profile
		if err = rows.Scan(&id, &raw); err != nil {
			t.Fatal(err)
		}
		if err = json.Unmarshal(raw, &p); err != nil {
			t.Fatal(err)
		}
		profiles[id] = p
		profileDefaults[id] = models.CampaignContactRoles{Availability: p.Availability > 0, Production: p.Production == 2, Contracts: p.Contracts == 2, POP: p.POP == 2}
	}
	if err = rows.Err(); err != nil {
		t.Fatal(err)
	}
	rows.Close()
	sourceRoles := map[int64]models.CampaignContactRoles{}
	defaults := map[int64]models.CampaignContactRoles{}
	overrides := map[int64]models.CampaignContactRoles{}
	rows, err = db.Query(`SELECT source_table,data FROM legacy.records WHERE snapshot_id=(SELECT snapshot_id FROM legacy.current_snapshot) AND source_table IN('proposal_contact','company_default_contact')`)
	if err != nil {
		t.Fatal(err)
	}
	merge := func(x, y models.CampaignContactRoles) models.CampaignContactRoles {
		return models.CampaignContactRoles{Availability: x.Availability || y.Availability, Production: x.Production || y.Production, Contracts: x.Contracts || y.Contracts, POP: x.POP || y.POP}
	}
	for rows.Next() {
		var table string
		var raw []byte
		var v struct {
			Campaign     int64 `json:"proposalId"`
			Contact      int64 `json:"contactId"`
			Availability int   `json:"avail"`
			Production   int   `json:"prod"`
			Contracts    int   `json:"contract"`
			POP          int   `json:"pop"`
		}
		if err = rows.Scan(&table, &raw); err != nil {
			t.Fatal(err)
		}
		if err = json.Unmarshal(raw, &v); err != nil {
			t.Fatal(err)
		}
		roles := models.CampaignContactRoles{Availability: v.Availability > 0, Production: v.Production > 0, Contracts: v.Contracts > 0, POP: v.POP > 0}
		if table == "proposal_contact" && v.Campaign == campaign {
			sourceRoles[v.Contact] = merge(sourceRoles[v.Contact], roles)
		} else if table == "company_default_contact" {
			defaults[v.Contact] = merge(defaults[v.Contact], roles)
			p := profiles[v.Contact]
			if p.Status == 1 && p.RowStatus == 1 {
				overrides[p.CompanyID] = merge(overrides[p.CompanyID], roles)
			}
		}
	}
	if err = rows.Err(); err != nil {
		t.Fatal(err)
	}
	rows.Close()
	s := services.NewCampaignContactService(postgres.NewCampaignContacts(db))
	eligible := []int64{}
	checked := 0
	var chosen models.CampaignContact
	for page := 1; ; page++ {
		p, e := s.List(ctx, a, campaign, models.CampaignContactFilter{Scope: "eligible", Page: page, PageSize: 100})
		if e != nil {
			t.Fatal(e)
		}
		for _, v := range p.Vendors {
			if v.EligibleUnits > 0 && v.Active {
				eligible = append(eligible, v.ID)
			}
			for _, c := range v.Contacts {
				if c.ID == contact {
					chosen = c
				}
				expected := profileDefaults[c.ID]
				o, d := overrides[c.CompanyID], defaults[c.ID]
				if o.Availability {
					expected.Availability = d.Availability
				}
				if o.Production {
					expected.Production = d.Production
				}
				if o.Contracts {
					expected.Contracts = d.Contracts
				}
				if o.POP {
					expected.POP = d.POP
				}
				if c.Roles != sourceRoles[c.ID] || c.Defaults != expected || c.ContactDefaults != profileDefaults[c.ID] {
					t.Fatalf("source responsibility mismatch at contact ID %d", c.ID)
				}
				checked++
			}
		}
		if int64(page*100) >= p.Total {
			break
		}
		if page > 100 {
			t.Fatal("unbounded contact pagination")
		}
	}
	sort.Slice(eligible, func(i, j int) bool { return eligible[i] < eligible[j] })
	sort.Slice(header.Expected, func(i, j int) bool { return header.Expected[i] < header.Expected[j] })
	if !reflect.DeepEqual(eligible, header.Expected) {
		t.Fatalf("MySQL/Go eligible vendor sets differ (%d vs %d)", len(header.Expected), len(eligible))
	}
	if chosen.ID == 0 || chosen.CompanyID != company {
		t.Fatal("actual selected contact missing from matrix")
	}
	desired := chosen.Roles
	desired.Production = !desired.Production
	desired.Availability = false
	saved, err := s.Update(ctx, a, campaign, models.CampaignContactChanges{Items: []models.CampaignContactChange{{ContactID: contact, Revision: chosen.Revision, Roles: desired}}})
	if err != nil || len(saved) != 1 || saved[0].Roles != desired {
		t.Fatal("real role command failed", err)
	}
	// Publish through the existing business service, then reject a stale matrix
	// form and retain its other three responsibilities and captured recipients.
	rfps := services.NewRFPService(postgres.NewRFPs(db))
	staff, err := rfps.Staff(ctx, a, campaign, company, "", 1)
	if err != nil {
		t.Fatal(err)
	}
	if err = rfps.Deadlines(ctx, a, campaign, models.RFPDeadlines{Revision: staff.Deadlines.Revision, VendorDue: time.Now().Add(48 * time.Hour).Format("2006-01-02 15:04:05"), ClientDue: time.Now().Add(72 * time.Hour).Format("2006-01-02 15:04:05")}); err != nil {
		t.Fatal(err)
	}
	requestRevision := int64(0)
	if staff.Request != nil {
		requestRevision = staff.Request.Revision
		if staff.Request.State == "submitted" || staff.Request.State == "declined" || staff.Request.State == "cancelled" {
			q, e := rfps.Transition(ctx, a, company, staff.Request.ID, models.RFPTransition{Revision: requestRevision, Action: "reopen", Reason: "Disposable contact verification"})
			if e != nil {
				t.Fatal(e)
			}
			requestRevision = q.Revision
		}
	}
	published, err := rfps.Create(ctx, a, campaign, company, models.RFPCreate{Revision: requestRevision, ContactIDs: []int64{contact}, Message: "Disposable contact verification"})
	if err != nil {
		t.Fatal("shared RFP publish failed", err)
	}
	if _, err = s.Update(ctx, a, campaign, models.CampaignContactChanges{Items: []models.CampaignContactChange{{ContactID: contact, Revision: saved[0].Revision, Roles: desired}}}); !errors.Is(err, services.ErrConflict) {
		t.Fatal("RFP publish did not protect stale matrix", err)
	}
	var revisionBefore, revisionAfter int64
	if err = db.QueryRow("SELECT revision FROM rfp.campaign_contacts WHERE campaign_id=$1 AND contact_id=$2", campaign, contact).Scan(&revisionBefore); err != nil {
		t.Fatal(err)
	}
	if _, err = rfps.Create(ctx, a, campaign, company, models.RFPCreate{Revision: published.Revision, ContactIDs: []int64{contact}, Message: "Same recipients in disposable test"}); err != nil {
		t.Fatal(err)
	}
	if err = db.QueryRow("SELECT revision FROM rfp.campaign_contacts WHERE campaign_id=$1 AND contact_id=$2", campaign, contact).Scan(&revisionAfter); err != nil || revisionBefore != revisionAfter {
		t.Fatal("unchanged RFP recipients caused false matrix conflict", err)
	}
	var recipientAudits int
	if err = db.QueryRow("SELECT count(*) FROM campaign.contact_audit WHERE campaign_id=$1 AND action='rfp_recipients_updated'", campaign).Scan(&recipientAudits); err != nil || recipientAudits != 1 {
		t.Fatal("RFP selection history missing or duplicated", err)
	}
	var production bool
	if err = db.QueryRow("SELECT production FROM rfp.campaign_contacts WHERE campaign_id=$1 AND contact_id=$2", campaign, contact).Scan(&production); err != nil || production != desired.Production {
		t.Fatal("RFP publication discarded other responsibilities", err)
	}
	var heldBefore int
	_ = db.QueryRow("SELECT count(*) FROM rfp.delivery_outbox").Scan(&heldBefore)
	create := models.CampaignContactCreate{CompanyID: company, FirstName: "Disposable", LastName: "Contacts verification", Email: chosen.Email, Roles: models.CampaignContactRoles{Availability: true, Production: true, Contracts: true, POP: true}, RequestKey: strings.Repeat("a", 32)}
	if _, err = s.Create(ctx, a, campaign, create); err == nil {
		t.Fatal("same-vendor duplicate did not require explicit choice")
	}
	create.AllowDuplicate = true
	native, err := s.Create(ctx, a, campaign, create)
	if err != nil || native.ID == contact {
		t.Fatal("native contact create merged legacy person", err)
	}
	replay, err := s.Create(ctx, a, campaign, create)
	if err != nil || replay.ID != native.ID {
		t.Fatal("native creation not idempotent", err)
	}
	create.CompanyID = 0
	create.NewCompanyName = "Disposable campaign contact vendor"
	create.RequestKey = strings.Repeat("b", 32)
	create.AllowDuplicate = false
	other, err := s.Create(ctx, a, campaign, create)
	if err != nil || other.CompanyID == company || other.ID == native.ID {
		t.Fatal("shared email merged vendors", err)
	}
	var users, memberships, heldAfter int
	if err = db.QueryRow("SELECT (SELECT count(*) FROM users),(SELECT count(*) FROM portal.memberships),(SELECT count(*) FROM rfp.delivery_outbox)").Scan(&users, &memberships, &heldAfter); err != nil || users != 1 || memberships != 0 || heldAfter != heldBefore {
		t.Fatal("business contact provisioned access or queued email", err)
	}
	var sourceProfiles int
	if err = db.QueryRow("SELECT count(*) FROM crm.contacts WHERE legacy_id IS NOT NULL").Scan(&sourceProfiles); err != nil || sourceProfiles != len(profiles) {
		t.Fatal("source contact profiles lost or merged", err)
	}
	report := map[string]any{"verified_at": time.Now().UTC(), "source_contacts": len(profiles), "checked_matrix_contacts": checked, "eligible_vendor_count": len(eligible), "eligibility_set_differences": 0, "campaign_role_differences": 0, "profile_and_vendor_default_differences": 0, "source_profile_count_preserved": true, "shared_rfp_revision_check": "passed", "same_vendor_duplicate_review": "passed", "cross_company_same_email": "separate records", "automatic_accounts_or_memberships": 0, "implicit_contact_creation_deliveries": 0}
	if path := os.Getenv("DOA_CONTACT_EVIDENCE_FILE"); path != "" {
		raw, _ := json.MarshalIndent(report, "", "  ")
		if err = os.WriteFile(path, raw, 0600); err != nil {
			t.Fatal(err)
		}
	}
	t.Logf("Matched independent MySQL eligibility for %d vendors and source roles/defaults for %d contacts; retained all %d source profiles.", len(eligible), checked, len(profiles))
}
