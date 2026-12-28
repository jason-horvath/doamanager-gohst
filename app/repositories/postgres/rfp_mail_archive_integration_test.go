package postgres

import (
	"compress/gzip"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"gohst/app/integrationconfig"
	"gohst/app/integrations/confirmationsmtp"
	"gohst/app/mailarchive"
	"gohst/app/maildelivery"
	"gohst/app/models"
	"gohst/app/proposalmail"
	"gohst/app/services"
	"gohst/app/testsupport/smtpfixture"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func archiveFixture(t *testing.T, path string, corrupt bool) {
	t.Helper()
	rows := map[string][]map[string]any{}
	rows["contacts"] = []map[string]any{{"id": 10, "firstname": "Archived", "lastname": "Recipient", "email": "old@example.invalid", "companyId": 1}}
	rows["users"] = []map[string]any{{"user_id": 42, "firstname": "Original", "lastname": "Coordinator"}}
	rows["company"] = []map[string]any{{"id": 1, "companyName": "Captured Vendor"}}
	rows["lu_emailtype"] = []map[string]any{{"id": 19, "content": "Hold request", "rowStatus": 1}}
	rows["mass_email_queue"] = []map[string]any{{"id": 7, "subject": "Original batch", "message": "Archived batch", "rowStatus": 0}}
	rows["documentlookup"] = []map[string]any{{"id": 1, "documentForTable": 4, "documentForId": 100, "documentId": 8, "rowStatus": 0}}
	rows["document"] = []map[string]any{{"id": 8, "originalFileName": "Original specification.pdf", "document": "private/original-spec.pdf", "rowStatus": 0}}
	for i := int64(100); i < 701; i++ {
		company := int64(1)
		campaign := int64(1)
		if i == 700 {
			campaign = 2
		}
		row := map[string]any{"id": i, "proposalId": campaign, "contactId": 10, "companyId": company, "emailTypeId": 19, "parentId": 99, "massMessageId": 7, "userId": 42, "employeeId": 0, "fromId": 42, "to": "old@example.invalid", "fromName": "Original sender", "fromEmail": "sender@example.invalid", "cc": "coordinator@example.invalid", "subject": fmt.Sprintf("=1+1 archived message %d", i), "message": "<h1>Archived vendor email</h1><script>parent.window.ARCHIVE_EXECUTED=true</script><img src=\"https://tracker.example.invalid/open\"><p>Original source payload</p>", "datetimeQueued": "2026-01-02 12:00:00", "datetimeDesired": "2026-01-02 13:00:00", "datetimeSent": "0000-00-00 00:00:00", "datetimeOpen": "0000-00-00 00:00:00", "failedAttempts": i % 6, "rowStatus": 1, "permanentFail": 0, "attachments": "unresolved-original-field", "useTemplate": 1, "originalData": "Source audit narrative preserved verbatim"}
		switch i % 4 {
		case 0:
			row["rowStatus"] = 0
		case 1:
			row["datetimeSent"] = "2026-01-02 14:00:00"
			row["datetimeOpen"] = "2026-01-02 15:00:00"
		case 2:
			row["permanentFail"] = 1
		}
		if i == 101 {
			row["datetimeQueued"] = "2026-01-02 12:00:00.000000"
			row["datetimeSent"] = "2026-01-02 14:00:00.123456"
		}
		rows["email_queue"] = append(rows["email_queue"], row)
	}
	f, e := os.Create(path)
	if e != nil {
		t.Fatal(e)
	}
	defer f.Close()
	g := gzip.NewWriter(f)
	defer g.Close()
	write := func(v any) { raw, _ := json.Marshal(v); g.Write(append(raw, '\n')) }
	write(map[string]any{"kind": "header", "source": "doa_manager_mail_archive", "version": 1, "captured_at": "2026-12-15T12:00:00Z"})
	hash := sha256.New()
	counts := map[string]int64{}
	for _, table := range mailarchive.Tables {
		for _, data := range rows[table] {
			raw, _ := json.Marshal(map[string]any{"kind": "row", "table": table, "data": data})
			raw = append(raw, '\n')
			hash.Write(raw)
			g.Write(raw)
			counts[table]++
		}
		write(map[string]any{"kind": "table_end", "table": table, "count": counts[table]})
	}
	digest := hex.EncodeToString(hash.Sum(nil))
	if corrupt {
		digest = strings.Repeat("0", 64)
	}
	write(map[string]any{"kind": "complete", "sha256": digest, "counts": counts})
}
func TestRFPMailArchive(t *testing.T) {
	if os.Getenv("DOA_CONFIRMATIONS_TEST_DSN") == "" {
		t.Skip("Run scripts/verify_rfp_mail_archive.py")
	}
	TestProposalMailQueue(t)
	db, e := sql.Open("postgres", os.Getenv("DOA_CONFIRMATIONS_TEST_DSN"))
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	db.SetMaxOpenConns(8)
	ctx := context.Background()
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	exec := func(q string, args ...any) { t.Helper(); _, e := db.Exec(q, args...); must(e) }
	var database string
	must(db.QueryRow(`SELECT current_database()`).Scan(&database))
	if !strings.HasPrefix(database, "doamanager_slice_test_") {
		t.Fatal("Disposable database required")
	}
	staff := models.StaffProfile{Role: "admin", FirstName: "Staff", LastName: "Tester"}
	must(db.QueryRow(`SELECT id,auth_version FROM users WHERE email='holds-staff@example.invalid'`).Scan(&staff.ID, &staff.AuthVersion))
	vault, e := integrationconfig.LoadVault(base64.StdEncoding.EncodeToString(make([]byte, 32)), "", false)
	must(e)
	settings := services.NewIntegrationSettingsService(NewIntegrationSettings(db), vault, map[string]string{}, true)
	relay, e := smtpfixture.New(nil)
	must(e)
	defer relay.Close()
	cfg, e := settings.Page(ctx, staff)
	must(e)
	_, e = settings.Save(ctx, staff, integrationconfig.Command{RequestKey: "rfp-archive-fixture-relay", Revision: cfg.Revision, Values: map[string]string{"mail_port": relay.Port()}})
	must(e)
	delivery := services.NewMailDeliveryService(NewMailDelivery(db), &confirmationsmtp.Client{Settings: settings, Development: true, AppURL: "https://vendor.example.invalid"})
	rfps := services.NewRFPService(NewRFPs(db))
	queue := services.NewProposalMailService(NewProposalMail(db))
	exec(`INSERT INTO readmodel.campaign_markets(snapshot_id,id,campaign_id,market_id,sort_order,agency_contract_number)VALUES(1,1,1,1,1,'')ON CONFLICT DO NOTHING`)
	publish := func() int64 {
		t.Helper()
		var rev int64
		must(db.QueryRow(`SELECT revision FROM rfp.requests WHERE campaign_id=1 AND company_id=1`).Scan(&rev))
		q, e := rfps.Create(ctx, staff, 1, 1, models.RFPCreate{Revision: rev, ContactIDs: []int64{10}, Subject: "Custom vendor RFP", Message: "Please quote current campaign availability: {PORTAL_LINK}"})
		must(e)
		var id int64
		must(db.QueryRow(`SELECT id FROM mail_queue.envelopes WHERE origin='rfp'AND request_id=$1 AND request_revision=$2`, q.ID, q.Revision).Scan(&id))
		return id
	}
	page := func(id int64) maildelivery.Notice {
		t.Helper()
		p, e := delivery.Page(ctx, staff, 1, maildelivery.Query{}, id, 1)
		must(e)
		return *p.Detail
	}
	serial := 0
	command := func(id int64, action string, budget int) maildelivery.Command {
		t.Helper()
		n := page(id)
		serial++
		return maildelivery.Command{Action: action, Preview: true, RequestKey: fmt.Sprintf("rfp-mail-fixture-command-%d", serial), Reason: "Review RFP recipients and frozen vendor brief", Acknowledged: true, RetryLimit: budget, Targets: []maildelivery.Target{{ID: id, Revision: n.Revision, Proof: n.Proof}}}
	}
	save := func(cmd maildelivery.Command) {
		t.Helper()
		out, e := delivery.Command(ctx, staff, 1, cmd)
		must(e)
		cmd.Preview = false
		cmd.ReviewToken = out.Review.Token
		_, e = delivery.Command(ctx, staff, 1, cmd)
		must(e)
	}
	id := publish()
	n := page(id)
	if n.Kind != "rfp" || n.Origin != "rfp" || len(n.Diagnostics) > 0 {
		t.Fatal("RFP publication not eligible", n.Diagnostics)
	}
	save(command(id, "send", 1))
	exact, e := delivery.Message(ctx, staff, 1, id)
	must(e)
	if exact.Subject != "Custom vendor RFP" || strings.Contains(exact.Text, "{PORTAL_LINK}") || !strings.Contains(exact.HTML, "Request for proposal") || strings.Contains(string(exact.MIME), "DO-NOT-LEAK") || !strings.Contains(exact.Text, "/portal/companies/1/rfps/") {
		t.Fatal("RFP content/portal binding invalid")
	}
	// Previous scheduled confirmation fixture has old configuration but is not due.
	relay.Mode("reject_after_body")
	must(delivery.ProcessOne(ctx))
	if page(id).State != "scheduled" {
		t.Fatal("RFP did not reuse safe retry engine", page(id).State)
	}
	exec(`UPDATE confirmation.deliveries SET available_at=clock_timestamp()-interval '1 second',revision=revision+1 WHERE notice_id=$1`, id)
	relay.Mode("accept")
	must(delivery.ProcessOne(ctx))
	if page(id).State != "accepted" || page(id).Content.Digest != exact.Digest {
		t.Fatal("RFP exact retry failed")
	}
	id = publish()
	save(command(id, "send", 5))
	relay.Mode("drop")
	must(delivery.ProcessOne(ctx))
	if page(id).State != "uncertain" {
		t.Fatal("RFP uncertainty not isolated")
	}
	before := len(relay.Messages())
	must(delivery.ProcessOne(ctx))
	if len(relay.Messages()) != before {
		t.Fatal("RFP uncertain automatically resent")
	}
	// Publishing a replacement atomically cancels obsolete work; approved old bytes cannot be changed.
	old := publish()
	save(command(old, "send", 0))
	fresh := publish()
	if page(old).State != "cancelled" || page(fresh).State != "prepared" {
		t.Fatal("RFP supersession did not cancel old work")
	}
	save(command(fresh, "send", 0))
	exec(`UPDATE crm.contacts SET email='drift@example.invalid'WHERE id=10`)
	must(delivery.ProcessOne(ctx))
	exec(`UPDATE crm.contacts SET email='holds-vendor-0@example.invalid'WHERE id=10`)
	if page(fresh).State != "blocked" {
		t.Fatal("RFP contact drift escaped preflight")
	}
	// Coordinate-independent campaign brief changes invalidate an approval without altering retained bytes.
	id = publish()
	save(command(id, "send", 0))
	exec(`UPDATE campaign.briefs SET content=content||'{"rfpSpecifics":"Changed details"}'::jsonb WHERE campaign_id=1`)
	must(delivery.ProcessOne(ctx))
	if page(id).State != "blocked" {
		t.Fatal("Changed RFP brief was sent")
	}
	// Archive checksum failures never publish partial history. A failed batch resumes from its committed checkpoint.
	file := filepath.Join(t.TempDir(), "archive.ndjson.gz")
	archiveFixture(t, file, false)
	bad := filepath.Join(t.TempDir(), "corrupt.ndjson.gz")
	archiveFixture(t, bad, true)
	if _, e = mailarchive.Import(ctx, db, bad, staff.ID); e == nil {
		t.Fatal("Corrupt archive imported")
	}
	exec(`CREATE FUNCTION mail_archive.fail_fixture()RETURNS trigger LANGUAGE plpgsql AS $$BEGIN IF NEW.processed>500 THEN RAISE EXCEPTION 'Injected second archive batch failure';END IF;RETURN NEW;END$$;CREATE TRIGGER fail_fixture BEFORE UPDATE ON mail_archive.snapshots FOR EACH ROW EXECUTE FUNCTION mail_archive.fail_fixture()`)
	if _, e = mailarchive.Import(ctx, db, file, staff.ID); e == nil {
		t.Fatal("Archive batch failure ignored")
	}
	p, e := queue.Page(ctx, staff, 1, proposalmail.Query{Source: "legacy"}, false)
	must(e)
	if p.HistoricalImported || p.Filtered != 0 {
		t.Fatal("Partial archive exposed")
	}
	exec(`DROP TRIGGER fail_fixture ON mail_archive.snapshots;DROP FUNCTION mail_archive.fail_fixture()`)
	imported, e := mailarchive.Import(ctx, db, file, staff.ID)
	must(e)
	if !imported.Complete || !imported.Resumed || imported.Messages != 601 {
		t.Fatal("Resumable archive failed", imported)
	}
	again, e := mailarchive.Import(ctx, db, file, staff.ID)
	must(e)
	if again.Snapshot != imported.Snapshot {
		t.Fatal("Archive repeated import duplicated evidence")
	}
	p, e = queue.Page(ctx, staff, 1, proposalmail.Query{Source: "legacy"}, false)
	must(e)
	if p.Filtered != 600 || len(p.Rows) != 50 || !p.HistoricalImported {
		t.Fatal("Archive metadata pagination incomplete", p.Filtered)
	}
	original, e := queue.Archive(ctx, staff, 1, 100)
	must(e)
	if len(original.Attachments) != 1 || original.Attachments[0].DocumentStatus != "0" || !strings.Contains(string(original.Original), "0000-00-00") || !strings.Contains(string(original.Original), "Source audit narrative") {
		t.Fatal("Original flags/history/attachments lost")
	}
	if _, e = queue.Archive(ctx, staff, 1, 700); !errors.Is(e, services.ErrNotFound) {
		t.Fatal("Foreign proposal archive leak", e)
	}
	if _, e = db.Exec(`UPDATE mail_archive.messages SET subject='changed'`); e == nil {
		t.Fatal("Archive metadata mutable")
	}
	if _, e = db.Exec(`DELETE FROM mail_archive.contents`); e == nil {
		t.Fatal("Archive content deletable")
	}

	// A reviewed projection repair changes only derived metadata and records before/after counts.
	tx, e := db.BeginTx(ctx, nil)
	must(e)
	_, e = tx.Exec(`SELECT set_config('mail_archive.projection','fractional_dates_v2',true)`)
	must(e)
	_, e = tx.Exec(`UPDATE mail_archive.messages SET state='legacy_pending',sent_at=NULL,queued_at=NULL WHERE snapshot_id=$1 AND id=101`, imported.Snapshot)
	must(e)
	must(tx.Commit())
	repaired, e := mailarchive.ReprojectDates(ctx, db, file)
	must(e)
	if !repaired.Complete {
		t.Fatal("Derived-date repair incomplete")
	}
	var sent bool
	must(db.QueryRow(`SELECT sent_at IS NOT NULL AND queued_at IS NOT NULL AND state='legacy_sent'FROM mail_archive.messages WHERE snapshot_id=$1 AND id=101`, imported.Snapshot).Scan(&sent))
	if !sent {
		t.Fatal("Fractional source timestamps lost")
	}
	repeated, e := mailarchive.ReprojectDates(ctx, db, file)
	must(e)
	if !repeated.Resumed {
		t.Fatal("Projection repair not idempotent")
	}
	if _, e = db.Exec(`UPDATE mail_archive.snapshots SET metadata='{}'WHERE id=$1`, imported.Snapshot); e == nil {
		t.Fatal("Completed source provenance mutable")
	}
	// A valid browser RFP stays prepared. Opening its detail must not dispatch it.
	relay.Mode("accept")
	browserRFP := publish()
	p, e = queue.Page(ctx, staff, 1, proposalmail.Query{Source: "rfp"}, false)
	must(e)
	found := false
	for _, row := range p.Rows {
		if row.DeliveryID != nil && *row.DeliveryID == browserRFP {
			found = row.Supported
		}
	}
	if !found {
		t.Fatal("RFP absent from shared proposal queue")
	}
	report := map[string]any{"browser_rfp": browserRFP, "browser_archive": 100, "archive_snapshot": imported.Snapshot, "archived_messages": 601, "campaign_archive_messages": 600, "archive_checksum_rejected": true, "batch_failure_hidden_resume_idempotent": true, "deleted_and_zero_dates_preserved": true, "source_attachment_descriptors_retained": true, "archive_immutable": true, "archive_proposal_boundary": true, "rfp_same_retry_engine_exact_bytes": true, "rfp_uncertain_not_retried": true, "rfp_supersession_cancels": true, "rfp_contact_and_brief_drift_blocked": true, "rfp_vendor_content_no_internal_pricing": true}
	if path := os.Getenv("DOA_RFP_MAIL_EVIDENCE"); path != "" {
		raw, _ := json.MarshalIndent(report, "", "  ")
		must(os.WriteFile(path, append(raw, '\n'), 0600))
	}
}
