package migration_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"gohst/app/migration"
	"gohst/app/models"
	"gohst/app/repositories/postgres"
	"gohst/app/services"
	"net/mail"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// The harness seeds this database from actual immutable legacy rows, never from
// fabricated business records. Writes occur only in a disposable database.
func TestRealCRMCommands(t *testing.T) {
	dsn := os.Getenv("DOA_TEST_DATABASE_DSN")
	if dsn == "" || os.Getenv("DOA_REAL_CRM_FIXTURE") == "" {
		t.Skip("run scripts/verify_crm_real_data.py")
	}
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	var database string
	if err = db.QueryRowContext(ctx, "SELECT current_database()").Scan(&database); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(database, "doamanager_slice_test_") {
		t.Fatal("refusing non-disposable database")
	}
	id := func(key string) int64 {
		value, err := strconv.ParseInt(os.Getenv("DOA_REAL_"+key+"_ID"), 10, 64)
		if err != nil || value <= 0 {
			t.Fatalf("missing real sample %s", key)
		}
		return value
	}
	agencyID, vendorID, contactID, campaignID, unitID := id("AGENCY"), id("VENDOR"), id("CONTACT"), id("CAMPAIGN"), id("UNIT")
	actor := models.StaffProfile{Role: "admin"}
	if err = db.QueryRowContext(ctx, "SELECT id FROM users WHERE email='crm-verification@example.invalid'").Scan(&actor.ID); err != nil {
		t.Fatal(err)
	}
	directory := services.NewDirectoryService(postgres.NewDirectory(db))
	crm := services.NewCRMService(postgres.NewCRM(db))
	campaigns := services.NewCampaignService(postgres.NewCampaigns(db))
	beforeCompany, err := directory.Company(ctx, actor, agencyID)
	if err != nil {
		t.Fatal(err)
	}
	beforeContact, err := directory.Contact(ctx, actor, contactID)
	if err != nil {
		t.Fatal(err)
	}
	var beforeAuth string
	if err = db.QueryRowContext(ctx, "SELECT password_hash FROM users WHERE id=$1", actor.ID).Scan(&beforeAuth); err != nil {
		t.Fatal(err)
	}
	name := beforeCompany.Name + " [verification]"
	updated, err := crm.UpdateCompany(ctx, actor, agencyID, models.CompanyChanges{Revision: beforeCompany.Revision, Name: &name})
	if err != nil || updated.Name != name || updated.Revision != beforeCompany.Revision+1 {
		t.Fatal("real company update failed", err)
	}
	workspace, err := campaigns.Workspace(ctx, actor, campaignID, models.CampaignSectionQuery{})
	if err != nil || workspace.Campaign.AgencyName != name {
		t.Fatal("campaign still used stale imported company name", err)
	}
	if _, err = crm.UpdateCompany(ctx, actor, agencyID, models.CompanyChanges{Revision: beforeCompany.Revision, Name: &name}); !errors.Is(err, services.ErrConflict) {
		t.Fatal("stale edit accepted")
	}
	noChange, err := crm.UpdateCompany(ctx, actor, agencyID, models.CompanyChanges{Revision: updated.Revision, Name: &name})
	if err != nil || noChange.Revision != updated.Revision {
		t.Fatal("no-op changed revision", err)
	}
	invalid := "not an email"
	if _, err = crm.UpdateCompany(ctx, actor, agencyID, models.CompanyChanges{Revision: updated.Revision, Email: &invalid}); err == nil {
		t.Fatal("new invalid email accepted")
	}
	current, err := directory.Company(ctx, actor, agencyID)
	if err != nil || current.Revision != updated.Revision || current.Email != beforeCompany.Email {
		t.Fatal("validation leaked a partial update", err)
	}
	// Concurrent commands use the same real record/revision: exactly one wins.
	outcomes := make(chan error, 2)
	for _, value := range []string{beforeCompany.Phone + " #A", beforeCompany.Phone + " #B"} {
		go func(value string) {
			_, err := crm.UpdateCompany(ctx, actor, agencyID, models.CompanyChanges{Revision: current.Revision, Phone: &value})
			outcomes <- err
		}(value)
	}
	first, second := <-outcomes, <-outcomes
	if !((first == nil && errors.Is(second, services.ErrConflict)) || (second == nil && errors.Is(first, services.ErrConflict))) {
		t.Fatalf("lost update protection failed: %v %v", first, second)
	}
	current, err = directory.Company(ctx, actor, agencyID)
	if err != nil {
		t.Fatal(err)
	}
	history, err := crm.History(ctx, actor, "company", agencyID, 1)
	if err != nil || history.Total != 2 || history.Items[0].ActorID != actor.ID {
		t.Fatal("audit missing or no-op created an extra event", err)
	}
	// Canonical ownership survives reusing the same source snapshot.
	if _, err = db.ExecContext(ctx, "SELECT crm.seed_from_snapshot(snapshot_id) FROM legacy.current_snapshot"); err != nil {
		t.Fatal(err)
	}
	kept, err := directory.Company(ctx, actor, agencyID)
	if err != nil || kept.Name != name || kept.Revision != current.Revision {
		t.Fatal("source refresh overwrote an edit", err)
	}

	refreshed, err := migration.Import(ctx, db, realRefreshFixture(t, false, agencyID))
	if err != nil {
		t.Fatal("identical CRM source refresh failed", err)
	}
	stillOwned, err := directory.Company(ctx, actor, agencyID)
	if err != nil || stillOwned.Name != name || stillOwned.Revision != current.Revision {
		t.Fatal("new source snapshot overwrote local CRM edit", err)
	}
	if _, err = migration.Import(ctx, db, realRefreshFixture(t, true, agencyID)); err == nil || !strings.Contains(err.Error(), "CRM source drift") {
		t.Fatal("changed source CRM did not require reviewed merge", err)
	}
	var active int64
	if err = db.QueryRowContext(ctx, "SELECT snapshot_id FROM legacy.current_snapshot").Scan(&active); err != nil || active != refreshed.SnapshotID {
		t.Fatal("failed source merge changed active snapshot", err)
	}

	// Exercise new billing, normalized responsibilities and rich briefs using the
	// same real linked entities. No fabricated business records are inserted.
	billingCity := strings.TrimSpace(beforeCompany.BillingCity + " verification")
	parentBilling, err := crm.UpdateCompany(ctx, actor, agencyID, models.CompanyChanges{Revision: current.Revision, BillingCity: &billingCity})
	if err != nil || parentBilling.BillingCity != billingCity || parentBilling.City != beforeCompany.City {
		t.Fatal("billing edit leaked into primary address", err)
	}
	if _, err = crm.UpdateCompany(ctx, actor, agencyID, models.CompanyChanges{Revision: parentBilling.Revision, BillingCity: &beforeCompany.BillingCity}); err != nil {
		t.Fatal(err)
	}
	enabled := !beforeContact.Responsibilities.Billing
	roleContact, err := crm.UpdateContact(ctx, actor, contactID, models.ContactChanges{Revision: beforeContact.Revision, Billing: &enabled})
	if err != nil || roleContact.Responsibilities.Billing != enabled {
		t.Fatal("responsibility edit failed", err)
	}
	if _, err = crm.UpdateContact(ctx, actor, contactID, models.ContactChanges{Revision: roleContact.Revision, Billing: &beforeContact.Responsibilities.Billing}); err != nil {
		t.Fatal(err)
	}
	beforeContact, err = directory.Contact(ctx, actor, contactID)
	if err != nil {
		t.Fatal(err)
	}
	originalBrief, err := campaigns.Workspace(ctx, actor, campaignID, models.CampaignSectionQuery{})
	if err != nil {
		t.Fatal(err)
	}
	formatted := `<p><strong>Verified brief</strong></p><ul><li>Market one</li><li>Market two</li></ul><script>bad()</script>`
	brief, err := campaigns.UpdateBrief(ctx, actor, campaignID, models.CampaignBriefChanges{Revision: originalBrief.BriefRevision, Fields: map[string]string{"specialNotes": formatted}})
	if err != nil || !strings.Contains(brief.Brief["specialNotes"], "<strong>") || strings.Contains(brief.Brief["specialNotes"], "<script") {
		t.Fatal("rich brief roundtrip failed", err)
	}
	if _, err = campaigns.UpdateBrief(ctx, actor, campaignID, models.CampaignBriefChanges{Revision: originalBrief.BriefRevision, Fields: map[string]string{"specialNotes": "stale"}}); !errors.Is(err, services.ErrConflict) {
		t.Fatal("stale brief overwrite accepted")
	}
	briefNoop, err := campaigns.UpdateBrief(ctx, actor, campaignID, models.CampaignBriefChanges{Revision: brief.BriefRevision, Fields: map[string]string{"specialNotes": brief.Brief["specialNotes"]}})
	if err != nil || briefNoop.BriefRevision != brief.BriefRevision {
		t.Fatal("unchanged HTML rewritten", err)
	}
	if _, err = db.ExecContext(ctx, "SELECT campaign.seed_briefs(snapshot_id) FROM legacy.current_snapshot"); err != nil {
		t.Fatal(err)
	}
	keptBrief, err := campaigns.Workspace(ctx, actor, campaignID, models.CampaignSectionQuery{})
	if err != nil || keptBrief.Brief["specialNotes"] != brief.Brief["specialNotes"] {
		t.Fatal("brief edit overwritten by seed", err)
	}
	briefAudit, err := campaigns.BriefHistory(ctx, actor, campaignID, 1)
	if err != nil || briefAudit.Total != 1 || briefAudit.Items[0].ActorID != actor.ID {
		t.Fatal("brief audit missing", err)
	}

	if _, err = migration.Import(ctx, db, realRefreshFixture(t, false, agencyID)); err != nil {
		t.Fatal("compatible snapshot rejected edited brief", err)
	}
	driftFile := realRefreshFixture(t, false, agencyID)
	driftBytes, err := os.ReadFile(driftFile)
	if err != nil {
		t.Fatal(err)
	}
	driftLines := strings.Split(strings.TrimSpace(string(driftBytes)), "\n")
	for i, line := range driftLines {
		var record map[string]any
		if json.Unmarshal([]byte(line), &record) != nil || record["table"] != "proposal" {
			continue
		}
		record["data"].(map[string]any)["specialNotes"] = "Source brief drift verification"
		encoded, _ := json.Marshal(record)
		driftLines[i] = string(encoded)
		break
	}
	if err = os.WriteFile(driftFile, []byte(strings.Join(driftLines, "\n")+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = migration.Import(ctx, db, driftFile); err == nil || !strings.Contains(err.Error(), "Campaign brief source drift") {
		t.Fatal("source brief drift did not block activation", err)
	}
	stillBrief, err := campaigns.Workspace(ctx, actor, campaignID, models.CampaignSectionQuery{})
	if err != nil || stillBrief.Brief["specialNotes"] != brief.Brief["specialNotes"] {
		t.Fatal("source drift damaged canonical brief", err)
	}
	// Historical originals remain in source_content regardless of canonical edits.
	var sourceText sql.NullString
	if err = db.QueryRowContext(ctx, "SELECT source_content->>'specialNotes' FROM campaign.briefs WHERE campaign_id=$1", campaignID).Scan(&sourceText); err != nil || sourceText.String != originalBrief.Brief["specialNotes"] {
		t.Fatal("original HTML changed", err)
	}
	// Vendor name changes must agree in inventory and campaign-media queries too.
	vendor, err := directory.Company(ctx, actor, vendorID)
	if err != nil {
		t.Fatal(err)
	}
	vendorName := vendor.Name + " [vendor verification]"
	vendor, err = crm.UpdateCompany(ctx, actor, vendorID, models.CompanyChanges{Revision: vendor.Revision, Name: &vendorName})
	if err != nil {
		t.Fatal(err)
	}
	unit, err := directory.Unit(ctx, actor, unitID)
	if err != nil || unit.CompanyName != vendorName {
		t.Fatal("inventory used stale vendor name", err)
	}
	media, err := campaigns.Workspace(ctx, actor, campaignID, models.CampaignSectionQuery{Section: "media"})
	if err != nil || media.Media.Items[0].CompanyName != vendorName {
		t.Fatal("campaign media used stale vendor name", err)
	}
	// Editing delivery identity must never update staff credentials.
	email := "delivery-verification@example.invalid"
	phone := strings.TrimSpace(beforeContact.OfficePhone + " ext 17")
	var emailChange *string
	if parsed, parseErr := mail.ParseAddress(beforeContact.Email); parseErr == nil && parsed.Address == beforeContact.Email {
		emailChange = &email
	}
	contact, err := crm.UpdateContact(ctx, actor, contactID, models.ContactChanges{Revision: beforeContact.Revision, Email: emailChange, OfficePhone: &phone})
	if err != nil || (emailChange != nil && contact.Email != email) || contact.OfficePhone != phone {
		t.Fatal("real contact update failed", err)
	}
	deleted, err := crm.SetContactDeleted(ctx, actor, contactID, contact.Revision, true)
	if err != nil || !deleted.IsDeleted || deleted.DeletedAt == nil || deleted.Status != beforeContact.Status {
		t.Fatal("soft deletion changed business status or lost actual deletion time", err)
	}
	if _, err = crm.UpdateContact(ctx, actor, contactID, models.ContactChanges{Revision: deleted.Revision, Title: &phone}); !errors.Is(err, services.ErrDeleted) {
		t.Fatal("deleted contact remained editable")
	}
	restored, err := crm.SetContactDeleted(ctx, actor, contactID, deleted.Revision, false)
	if err != nil || restored.IsDeleted || restored.DeletedAt != nil || restored.Status != beforeContact.Status {
		t.Fatal("restore changed business status", err)
	}
	parent, err := directory.Company(ctx, actor, agencyID)
	if err != nil {
		t.Fatal(err)
	}
	parent, err = crm.SetCompanyDeleted(ctx, actor, agencyID, parent.Revision, true)
	if err != nil || parent.Status != beforeCompany.Status {
		t.Fatal(err)
	}
	unaffected, err := directory.Contact(ctx, actor, contactID)
	if err != nil || unaffected.IsDeleted {
		t.Fatal("company deletion cascaded to contact", err)
	}
	parent, err = crm.SetCompanyDeleted(ctx, actor, agencyID, parent.Revision, false)
	if err != nil {
		t.Fatal(err)
	}
	// Restore profile values so browser verification starts from the real values.
	parent, err = crm.UpdateCompany(ctx, actor, agencyID, models.CompanyChanges{Revision: parent.Revision, Name: &beforeCompany.Name, Phone: &beforeCompany.Phone})
	if err != nil {
		t.Fatal(err)
	}
	if vendorID != agencyID {
		originalVendor := unitOriginalVendorName(t, db, vendorID)
		_, err = crm.UpdateCompany(ctx, actor, vendorID, models.CompanyChanges{Revision: vendor.Revision, Name: &originalVendor})
		if err != nil {
			t.Fatal(err)
		}
	}
	var restoreEmail *string
	if emailChange != nil {
		restoreEmail = &beforeContact.Email
	}
	_, err = crm.UpdateContact(ctx, actor, contactID, models.ContactChanges{Revision: restored.Revision, Email: restoreEmail, OfficePhone: &beforeContact.OfficePhone})
	if err != nil {
		t.Fatal(err)
	}
	var afterAuth string
	if err = db.QueryRowContext(ctx, "SELECT password_hash FROM users WHERE id=$1", actor.ID).Scan(&afterAuth); err != nil || afterAuth != beforeAuth {
		t.Fatal("contact command altered authentication credentials", err)
	}
	vendorActor := models.StaffProfile{ID: actor.ID, Role: "vendor"}
	if _, err = crm.UpdateCompany(ctx, vendorActor, agencyID, models.CompanyChanges{Revision: parent.Revision, Name: &name}); !errors.Is(err, services.ErrForbidden) {
		t.Fatal("vendor wrote private CRM data")
	}
	// Audit snapshots are explicit profile DTOs, without raw source credentials.
	audit, err := crm.History(ctx, actor, "contact", contactID, 1)
	if err != nil {
		t.Fatal(err)
	}
	encoded, _ := json.Marshal(audit)
	if strings.Contains(string(encoded), "password_hash") || strings.Contains(string(encoded), "privateKey") {
		t.Fatal("audit leaked a source credential")
	}
}
func unitOriginalVendorName(t *testing.T, db *sql.DB, id int64) string {
	t.Helper()
	var value string
	if err := db.QueryRow("SELECT r.data->>'companyName' FROM legacy.records r JOIN crm.seed_state s ON s.snapshot_id=r.snapshot_id WHERE r.source_table='company' AND r.source_id=$1", id).Scan(&value); err != nil {
		t.Fatal(err)
	}
	return value
}

func realRefreshFixture(t *testing.T, drift bool, companyID int64) string {
	t.Helper()
	raw, err := os.ReadFile(os.Getenv("DOA_REAL_CRM_FIXTURE"))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	var header migration.Header
	if err = json.Unmarshal([]byte(lines[0]), &header); err != nil {
		t.Fatal(err)
	}
	header.CapturedAt = time.Now().UTC()
	encoded, err := json.Marshal(header)
	if err != nil {
		t.Fatal(err)
	}
	lines[0] = string(encoded)
	if drift {
		for i, line := range lines {
			var record struct {
				Kind  string                     `json:"kind"`
				Table string                     `json:"table"`
				Data  map[string]json.RawMessage `json:"data"`
			}
			if json.Unmarshal([]byte(line), &record) != nil || record.Kind != "row" || record.Table != "company" {
				continue
			}
			var id int64
			_ = json.Unmarshal(record.Data["id"], &id)
			if id == companyID {
				value, _ := json.Marshal("Source drift verification")
				record.Data["companyName"] = value
				encoded, _ := json.Marshal(record)
				lines[i] = string(encoded)
				break
			}
		}
	}
	file := filepath.Join(t.TempDir(), "real-refresh.ndjson")
	if err = os.WriteFile(file, []byte(strings.Join(lines, "\n")+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	return file
}
