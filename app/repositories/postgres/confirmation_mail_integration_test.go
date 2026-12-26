package postgres

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"gohst/app/confirmation"
	"gohst/app/integrationconfig"
	"gohst/app/integrations/confirmationsmtp"
	"gohst/app/maildelivery"
	"gohst/app/models"
	"gohst/app/services"
	"gohst/app/testsupport/smtpfixture"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestConfirmationDelivery(t *testing.T) {
	if os.Getenv("DOA_CONFIRMATIONS_TEST_DSN") == "" {
		t.Skip("Run scripts/verify_confirmation_delivery.py")
	}
	// Reuse the fully exercised source/native holds fixture, not hand-made approval rows.
	TestConfirmations(t)
	db, e := sql.Open("postgres", os.Getenv("DOA_CONFIRMATIONS_TEST_DSN"))
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	db.SetMaxOpenConns(8)
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	var name string
	must(db.QueryRow(`SELECT current_database()`).Scan(&name))
	if !strings.HasPrefix(name, "doamanager_slice_test_") {
		t.Fatal("Disposable database required")
	}
	exec := func(q string, args ...any) { t.Helper(); _, e := db.Exec(q, args...); must(e) }
	count := func(q string, args ...any) int64 {
		t.Helper()
		var n int64
		must(db.QueryRow(q, args...).Scan(&n))
		return n
	}
	ctx := context.Background()
	staff := models.StaffProfile{Role: "admin", FirstName: "Staff", LastName: "Tester"}
	must(db.QueryRow(`SELECT id,auth_version FROM users WHERE email='holds-staff@example.invalid'`).Scan(&staff.ID, &staff.AuthVersion))
	vault, e := integrationconfig.LoadVault(base64.StdEncoding.EncodeToString(make([]byte, 32)), "", false)
	must(e)
	settings := services.NewIntegrationSettingsService(NewIntegrationSettings(db), vault, map[string]string{}, true)
	server, e := smtpfixture.New(nil)
	must(e)
	defer server.Close()
	set := func(values map[string]string) {
		t.Helper()
		p, e := settings.Page(ctx, staff)
		must(e)
		_, e = settings.Save(ctx, staff, integrationconfig.Command{RequestKey: fmt.Sprintf("delivery-settings-%d", time.Now().UnixNano()), Revision: p.Revision, Values: values})
		must(e)
	}
	set(map[string]string{"mail_enabled": "true", "mail_host": "127.0.0.1", "mail_port": server.Port(), "mail_security": "loopback", "mail_from": "sender@example.invalid", "mail_from_name": "DOA Manager", "mail_portal_url": "https://vendor.example.invalid"})
	smtp := &confirmationsmtp.Client{Settings: settings, Development: true, AppURL: "https://vendor.example.invalid"}
	repo := NewConfirmationMail(db)
	service := services.NewConfirmationMailService(repo, smtp)
	holds := services.NewConfirmationService(NewConfirmations(db))
	serial := 0
	publish := func(target int64, contacts ...int64) int64 {
		t.Helper()
		w, e := holds.Workspace(ctx, staff, 1, confirmation.Query{CompanyID: 1, Kind: "hold"})
		must(e)
		var row confirmation.Row
		for _, r := range w.Rows {
			if r.Question.TargetID == target {
				row = r
			}
		}
		if row.Question.TargetID == 0 {
			t.Fatal("missing fixture target")
		}
		serial++
		c := confirmation.Command{Action: "reset", Kind: "hold", Preview: true, Proof: w.Proof, RequestKey: fmt.Sprintf("delivery-hold-%d-unique", serial), Reason: "Fresh pending task for delivery acceptance", Subject: "Exact vendor hold request", Acknowledged: true, Contacts: contacts, ResponseDue: "2030-01-15T12:00", HoldUntil: "2030-01-31", Targets: []confirmation.Target{{ID: target, Revision: row.Revision, Generation: row.Generation, Proof: row.Proof}}}
		out, e := holds.Command(ctx, staff, 1, 1, c)
		must(e)
		c.Preview = false
		c.ReviewToken = out.Review.Token
		out, e = holds.Command(ctx, staff, 1, 1, c)
		must(e)
		return count(`SELECT min(id)FROM confirmation.outbox WHERE request_id=$1`, out.Result.RequestID)
	}
	page := func(id int64) maildelivery.Page {
		t.Helper()
		p, e := service.Page(ctx, staff, 1, maildelivery.Query{}, id, 1)
		must(e)
		return p
	}
	command := func(id int64, action string) maildelivery.Command {
		t.Helper()
		n := page(id).Detail
		serial++
		return maildelivery.Command{Action: action, Preview: true, RequestKey: fmt.Sprintf("delivery-command-%d-unique", serial), Reason: "Reviewed fixture delivery action", Acknowledged: true, Targets: []maildelivery.Target{{ID: id, Revision: n.Revision, Proof: n.Proof}}}
	}
	review := func(c maildelivery.Command) maildelivery.Command {
		t.Helper()
		c.Preview = true
		out, e := service.Command(ctx, staff, 1, c)
		must(e)
		if out.Review == nil {
			t.Fatal("missing review")
		}
		c.Preview = false
		c.ReviewToken = out.Review.Token
		return c
	}
	save := func(c maildelivery.Command) maildelivery.Result {
		t.Helper()
		out, e := service.Command(ctx, staff, 1, c)
		must(e)
		if out.Result == nil {
			t.Fatal("missing result")
		}
		return *out.Result
	}
	state := func(id int64) string { t.Helper(); return page(id).Detail.State }
	n := publish(11, 10)
	if !page(n).Config.Ready || len(page(n).Detail.Diagnostics) != 0 {
		t.Fatal("fixture not sendable", page(n).Detail.Diagnostics)
	}
	noAck := command(n, "send")
	noAck.Acknowledged = false
	if _, e = service.Command(ctx, staff, 1, noAck); e == nil {
		t.Fatal("unacknowledged approval")
	}
	send := review(command(n, "send"))
	result := save(send)
	if save(send) != result {
		t.Fatal("approval receipt changed")
	}
	if state(n) != "queued" || len(server.Messages()) != 0 {
		t.Fatal("preparation or approval was presented as sending")
	}
	exact, e := service.Message(ctx, staff, 1, n)
	must(e)
	if exact.Subject != "Exact vendor hold request" || !strings.Contains(exact.HTML, "Review and respond securely") || !strings.Contains(exact.Text, "Original quote") && !strings.Contains(exact.Text, "original quote") {
		t.Fatal("missing content")
	}
	must(service.ProcessOne(ctx))
	if state(n) != "accepted" || len(server.Messages()) != 1 {
		t.Fatal("SMTP not accepted", state(n))
	}
	must(service.ProcessOne(ctx))
	if len(server.Messages()) != 1 {
		t.Fatal("accepted notice automatically resent")
	}
	retryAccepted := command(n, "retry")
	if _, e = service.Command(ctx, staff, 1, retryAccepted); e == nil {
		t.Fatal("accepted notice requeued")
	}
	if page(n).Detail.Content.Digest != exact.Digest {
		t.Fatal("retained bytes changed")
	}
	// Rejection is known non-acceptance, retry is still an explicit reviewed action.
	n = publish(11, 10)
	server.Mode("reject")
	save(review(command(n, "send")))
	must(service.ProcessOne(ctx))
	if state(n) != "failed" {
		t.Fatal("recipient rejection not classified", state(n))
	}
	before := len(server.Messages())
	must(service.ProcessOne(ctx))
	if len(server.Messages()) != before {
		t.Fatal("failed notice automatically resent")
	}
	original, e := service.Message(ctx, staff, 1, n)
	must(e)
	server.Mode("accept")
	save(review(command(n, "retry")))
	must(service.ProcessOne(ctx))
	again, e := service.Message(ctx, staff, 1, n)
	must(e)
	if state(n) != "accepted" || string(again.MIME) != string(original.MIME) {
		t.Fatal("retry replaced retained MIME")
	}
	// A final acknowledgment lost after DATA is uncertain and cannot retry blindly.
	n = publish(11, 10)
	server.Mode("drop")
	save(review(command(n, "send")))
	must(service.ProcessOne(ctx))
	if state(n) != "uncertain" {
		t.Fatal("lost final acknowledgment not uncertain")
	}
	before = len(server.Messages())
	must(service.ProcessOne(ctx))
	if len(server.Messages()) != before {
		t.Fatal("uncertain result automatically resent")
	}
	if _, e = service.Command(ctx, staff, 1, command(n, "retry")); e == nil {
		t.Fatal("unknown outcome retried")
	}
	resolve := command(n, "resolve_not_accepted")
	if _, e = service.Command(ctx, staff, 1, resolve); e == nil {
		t.Fatal("resolution without external evidence")
	}
	resolve.Evidence = "Loopback SMTP fixture log: final DATA not queued; recovery case 1"
	save(review(resolve))
	if state(n) != "failed" {
		t.Fatal("resolution did not retain non-acceptance")
	}
	server.Mode("accept")
	save(review(command(n, "retry")))
	must(service.ProcessOne(ctx))
	if state(n) != "accepted" {
		t.Fatal("reviewed recovery retry failed")
	}
	// Portal, contact, campaign and configuration are current again at dispatch.
	n = publish(11, 10)
	save(review(command(n, "send")))
	set(map[string]string{"mail_from_name": "Changed delivery sender"})
	must(service.ProcessOne(ctx))
	if state(n) != "blocked" {
		t.Fatal("settings changed after authorization were ignored")
	}
	set(map[string]string{"mail_from_name": "DOA Manager"})
	save(review(command(n, "retry")))
	must(service.ProcessOne(ctx))
	n = publish(11, 10)
	stale := review(command(n, "send"))
	exec(`UPDATE crm.contacts SET email='changed@example.invalid',revision=revision+1 WHERE id=10`)
	if _, e = service.Command(ctx, staff, 1, stale); e == nil {
		t.Fatal("changed reviewed contact accepted")
	}
	exec(`UPDATE crm.contacts SET email='holds-vendor-0@example.invalid',revision=revision+1 WHERE id=10`)
	// Concurrent claims reserve at most one SMTP attempt for this notice.
	save(review(command(n, "send")))
	var wg sync.WaitGroup
	claims := make(chan maildelivery.Notice, 2)
	errs := make(chan error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); v, e := repo.Claim(ctx); claims <- v; errs <- e }()
	}
	wg.Wait()
	close(claims)
	close(errs)
	for e := range errs {
		must(e)
	}
	var claimed maildelivery.Notice
	total := 0
	for c := range claims {
		if c.ID != 0 {
			total++
			claimed = c
		}
	}
	if total != 1 {
		t.Fatal("duplicate claims", total)
	}
	config, e := smtp.Resolve(ctx)
	must(e)
	must(repo.Begin(ctx, claimed, config))
	outcome := smtp.Send(ctx, config, *claimed.Message, func(ctx context.Context) error { return repo.Body(ctx, claimed, config) })
	must(repo.Finish(ctx, claimed, outcome))
	if state(n) != "accepted" {
		t.Fatal("claimed delivery failed")
	}
	// A reset atomically cancels queued delivery while preserving exact old bytes.
	n = publish(11, 10)
	save(review(command(n, "send")))
	_ = publish(11, 10)
	before = len(server.Messages())
	must(service.ProcessOne(ctx))
	if state(n) != "cancelled" || len(server.Messages()) != before {
		t.Fatal("reset failed to cancel queued delivery")
	}
	// Cancellation after DATA cannot retract the email. Persist observed acceptance.
	n = publish(11, 10)
	save(review(command(n, "send")))
	entered, release := make(chan struct{}), make(chan struct{})
	server.BeforeFinal(func() { close(entered); <-release })
	finished := make(chan error, 1)
	go func() { finished <- service.ProcessOne(ctx) }()
	select {
	case <-entered:
	case <-time.After(15 * time.Second):
		t.Fatal("SMTP did not reach final boundary")
	}
	_ = publish(11, 10)
	close(release)
	must(<-finished)
	server.BeforeFinal(nil)
	if state(n) != "accepted" || page(n).Detail.CancelRequestedAt == nil {
		t.Fatal("cancellation fabricated recall", state(n))
	}
	// Leases fence late results and require explicit evidence after a transport intent.
	n = publish(11, 10)
	save(review(command(n, "send")))
	claimed, e = repo.Claim(ctx)
	must(e)
	config, e = smtp.Resolve(ctx)
	must(e)
	must(repo.Begin(ctx, claimed, config))
	exec(`UPDATE confirmation.deliveries SET lease_until=clock_timestamp()-interval '1 second'WHERE notice_id=$1`, n)
	_, e = repo.Claim(ctx)
	must(e)
	if state(n) != "uncertain" {
		t.Fatal("expired transport intent was not isolated")
	}
	if e = repo.Finish(ctx, claimed, maildelivery.Outcome{State: "accepted"}); !errors.Is(e, services.ErrConflict) {
		t.Fatal("late worker escaped fencing", e)
	}
	accepted := command(n, "resolve_accepted")
	accepted.Evidence = "External fixture delivery log confirms acceptance, reference ACCEPT-001"
	save(review(accepted))
	if state(n) != "accepted" || page(n).Detail.AcceptedAt != nil || page(n).Detail.Resolution != "staff_verified_acceptance" {
		t.Fatal("manual evidence invented SMTP acceptance time")
	}
	n = publish(11, 10)
	save(review(command(n, "send")))
	claimed, e = repo.Claim(ctx)
	must(e)
	exec(`UPDATE confirmation.deliveries SET lease_until=clock_timestamp()-interval '1 second'WHERE notice_id=$1`, n)
	_, e = repo.Claim(ctx)
	must(e)
	if state(n) != "blocked" {
		t.Fatal("expired preflight returned to queue")
	}
	// Revoking the authorizing administrator blocks a previously approved dispatch.
	n = publish(11, 10)
	save(review(command(n, "send")))
	exec(`UPDATE users SET active=false WHERE id=$1`, staff.ID)
	must(service.ProcessOne(ctx))
	exec(`UPDATE users SET active=true WHERE id=$1`, staff.ID)
	must(db.QueryRow(`SELECT auth_version FROM users WHERE id=$1`, staff.ID).Scan(&staff.AuthVersion))
	if state(n) != "blocked" {
		t.Fatal("revoked administrator's approval was dispatched")
	}
	// A failure in the business history rolls back job, MIME and receipt together.
	n = publish(11, 10)
	atomic := review(command(n, "send"))
	exec(`CREATE FUNCTION confirmation.fail_delivery_test()RETURNS trigger LANGUAGE plpgsql AS $$BEGIN IF NEW.action='send'THEN RAISE EXCEPTION 'Injected delivery audit failure';END IF;RETURN NEW;END$$;CREATE TRIGGER fail_delivery_test BEFORE INSERT ON confirmation.delivery_events FOR EACH ROW EXECUTE FUNCTION confirmation.fail_delivery_test()`)
	if _, e = service.Command(ctx, staff, 1, atomic); e == nil {
		t.Fatal("injected failure ignored")
	}
	exec(`DROP TRIGGER fail_delivery_test ON confirmation.delivery_events;DROP FUNCTION confirmation.fail_delivery_test()`)
	if count(`SELECT count(*)FROM confirmation.deliveries WHERE notice_id=$1`, n) != 0 || count(`SELECT count(*)FROM confirmation.delivery_messages WHERE notice_id=$1`, n) != 0 || count(`SELECT count(*)FROM confirmation.delivery_receipts WHERE request_key=$1`, atomic.RequestKey) != 0 {
		t.Fatal("partial approval escaped rollback")
	}
	if _, e = db.Exec(`UPDATE confirmation.delivery_messages SET digest='changed'`); e == nil {
		t.Fatal("MIME evidence mutable")
	}
	if _, e = db.Exec(`DELETE FROM confirmation.delivery_events`); e == nil {
		t.Fatal("attempt history deletable")
	}
	var vendor models.StaffProfile
	must(db.QueryRow(`SELECT id,auth_version FROM users WHERE email='holds-vendor-0@example.invalid'`).Scan(&vendor.ID, &vendor.AuthVersion))
	vendor.Role = "vendor"
	if _, e = service.Page(ctx, vendor, 1, maildelivery.Query{}, 0, 1); !errors.Is(e, services.ErrForbidden) {
		t.Fatal("vendor entered staff delivery")
	}
	// Explicit cancellation stops mail without withdrawing the vendor's question.
	n = publish(11, 10)
	cancelled := review(command(n, "cancel"))
	save(cancelled)
	if state(n) != "cancelled" || count(`SELECT count(*)FROM confirmation.targets WHERE request_id=(SELECT request_id FROM confirmation.outbox WHERE id=$1)AND state='pending'`, n) != 1 {
		t.Fatal("notice cancellation changed the portal task")
	}
	// Closing an unknown outcome does not manufacture non-acceptance or schedule another send.
	n = publish(12, 10)
	server.Mode("drop")
	save(review(command(n, "send")))
	must(service.ProcessOne(ctx))
	save(review(command(n, "close_uncertain")))
	before = len(server.Messages())
	must(service.ProcessOne(ctx))
	if state(n) != "closed" || len(server.Messages()) != before {
		t.Fatal("closed unknown outcome was retried")
	}
	server.Mode("accept")
	// One approval can cover separate recipient envelopes without leaking CC or other contacts.
	n = publish(11, 10, 11)
	second := count(`SELECT max(id)FROM confirmation.outbox WHERE request_id=(SELECT request_id FROM confirmation.outbox WHERE id=$1)`, n)
	bulk := command(n, "send")
	other := page(second).Detail
	bulk.Targets = append(bulk.Targets, maildelivery.Target{ID: second, Revision: other.Revision, Proof: other.Proof})
	save(review(bulk))
	oneMessage, e := service.Message(ctx, staff, 1, n)
	must(e)
	twoMessage, e := service.Message(ctx, staff, 1, second)
	must(e)
	if oneMessage.MessageID == twoMessage.MessageID || strings.Contains(string(oneMessage.MIME), twoMessage.To) || strings.Contains(string(twoMessage.MIME), oneMessage.To) {
		t.Fatal("recipient envelopes were not private")
	}
	must(service.ProcessOne(ctx))
	must(service.ProcessOne(ctx))
	if state(n) != "accepted" || state(second) != "accepted" {
		t.Fatal("bulk recipient dispatch failed")
	}
	// A separate uncertain historical notice exercises recovery in the browser.
	unknown := publish(12, 10)
	server.Mode("drop")
	save(review(command(unknown, "send")))
	must(service.ProcessOne(ctx))
	if state(unknown) != "uncertain" {
		t.Fatal("browser uncertainty fixture")
	}
	server.Mode("accept")
	browserNotice := publish(11, 10)
	p := page(browserNotice)
	if len(p.Detail.Diagnostics) != 0 {
		t.Fatal("browser fixture unavailable", p.Detail.Diagnostics)
	}
	// Large queue pagination does not fetch MIME/message bodies for every row.
	exec(`INSERT INTO crm.contacts(id,company_id,source_company_id,first_name,last_name,title,email,office_phone,mobile_phone,home_phone,fax_phone,business_status,is_deleted)SELECT 10000+i,1,1,'Queue','Fixture','','queue-'||i||'@example.invalid','','','','',1,false FROM generate_series(1,2000)i`)
	exec(`INSERT INTO confirmation.outbox(request_id,campaign_id,company_id,contact_id,email,name,subject,payload)SELECT $1,1,1,10000+i,'queue-'||i||'@example.invalid','Queue Fixture','Bounded queue fixture',$2 FROM generate_series(1,2000)i`, p.Detail.RequestID, string(p.Detail.Payload))
	start := time.Now()
	bounded, e := service.Page(ctx, staff, 1, maildelivery.Query{}, 0, 1)
	must(e)
	elapsed := time.Since(start)
	if len(bounded.Rows) != 50 || !bounded.HasMore || bounded.Filtered < 2000 {
		t.Fatal("queue pagination truncated totals")
	}
	for _, row := range bounded.Rows {
		if row.Message != nil || len(row.Payload) != 0 || row.Content != nil {
			t.Fatal("list loaded message bodies")
		}
	}
	evidence := map[string]any{"browser_notice": browserNotice, "browser_uncertain": unknown, "smtp_submissions": len(server.Messages()), "retained_bytes_and_stable_message_id": true, "custom_subject_preserved": true, "known_failure_explicit_retry": true, "uncertain_no_auto_retry": true, "external_evidence_required": true, "contact_and_configuration_drift": true, "one_concurrent_claim": true, "reset_cancels_unsent": true, "inflight_cancellation_retains_acceptance": true, "lease_expiry_and_fencing": true, "revoked_admin_blocks_dispatch": true, "atomic_approval_audit_rollback": true, "immutable_mime_and_attempt_history": true, "staff_only": true, "bulk_private_envelopes": true, "notice_cancel_preserves_portal_task": true, "close_unknown_does_not_retry": true, "queue_rows": bounded.Filtered, "page_rows": len(bounded.Rows), "queue_page_ms": float64(elapsed.Microseconds()) / 1000}
	if path := os.Getenv("DOA_DELIVERY_EVIDENCE"); path != "" {
		raw, _ := json.MarshalIndent(evidence, "", "  ")
		must(os.WriteFile(path, append(raw, '\n'), 0600))
	}
	t.Logf("Delivery acceptance: %d queue notices; bounded 50-row metadata page in %s; loopback SMTP only", bounded.Filtered, elapsed)
}
