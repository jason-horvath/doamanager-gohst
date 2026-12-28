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
	"gohst/app/proposalmail"
	"gohst/app/services"
	"gohst/app/testsupport/smtpfixture"
	"os"
	"strings"
	"testing"
	"time"
)

func TestProposalMailQueue(t *testing.T) {
	if os.Getenv("DOA_CONFIRMATIONS_TEST_DSN") == "" {
		t.Skip("Run scripts/verify_proposal_email_queue.py")
	}
	TestConfirmationDelivery(t)
	db, err := sql.Open("postgres", os.Getenv("DOA_CONFIRMATIONS_TEST_DSN"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(8)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	var name string
	must(db.QueryRow(`SELECT current_database()`).Scan(&name))
	if !strings.HasPrefix(name, "doamanager_slice_test_") {
		t.Fatal("Disposable database required")
	}
	exec := func(q string, args ...any) { t.Helper(); _, e := db.Exec(q, args...); must(e) }
	ctx := context.Background()
	staff := models.StaffProfile{Role: "admin", FirstName: "Staff", LastName: "Tester"}
	must(db.QueryRow(`SELECT id,auth_version FROM users WHERE email='holds-staff@example.invalid'`).Scan(&staff.ID, &staff.AuthVersion))
	vault, err := integrationconfig.LoadVault(base64.StdEncoding.EncodeToString(make([]byte, 32)), "", false)
	must(err)
	settings := services.NewIntegrationSettingsService(NewIntegrationSettings(db), vault, map[string]string{}, true)
	server, err := smtpfixture.New(nil)
	must(err)
	defer server.Close()
	config, err := settings.Page(ctx, staff)
	must(err)
	_, err = settings.Save(ctx, staff, integrationconfig.Command{RequestKey: "proposal-queue-local-relay", Revision: config.Revision, Values: map[string]string{"mail_port": server.Port()}})
	must(err)
	delivery := services.NewConfirmationMailService(NewConfirmationMail(db), &confirmationsmtp.Client{Settings: settings, Development: true, AppURL: "https://vendor.example.invalid"})
	holds := services.NewConfirmationService(NewConfirmations(db))
	serial := 0
	publish := func(target int64, due string) int64 {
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
			t.Fatal("Missing target")
		}
		serial++
		cmd := confirmation.Command{Action: "reset", Kind: "hold", Preview: true, Proof: w.Proof, RequestKey: fmt.Sprintf("proposal-queue-hold-%d", serial), Reason: "Fresh task for proposal queue acceptance", Subject: "Proposal queue fixture", Acknowledged: true, Contacts: []int64{10}, ResponseDue: due, HoldUntil: "2030-01-31", Targets: []confirmation.Target{{ID: target, Revision: row.Revision, Generation: row.Generation, Proof: row.Proof}}}
		out, e := holds.Command(ctx, staff, 1, 1, cmd)
		must(e)
		cmd.Preview = false
		cmd.ReviewToken = out.Review.Token
		out, e = holds.Command(ctx, staff, 1, 1, cmd)
		must(e)
		var id int64
		must(db.QueryRow(`SELECT min(id) FROM confirmation.outbox WHERE request_id=$1`, out.Result.RequestID).Scan(&id))
		return id
	}
	page := func(id int64) maildelivery.Notice {
		t.Helper()
		p, e := delivery.Page(ctx, staff, 1, maildelivery.Query{}, id, 1)
		must(e)
		return *p.Detail
	}
	command := func(id int64, action string, budget int, schedule string) maildelivery.Command {
		t.Helper()
		n := page(id)
		serial++
		return maildelivery.Command{Action: action, Preview: true, RequestKey: fmt.Sprintf("proposal-queue-command-%d", serial), Reason: "Reviewed proposal retry and schedule policy", Acknowledged: true, RetryLimit: budget, ScheduleAt: schedule, Targets: []maildelivery.Target{{ID: id, Revision: n.Revision, Proof: n.Proof}}}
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
	forceDue := func(id int64) {
		t.Helper()
		exec(`UPDATE confirmation.deliveries SET available_at=clock_timestamp()-interval '1 second',revision=revision+1 WHERE notice_id=$1`, id)
	}
	farDue := "2030-01-15T12:00"
	// A temporary final rejection is proven non-acceptance; retry preserves every byte.
	id := publish(11, farDue)
	server.Mode("reject_after_body")
	save(command(id, "send", 1, ""))
	must(delivery.ProcessOne(ctx))
	n := page(id)
	if n.State != "scheduled" || n.RetryRemaining != 0 || n.AvailableAt == nil || time.Until(*n.AvailableAt) < 59*time.Second {
		t.Fatal("Retry not delayed/bounded", n.State, n.RetryRemaining)
	}
	digest := n.Content.Digest
	before := len(server.Messages())
	must(delivery.ProcessOne(ctx))
	if len(server.Messages()) != before {
		t.Fatal("Premature retry")
	}
	forceDue(id)
	server.Mode("accept")
	must(delivery.ProcessOne(ctx))
	if page(id).State != "accepted" || page(id).Content.Digest != digest || page(id).Attempt != 2 {
		t.Fatal("Retry altered message or did not accept")
	}
	// Exhaustion, permanent rejection and missing acknowledgment must stop independently.
	id = publish(11, farDue)
	server.Mode("reject_after_body")
	save(command(id, "send", 1, ""))
	must(delivery.ProcessOne(ctx))
	forceDue(id)
	must(delivery.ProcessOne(ctx))
	if page(id).State != "failed" || page(id).Attempt != 2 {
		t.Fatal("Budget not exhausted")
	}
	var events int
	must(db.QueryRow(`SELECT count(*) FROM confirmation.delivery_events WHERE notice_id=$1 AND action='retry_exhausted'`, id).Scan(&events))
	if events != 1 {
		t.Fatal("Exhaustion history missing")
	}
	before = len(server.Messages())
	must(delivery.ProcessOne(ctx))
	if len(server.Messages()) != before {
		t.Fatal("Exhausted job retried")
	}
	id = publish(11, farDue)
	server.Mode("reject")
	save(command(id, "send", 5, ""))
	must(delivery.ProcessOne(ctx))
	if page(id).State != "failed" || page(id).RetryRemaining != 5 {
		t.Fatal("Permanent rejection retried")
	}
	id = publish(11, farDue)
	server.Mode("drop")
	save(command(id, "send", 5, ""))
	must(delivery.ProcessOne(ctx))
	if page(id).State != "uncertain" {
		t.Fatal("Unknown outcome retried")
	}
	unknown := id
	// Each automatic attempt revalidates current contact facts.
	id = publish(11, farDue)
	server.Mode("reject_after_body")
	save(command(id, "send", 1, ""))
	must(delivery.ProcessOne(ctx))
	forceDue(id)
	var email string
	must(db.QueryRow(`SELECT email FROM crm.contacts WHERE id=10`).Scan(&email))
	exec(`UPDATE crm.contacts SET email='changed@example.invalid' WHERE id=10`)
	before = len(server.Messages())
	must(delivery.ProcessOne(ctx))
	exec(`UPDATE crm.contacts SET email=$1 WHERE id=10`, email)
	if page(id).State != "blocked" || len(server.Messages()) != before {
		t.Fatal("Contact drift escaped preflight")
	}
	// A confirmed temporary rejection cannot move work past its captured response deadline.
	eastern, _ := time.LoadLocation("America/New_York")
	shortDue := time.Now().Add(45 * time.Second).In(eastern).Format("2006-01-02 15:04:05")
	id = publish(11, shortDue)
	if _, e := delivery.Command(ctx, staff, 1, command(id, "send", 1, time.Now().Add(10*time.Minute).Format(time.RFC3339))); e == nil {
		t.Fatal("Schedule after deadline allowed")
	}
	server.Mode("reject_after_body")
	save(command(id, "send", 5, ""))
	must(delivery.ProcessOne(ctx))
	if page(id).State != "failed" {
		t.Fatal("Retry exceeded deadline")
	}
	must(db.QueryRow(`SELECT count(*) FROM confirmation.delivery_events WHERE notice_id=$1 AND action='retry_deadline'`, id).Scan(&events))
	if events != 1 {
		t.Fatal("Deadline history missing")
	}
	// Future scheduling and rescheduling are reviewed mutations; cancel sends nothing.
	id = publish(11, farDue)
	save(command(id, "send", 2, time.Now().Add(10*time.Minute).Format(time.RFC3339)))
	if page(id).State != "scheduled" {
		t.Fatal("Future schedule missing")
	}
	before = len(server.Messages())
	must(delivery.ProcessOne(ctx))
	if len(server.Messages()) != before {
		t.Fatal("Future job dispatched")
	}
	save(command(id, "schedule", 1, time.Now().Add(15*time.Minute).Format(time.RFC3339)))
	save(command(id, "cancel", 0, ""))
	if page(id).State != "cancelled" {
		t.Fatal("Scheduled cancellation failed")
	}
	// A native RFP awaits review with supported transport, without claiming acceptance.
	var request int64
	must(db.QueryRow(`INSERT INTO rfp.requests(campaign_id,company_id,source_snapshot_id,state,native,created_by)VALUES(1,1,1,'open',true,$1)ON CONFLICT(campaign_id,company_id)DO UPDATE SET state='open' RETURNING id`, staff.ID).Scan(&request))
	exec(`INSERT INTO rfp.delivery_outbox(request_id,request_revision,contact_id,recipient_email,recipient_name,from_account_id,subject,message,portal_path)VALUES($1,1,10,'holds-vendor-0@example.invalid','Queue Recipient',$2,'=1+1 Queue RFP','PRIVATE BODY MUST NOT LOAD','/portal/companies/1/rfps/1')`, request, staff.ID)
	queue := services.NewProposalMailService(NewProposalMail(db))
	// A second proposal shares the vendor and contact, but none of its messages may leak.
	exec(`INSERT INTO campaign.briefs(campaign_id,source_snapshot_id,source_content,content)SELECT 2,source_snapshot_id,source_content,content FROM campaign.briefs WHERE campaign_id=1`)
	exec(`INSERT INTO campaign.records(campaign_id,source_snapshot_id,data,reason)SELECT 2,snapshot_id,data||'{"id":2,"campaignName":"Other proposal"}'::jsonb,'Isolated mail queue fixture' FROM legacy.records WHERE source_table='proposal' AND source_id=1`)
	var otherRequest int64
	must(db.QueryRow(`INSERT INTO rfp.requests(campaign_id,company_id,source_snapshot_id,state,native,created_by)VALUES(2,1,1,'open',true,$1)RETURNING id`, staff.ID).Scan(&otherRequest))
	exec(`INSERT INTO rfp.delivery_outbox(request_id,request_revision,contact_id,recipient_email,recipient_name,from_account_id,subject,message,portal_path)SELECT $1,i,10,'holds-vendor-0@example.invalid','Other recipient',$2,'OTHER PROPOSAL MESSAGE','','/portal/companies/1/rfps/2' FROM generate_series(1,10001)i`, otherRequest, staff.ID)
	other, err := queue.Page(ctx, staff, 2, proposalmail.Query{}, false)
	must(err)
	if other.Metrics.Total != 10001 || len(other.Rows) != 50 {
		t.Fatal("Other proposal missing independent messages")
	}
	if _, err = queue.Page(ctx, staff, 2, proposalmail.Query{}, true); err == nil {
		t.Fatal("Oversized export silently truncated")
	}
	filteredOther, err := queue.Page(ctx, staff, 1, proposalmail.Query{Search: "OTHER PROPOSAL MESSAGE"}, false)
	must(err)
	if filteredOther.Filtered != 0 {
		t.Fatal("Cross-proposal message leak")
	}
	start := time.Now()
	p, err := queue.Page(ctx, staff, 1, proposalmail.Query{}, false)
	must(err)
	elapsed := time.Since(start)
	if len(p.Rows) != 50 || !p.More || p.Metrics.Total < 2000 || p.HistoricalImported {
		t.Fatal("Incomplete metadata overview", p.Metrics)
	}
	all, err := queue.Page(ctx, staff, 1, proposalmail.Query{Source: "confirmation"}, true)
	must(err)
	if int64(len(all.Rows)) != all.Filtered || len(all.Rows) <= 50 {
		t.Fatal("Export did not include all matching rows")
	}
	rfp, err := queue.Page(ctx, staff, 1, proposalmail.Query{Source: "rfp", State: "prepared", Search: "=1+1 Queue RFP"}, false)
	must(err)
	if rfp.Filtered != 1 || !rfp.Rows[0].Supported || rfp.Rows[0].AcceptedAt != nil || rfp.Rows[0].PreparedAt == nil {
		t.Fatal("RFP native provenance incorrect", rfp)
	}
	exec(`UPDATE rfp.delivery_outbox SET state='sent',sent_at=clock_timestamp() WHERE request_id=$1 AND request_revision=1`, request)
	rfp, err = queue.Page(ctx, staff, 1, proposalmail.Query{Source: "rfp", State: "source_sent", Search: "=1+1 Queue RFP"}, false)
	must(err)
	if len(rfp.Rows) != 1 || rfp.Rows[0].AcceptedAt != nil || rfp.Rows[0].EarlierSentAt == nil {
		t.Fatal("Earlier sent state fabricated SMTP evidence")
	}
	exec(`UPDATE rfp.delivery_outbox SET state='held',sent_at=NULL WHERE request_id=$1 AND request_revision=1`, request)
	attention, err := queue.Page(ctx, staff, 1, proposalmail.Query{View: "attention"}, true)
	must(err)
	for _, row := range attention.Rows {
		if !row.Attention {
			t.Fatal("Attention filter ignored")
		}
	}
	literal, err := queue.Page(ctx, staff, 1, proposalmail.Query{Search: "%"}, false)
	must(err)
	if literal.Filtered != 0 {
		t.Fatal("Search wildcard escaped literal interpretation")
	}
	for _, q := range []proposalmail.Query{{Sort: "newest;DELETE"}, {Page: -1}, {From: "2026-02-31"}, {From: "2027-01-01", To: "2026-01-01"}, {Source: "other"}} {
		if _, e := queue.Page(ctx, staff, 1, q, false); !errors.Is(e, services.ErrInvalidFilter) {
			t.Fatal("Invalid query accepted", q, e)
		}
	}
	if _, e := queue.Page(ctx, staff, 999999, proposalmail.Query{}, false); !errors.Is(e, services.ErrNotFound) {
		t.Fatal("Unknown campaign accessible", e)
	}
	vendor := staff
	vendor.Role = "vendor"
	if _, e := queue.Page(ctx, vendor, 1, proposalmail.Query{}, false); !errors.Is(e, services.ErrForbidden) {
		t.Fatal("Vendor entered queue")
	}
	// Leave valid, isolated browser targets: one prepared and one scheduled.
	server.Mode("accept")
	prepared := publish(11, farDue)
	scheduled := publish(12, farDue)
	save(command(scheduled, "send", 2, time.Now().Add(10*time.Minute).Format(time.RFC3339)))
	report := map[string]any{"browser_prepared": prepared, "browser_scheduled": scheduled, "browser_unknown": unknown, "queue_rows": p.Metrics.Total, "page_rows": len(p.Rows), "page_ms": float64(elapsed.Microseconds()) / 1000, "temporary_retry_exact_bytes": true, "retry_not_before_due": true, "budget_exhaustion": true, "permanent_and_unknown_not_retried": true, "deadline_stops_retry": true, "contact_drift_stops_retry": true, "reviewed_schedule_reschedule_cancel": true, "rfp_native_review_visible": true, "earlier_sent_not_smtp_evidence": true, "all_filtered_rows_exported": true, "literal_search": true, "invalid_filters_rejected": true, "staff_campaign_boundaries": true}
	if path := os.Getenv("DOA_PROPOSAL_MAIL_EVIDENCE"); path != "" {
		raw, _ := json.MarshalIndent(report, "", "  ")
		must(os.WriteFile(path, append(raw, '\n'), 0600))
	}
	t.Logf("Proposal queue: %d messages; bounded page in %s; only local SMTP fixtures", p.Metrics.Total, elapsed)
}
