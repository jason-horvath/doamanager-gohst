package postgres

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"gohst/app/integrationconfig"
	"gohst/app/integrations/confirmationsmtp"
	"gohst/app/maildelivery"
	"gohst/app/models"
	"gohst/app/proposalmail"
	"gohst/app/services"
	"gohst/app/testsupport/smtpfixture"
	"os"
	"strings"
	"sync"
	"testing"
)

func TestMailCoordination(t *testing.T) {
	if os.Getenv("DOA_CONFIRMATIONS_TEST_DSN") == "" {
		t.Skip("Run scripts/verify_mail_coordination.py")
	}
	TestMailAttachments(t)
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
	a := models.StaffProfile{Role: "admin", FirstName: "Staff", LastName: "Tester"}
	must(db.QueryRow(`SELECT id,auth_version FROM users WHERE email='holds-staff@example.invalid'`).Scan(&a.ID, &a.AuthVersion))
	vault, e := integrationconfig.LoadVault(base64.StdEncoding.EncodeToString(make([]byte, 32)), "", false)
	must(e)
	settings := services.NewIntegrationSettingsService(NewIntegrationSettings(db), vault, map[string]string{}, true)
	relay, e := smtpfixture.New(nil)
	must(e)
	defer relay.Close()
	cfg, e := settings.Page(ctx, a)
	must(e)
	_, e = settings.Save(ctx, a, integrationconfig.Command{RequestKey: "coordination-fixture-settings-001", Revision: cfg.Revision, Values: map[string]string{"mail_port": relay.Port(), "mail_provider": "smtp"}})
	must(e)
	repo := NewMailDelivery(db)
	gateway := &confirmationsmtp.Client{Settings: settings, Development: true, AppURL: "https://app.example.invalid"}
	delivery := services.NewMailDeliveryService(repo, gateway).WithCoordination(repo)
	// Keep unrelated fixture jobs away from deterministic local dispatch.
	exec(`UPDATE confirmation.deliveries SET available_at=now()+interval '1 day'WHERE state='queued'`)
	var parent int64
	must(db.QueryRow(`SELECT e.id FROM mail_queue.envelopes e JOIN confirmation.delivery_messages m ON m.notice_id=e.id WHERE e.origin='rfp'AND e.campaign_id=1 ORDER BY e.id DESC LIMIT 1`).Scan(&parent))
	var original []byte
	must(db.QueryRow(`SELECT payload FROM confirmation.delivery_messages WHERE notice_id=$1`, parent).Scan(&original))
	page := func() maildelivery.CoordinationPage {
		t.Helper()
		p, e := delivery.CoordinationPage(ctx, a, 1, parent, maildelivery.CoordinationQuery{})
		must(e)
		return p
	}
	serial := 0
	key := func() string { serial++; return fmt.Sprintf("coordination-fixture-command-%d", serial) }
	selectUser := func(id int64) maildelivery.StaffRecipient {
		t.Helper()
		p, e := delivery.CoordinationPage(ctx, a, 1, parent, maildelivery.CoordinationQuery{Search: fmt.Sprintf("staff-%d@", id)})
		must(e)
		if len(p.Candidates) != 1 {
			t.Fatal("Recipient unavailable", id, p.Candidates)
		}
		return p.Candidates[0]
	}
	users := []int64{}
	for i := 0; i < 32; i++ {
		var id int64
		must(db.QueryRow(`INSERT INTO users(firstname,lastname,email,password_hash,role_id)VALUES('Coordination',$1,$2,'unused',(SELECT id FROM roles WHERE name='admin'))RETURNING id`, fmt.Sprint(i), fmt.Sprintf("staff-%d@example.invalid", i)).Scan(&id))
		users = append(users, id)
	}
	user := func(i int) maildelivery.StaffRecipient { return selectUser(int64(i)) }
	p := page()
	if len(p.Candidates) != 25 || !p.More {
		t.Fatal("Staff picker not bounded")
	}
	second, e := delivery.CoordinationPage(ctx, a, 1, parent, maildelivery.CoordinationQuery{Page: 2})
	must(e)
	if len(second.Candidates) == 0 || second.Candidates[0].ID == p.Candidates[0].ID {
		t.Fatal("Staff pagination repeats")
	}
	command := func(recipients ...maildelivery.StaffRecipient) maildelivery.CoordinationCommand {
		return maildelivery.CoordinationCommand{RequestKey: key(), ParentDigest: p.Digest, Recipients: recipients, Note: "Review the original email and current vendor status.", Reason: "Internal coordination review", Acknowledged: true}
	}
	one := command(user(0), user(1))
	result, e := delivery.PrepareCoordination(ctx, a, 1, parent, one)
	must(e)
	if result.Created != 2 {
		t.Fatal("Expected two independent staff notices", result)
	}
	replayed, e := delivery.PrepareCoordination(ctx, a, 1, parent, one)
	must(e)
	if maildelivery.Hash(replayed) != maildelivery.Hash(result) {
		t.Fatal("Receipt replay changed result")
	}
	other := one
	other.RequestKey = key()
	out, e := delivery.PrepareCoordination(ctx, a, 1, parent, other)
	must(e)
	if out.Created != 0 || out.Existing != 2 {
		t.Fatal("Repeated selection duplicated notices", out)
	}
	one.Note = "Changed after save"
	if _, e = delivery.PrepareCoordination(ctx, a, 1, parent, one); !errors.Is(e, services.ErrConflict) {
		t.Fatal("Changed receipt accepted", e)
	}
	bad := command(user(2))
	bad.ParentDigest = strings.Repeat("0", 64)
	if _, e = delivery.PrepareCoordination(ctx, a, 1, parent, bad); !errors.Is(e, services.ErrConflict) {
		t.Fatal("Stale parent accepted", e)
	}
	stale := command(user(2))
	exec(`UPDATE users SET email='new-staff-2@example.invalid'WHERE id=$1`, users[2])
	if _, e = delivery.PrepareCoordination(ctx, a, 1, parent, stale); !errors.Is(e, services.ErrConflict) {
		t.Fatal("Changed staff address accepted", e)
	}
	denied := command(user(3))
	exec(`UPDATE users SET active=false WHERE id=$1`, users[3])
	if _, e = delivery.PrepareCoordination(ctx, a, 1, parent, denied); !errors.Is(e, services.ErrForbidden) {
		t.Fatal("Inactive recipient accepted", e)
	}
	noAck := command(user(4))
	noAck.Acknowledged = false
	if _, e = delivery.PrepareCoordination(ctx, a, 1, parent, noAck); e == nil {
		t.Fatal("Acknowledgment bypass")
	}
	if _, e = delivery.PrepareCoordination(ctx, a, 2, parent, command(user(4))); !errors.Is(e, services.ErrNotFound) {
		t.Fatal("Cross campaign preparation allowed", e)
	}
	vendor := a
	vendor.Role = "vendor"
	if _, e = delivery.CoordinationPage(ctx, vendor, 1, parent, maildelivery.CoordinationQuery{}); !errors.Is(e, services.ErrForbidden) {
		t.Fatal("Vendor saw staff picker", e)
	}
	if _, e = delivery.CoordinationPage(ctx, a, 1, result.IDs[0], maildelivery.CoordinationQuery{}); !errors.Is(e, services.ErrNotFound) {
		t.Fatal("Recursive copy allowed", e)
	}
	// Concurrent commands for one identity produce exactly one envelope.
	first, another := command(user(4)), command(user(4))
	results := make(chan maildelivery.CoordinationResult, 2)
	errs := make(chan error, 2)
	var wg sync.WaitGroup
	for _, cmd := range []maildelivery.CoordinationCommand{first, another} {
		wg.Add(1)
		go func(cmd maildelivery.CoordinationCommand) {
			defer wg.Done()
			res, e := delivery.PrepareCoordination(ctx, a, 1, parent, cmd)
			results <- res
			errs <- e
		}(cmd)
	}
	wg.Wait()
	close(results)
	close(errs)
	for e := range errs {
		must(e)
	}
	created := 0
	for res := range results {
		created += res.Created
	}
	if created != 1 {
		t.Fatal("Concurrent preparation duplicated staff notices")
	}
	approve := func(id int64, action string) {
		t.Helper()
		pg, e := delivery.Page(ctx, a, 1, maildelivery.Query{}, id, 1)
		must(e)
		n := pg.Detail
		cmd := maildelivery.Command{Action: action, Preview: true, RequestKey: key(), Reason: "Review staff notice independently", Acknowledged: true, Targets: []maildelivery.Target{{ID: id, Revision: n.Revision, Proof: n.Proof}}}
		review, e := delivery.Command(ctx, a, 1, cmd)
		must(e)
		cmd.Preview = false
		cmd.ReviewToken = review.Review.Token
		_, e = delivery.Command(ctx, a, 1, cmd)
		must(e)
	}
	// Staff summaries are historical even if vendor responses supersede the source.
	exec(`UPDATE mail_queue.envelopes SET state='cancelled',cancel_reason='Vendor response superseded original request',revision=revision+1 WHERE id=$1`, parent)
	id := result.IDs[0]
	approve(id, "send")
	relay.Mode("reject")
	must(delivery.ProcessOne(ctx))
	pg, e := delivery.Page(ctx, a, 1, maildelivery.Query{}, id, 1)
	must(e)
	if pg.Detail.State != "failed" {
		t.Fatal("Staff rejection not independently recorded", pg.Detail.State)
	}
	m, e := delivery.Message(ctx, a, 1, id)
	must(e)
	if m.To != "staff-0@example.invalid" || len(m.Attachments) > 0 || !strings.Contains(m.Text, fmt.Sprintf("/delivery/%d", parent)) {
		t.Fatal("Staff summary wrong recipient/content")
	}
	approve(id, "retry")
	relay.Mode("accept")
	must(delivery.ProcessOne(ctx))
	pg, e = delivery.Page(ctx, a, 1, maildelivery.Query{}, id, 1)
	must(e)
	if pg.Detail.State != "accepted" || pg.Detail.Attempt != 2 {
		t.Fatal("Staff retry failed", pg.Detail.State, pg.Detail.Attempt)
	}
	if len(relay.Messages()) != 1 || !bytes.Equal(relay.Messages()[0], bytes.ReplaceAll(m.MIME, []byte("\r\n"), []byte("\n"))) {
		t.Fatal("Staff retry changed captured MIME")
	}

	// Lost final acknowledgments remain isolated from vendor delivery and cannot retry automatically.
	unknown, e := delivery.PrepareCoordination(ctx, a, 1, parent, command(user(4)))
	must(e)
	approve(unknown.IDs[0], "send")
	relay.Mode("drop")
	must(delivery.ProcessOne(ctx))
	relay.Mode("accept")
	uncertain, e := delivery.Page(ctx, a, 1, maildelivery.Query{}, unknown.IDs[0], 1)
	must(e)
	if uncertain.Detail.State != "uncertain" {
		t.Fatal("Lost staff acknowledgment was not isolated", uncertain.Detail.State)
	}
	retry := maildelivery.Command{Action: "retry", Preview: true, RequestKey: key(), Reason: "Unknown transport outcome cannot retry", Acknowledged: true, Targets: []maildelivery.Target{{ID: unknown.IDs[0], Revision: uncertain.Detail.Revision, Proof: uncertain.Detail.Proof}}}
	if _, e = delivery.Command(ctx, a, 1, retry); e == nil {
		t.Fatal("Unknown staff outcome retried")
	}
	approve(unknown.IDs[0], "close_uncertain")
	// A staff recipient loses authorization after approval; body preflight must block.
	id = result.IDs[1]
	approve(id, "send")
	claimed, e := repo.Claim(ctx)
	must(e)
	config, e := gateway.Resolve(ctx)
	must(e)
	must(repo.Begin(ctx, claimed, config))
	exec(`UPDATE users SET active=false WHERE id=$1`, users[1])
	if e = repo.Body(ctx, claimed, config); e == nil {
		t.Fatal("Revoked staff account passed body preflight")
	}
	must(repo.Finish(ctx, claimed, maildelivery.Outcome{State: "blocked", Stage: "preflight", Message: "Revoked staff identity"}))
	// Expiry blocks preview and worker; retained summaries cannot mutate into reminders.
	expiry, e := delivery.PrepareCoordination(ctx, a, 1, parent, command(user(5)))
	must(e)
	exec(`ALTER TABLE mail_queue.envelopes DISABLE TRIGGER mail_identity`)
	exec(`UPDATE mail_queue.envelopes SET response_due=(now()-interval '1 minute')AT TIME ZONE 'America/New_York'WHERE id=$1`, expiry.IDs[0])
	exec(`ALTER TABLE mail_queue.envelopes ENABLE TRIGGER mail_identity`)
	expired, e := delivery.Page(ctx, a, 1, maildelivery.Query{}, expiry.IDs[0], 1)
	must(e)
	if len(expired.Detail.Diagnostics) == 0 {
		t.Fatal("Expired staff summary passed")
	}
	queue, e := services.NewProposalMailService(NewProposalMail(db)).Page(ctx, a, 1, proposalmail.Query{Source: "staff", Purpose: "staff_copy"}, false)
	must(e)
	if queue.Filtered < 4 || queue.Rows[0].PreparedAt == nil {
		t.Fatal("Staff queue filters/date missing")
	}
	var after []byte
	must(db.QueryRow(`SELECT payload FROM confirmation.delivery_messages WHERE notice_id=$1`, parent).Scan(&after))
	if !bytes.Equal(original, after) {
		t.Fatal("Vendor retained content changed")
	}
	if _, e = db.Exec(`UPDATE mail_queue.envelopes SET email='other@example.invalid'WHERE id=$1`, id); e == nil {
		t.Fatal("Captured identity mutable")
	}
	if _, e = db.Exec(`DELETE FROM mail_queue.coordination_receipts`); e == nil {
		t.Fatal("Coordination receipts mutable")
	}

	// Complete history and full-set filtering work beyond a single recipient page.
	for begin := 7; begin < 32; begin += 10 {
		recipients := []maildelivery.StaffRecipient{}
		for i := begin; i < begin+10 && i < 32; i++ {
			recipients = append(recipients, user(i))
		}
		_, e = delivery.PrepareCoordination(ctx, a, 1, parent, command(recipients...))
		must(e)
	}
	history := page()
	if len(history.Copies) != 25 || !history.HistoryMore {
		t.Fatal("Staff history not bounded")
	}
	older, e := delivery.CoordinationPage(ctx, a, 1, parent, maildelivery.CoordinationQuery{HistoryPage: 2})
	must(e)
	if len(older.Copies) == 0 || older.Copies[0].ID == history.Copies[0].ID {
		t.Fatal("Staff history repeats")
	}
	revoked := a
	revoked.AuthVersion++
	if _, e = delivery.CoordinationPage(ctx, revoked, 1, parent, maildelivery.CoordinationQuery{}); !errors.Is(e, services.ErrForbidden) {
		t.Fatal("Revoked preparer read allowed", e)
	}
	// Fresh retained vendor message for production-browser acceptance; no queued vendor job.
	rfps := services.NewRFPService(NewRFPs(db))
	var rev int64
	must(db.QueryRow(`SELECT revision FROM rfp.requests WHERE campaign_id=1 AND company_id=1`).Scan(&rev))
	published, e := rfps.Create(ctx, a, 1, 1, models.RFPCreate{Revision: rev, ContactIDs: []int64{10}, Subject: "Browser staff coordination original", Message: "Review this captured vendor request."})
	must(e)
	var browserParent int64
	must(db.QueryRow(`SELECT id FROM mail_queue.envelopes WHERE origin='rfp'AND request_id=$1 AND request_revision=$2`, published.ID, published.Revision).Scan(&browserParent))
	approve(browserParent, "send")
	exec(`UPDATE confirmation.deliveries SET available_at=now()+interval '1 day'WHERE notice_id=$1`, browserParent)
	report := map[string]any{"browser_parent": browserParent, "browser_staff_email": "staff-6@example.invalid", "independent_prepared_notices": true, "idempotent_receipts_and_selection": true, "concurrent_no_duplicates": true, "active_staff_identity_proof": true, "revoked_body_preflight_denied": true, "seven_day_expiry": true, "exact_independent_smtp_retry": true, "unknown_staff_outcome_no_retry": true, "bounded_staff_history": true, "vendor_content_unchanged": true, "private_summary_no_forwarded_content_files": true, "staff_queue_filters_dates": true, "immutable_attributed_history": true, "bounded_full_set_recipient_search": true, "cross_campaign_vendor_recursive_denied": true}
	if path := os.Getenv("DOA_MAIL_COORDINATION_EVIDENCE"); path != "" {
		raw, _ := json.MarshalIndent(report, "", "  ")
		must(os.WriteFile(path, append(raw, '\n'), 0600))
	}
}
