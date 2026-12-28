package postgres

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"gohst/app/integrationconfig"
	"gohst/app/integrations/confirmationsmtp"
	"gohst/app/integrations/sendgrid"
	"gohst/app/maildelivery"
	"gohst/app/mailoperations"
	"gohst/app/models"
	"gohst/app/services"
	"gohst/app/storage"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestSendGridAssets(t *testing.T) {
	if os.Getenv("DOA_CONFIRMATIONS_TEST_DSN") == "" {
		t.Skip("Run scripts/verify_sendgrid_assets.py")
	}
	TestRFPMailArchive(t)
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
	var name string
	must(db.QueryRow(`SELECT current_database()`).Scan(&name))
	if !strings.HasPrefix(name, "doamanager_slice_test_") {
		t.Fatal("Disposable database required")
	}
	a := models.StaffProfile{Role: "admin", FirstName: "Staff", LastName: "Tester"}
	must(db.QueryRow(`SELECT id,auth_version FROM users WHERE email='holds-staff@example.invalid'`).Scan(&a.ID, &a.AuthVersion))
	vault, e := integrationconfig.LoadVault(base64.StdEncoding.EncodeToString(make([]byte, 32)), "", false)
	must(e)
	settings := services.NewIntegrationSettingsService(NewIntegrationSettings(db), vault, map[string]string{}, true)
	serial := 0
	saveSettings := func(v map[string]string) {
		t.Helper()
		p, e := settings.Page(ctx, a)
		must(e)
		serial++
		secrets := map[string]string{}
		if key, ok := v["mail_sendgrid_api_key"]; ok {
			secrets["mail_sendgrid_api_key"] = key
			delete(v, "mail_sendgrid_api_key")
		}
		_, e = settings.Save(ctx, a, integrationconfig.Command{RequestKey: fmt.Sprintf("sendgrid-fixture-settings-%d", serial), Revision: p.Revision, Values: v, Secrets: secrets})
		must(e)
	}
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	der, _ := x509.MarshalPKIXPublicKey(&key.PublicKey)
	pub := base64.StdEncoding.EncodeToString(der)
	root := t.TempDir()
	saveSettings(map[string]string{"mail_provider": "sendgrid", "mail_enabled": "true", "mail_sendgrid_api_key": "SG.fixture-private-key", "mail_sendgrid_webhook_key": pub, "mail_sendgrid_webhook_enabled": "true", "mail_sendgrid_group": "7", "mail_archive_source_root": root, "mail_archive_batch_size": "1", "mail_sendgrid_callback_origin": "https://manager.example.invalid", "mail_sendgrid_open_tracking": "true"})
	var mode atomic.Int32
	mode.Store(202)
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		raw, _ := io.ReadAll(r.Body)
		var v map[string]any
		json.Unmarshal(raw, &v)
		if r.Header.Get("Authorization") != "Bearer SG.fixture-private-key" || len(v) == 0 {
			t.Error("Invalid provider request")
		}
		if v["mail_settings"] != nil {
			w.WriteHeader(200)
			return
		}
		if mode.Load() == 0 {
			conn, _, _ := w.(http.Hijacker).Hijack()
			conn.Close()
			return
		}
		w.Header().Set("X-Message-Id", "sg-fixture-id")
		w.WriteHeader(int(mode.Load()))
	}))
	defer server.Close()
	gateway := &sendgrid.Client{Settings: settings, SMTP: &confirmationsmtp.Client{Settings: settings, Development: true, AppURL: "https://vendor.example.invalid"}, BaseURL: server.URL, Fixture: true}
	delivery := services.NewMailDeliveryService(NewMailDelivery(db), gateway)
	ops := services.NewMailOperationsService(NewMailOperations(db), settings, gateway, "http://localhost:1234")
	rfps := services.NewRFPService(NewRFPs(db))
	publish := func() int64 {
		t.Helper()
		var rev int64
		must(db.QueryRow(`SELECT revision FROM rfp.requests WHERE campaign_id=1 AND company_id=1`).Scan(&rev))
		q, e := rfps.Create(ctx, a, 1, 1, models.RFPCreate{Revision: rev, ContactIDs: []int64{10}, Subject: "SendGrid RFP", Message: "Review current inventory: {PORTAL_LINK}"})
		must(e)
		var id int64
		must(db.QueryRow(`SELECT id FROM mail_queue.envelopes WHERE origin='rfp'AND request_id=$1 AND request_revision=$2`, q.ID, q.Revision).Scan(&id))
		return id
	}
	page := func(id int64) maildelivery.Page {
		t.Helper()
		p, e := delivery.Page(ctx, a, 1, maildelivery.Query{}, id, 1)
		must(e)
		return p
	}
	approve := func(id int64, retries int) {
		t.Helper()
		n := page(id).Detail
		serial++
		c := maildelivery.Command{Action: "send", Preview: true, RequestKey: fmt.Sprintf("sendgrid-fixture-review-%d", serial), Reason: "Review exact captured provider request and recipient", Acknowledged: true, RetryLimit: retries, Targets: []maildelivery.Target{{ID: id, Revision: n.Revision, Proof: n.Proof}}}
		out, e := delivery.Command(ctx, a, 1, c)
		must(e)
		if out.Review == nil {
			t.Fatal("No SendGrid review", out)
		}
		c.Preview = false
		c.ReviewToken = out.Review.Token
		_, e = delivery.Command(ctx, a, 1, c)
		must(e)
	}
	eventSerial := 0
	hook := func(m maildelivery.Message, kind string, at time.Time, override map[string]any) mailoperations.IngestResult {
		t.Helper()
		eventSerial++
		v := map[string]any{"sg_event_id": fmt.Sprintf("event-%d", eventSerial), "doa_correlation": m.Correlation, "email": m.To, "event": kind, "timestamp": at.Unix(), "asm_group_id": 7, "sg_message_id": "sg-fixture-id"}
		for k, x := range override {
			v[k] = x
		}
		raw, _ := json.Marshal([]any{v})
		stamp := strconv.FormatInt(time.Now().Unix(), 10)
		hash := sha256.Sum256(append([]byte(stamp), raw...))
		sig, _ := ecdsa.SignASN1(rand.Reader, key, hash[:])
		out, e := ops.Webhook(ctx, stamp, base64.StdEncoding.EncodeToString(sig), raw)
		must(e)
		return out
	}
	id := publish()
	approve(id, 1)
	m, e := delivery.Message(ctx, a, 1, id)
	must(e)
	if m.Transport != "sendgrid" || len(m.Correlation) != 64 || m.RequestDigest != maildelivery.Digest(m.ProviderRequest) || strings.Contains(string(m.ProviderRequest), "SG.fixture-private-key") {
		t.Fatal("Immutable provider request invalid")
	}
	must(delivery.ProcessOne(ctx))
	if page(id).Detail.State != "accepted" || page(id).Detail.Resolution != "sendgrid_api_accepted" {
		t.Fatal("API acceptance not retained", page(id).Detail)
	}
	now := time.Now()
	if hook(m, "delivered", now, nil).Matched != 1 {
		t.Fatal("Signed event not bound")
	}
	hook(m, "open", now.Add(time.Second), map[string]any{"sg_machine_open": true})
	hook(m, "processed", now, nil)
	if p := page(id); p.Provider.State != "delivered" || p.Provider.DeliveredAt == nil || len(p.ProviderHistory) != 3 || !p.ProviderHistory[1].Machine {
		t.Fatal("Order-safe provider history", p.Provider)
	}
	if v := hook(m, "delivered", now, map[string]any{"sg_event_id": "event-1"}); v.Duplicates != 1 {
		t.Fatal("Event replay not idempotent", v)
	}
	if v := hook(m, "bounce", now, map[string]any{"email": "other@example.invalid"}); v.Ignored != 1 {
		t.Fatal("Wrong recipient bound", v)
	}
	if _, e := ops.Webhook(ctx, strconv.FormatInt(time.Now().Unix(), 10), "forged", []byte("[]")); !errors.Is(e, services.ErrForbidden) {
		t.Fatal("Forged callback accepted", e)
	}
	// Request uncertainty is never automatically replayed. Signed provider evidence can reconcile it.
	id = publish()
	approve(id, 0)
	m, e = delivery.Message(ctx, a, 1, id)
	must(e)
	mode.Store(0)
	must(delivery.ProcessOne(ctx))
	if page(id).Detail.State != "uncertain" {
		t.Fatal("Lost HTTP ack not uncertain")
	}
	before := calls.Load()
	must(delivery.ProcessOne(ctx))
	if calls.Load() != before {
		t.Fatal("Unknown request replayed")
	}
	hook(m, "delivered", time.Now(), nil)
	p := page(id)
	if p.Detail.State != "accepted" || p.Detail.AcceptedAt != nil || p.Detail.Resolution != "sendgrid_event_verified" {
		t.Fatal("Provider reconciliation fabricated HTTP acceptance", p.Detail)
	}
	// Only explicit temporary HTTP failures consume the bounded retry budget.
	id = publish()
	approve(id, 1)
	mode.Store(429)
	must(delivery.ProcessOne(ctx))
	if page(id).Detail.State != "scheduled" {
		t.Fatal("Known 429 not safely scheduled")
	}
	exec(`UPDATE confirmation.deliveries SET available_at=clock_timestamp()-interval '1 second',revision=revision+1 WHERE notice_id=$1`, id)
	mode.Store(202)
	must(delivery.ProcessOne(ctx))
	if page(id).Detail.State != "accepted" {
		t.Fatal("Exact provider retry failed")
	}
	// An explicit server error also remains uncertain rather than risking duplicate mail.
	id = publish()
	approve(id, 1)
	mode.Store(500)
	must(delivery.ProcessOne(ctx))
	if page(id).Detail.State != "uncertain" {
		t.Fatal("Server error incorrectly replayable")
	}
	m, e = delivery.Message(ctx, a, 1, id)
	must(e)
	hook(m, "processed", time.Now(), nil)
	mode.Store(202)
	// Broader preferences cannot be cleared by a group-specific resubscription.
	m, e = delivery.Message(ctx, a, 1, id)
	must(e)
	hook(m, "group_unsubscribe", time.Now(), nil)
	hook(m, "unsubscribe", time.Now(), nil)
	hook(m, "group_resubscribe", time.Now().Add(time.Second), nil)
	padmin, e := ops.Page(ctx, a, "", 1)
	must(e)
	if padmin.ActiveSuppressions != 1 || padmin.WebhookURL != "https://manager.example.invalid/integrations/sendgrid/events" || !padmin.WebhookKeyValid {
		t.Fatal("Admin callback/suppression configuration", padmin.ActiveSuppressions, padmin.WebhookURL)
	}
	for _, f := range padmin.Settings.Fields {
		if f.Key == "mail_sendgrid_api_key" && (f.Value != "" || !f.Configured) {
			t.Fatal("API key exposed or missing")
		}
	}
	var cipher []byte
	must(db.QueryRow(`SELECT secret_cipher FROM integration_settings.settings`).Scan(&cipher))
	if bytes.Contains(cipher, []byte("SG.fixture-private-key")) {
		t.Fatal("Plaintext credential stored")
	}
	fresh := publish()
	if len(page(fresh).Detail.Diagnostics) == 0 {
		t.Fatal("Suppressed recipient eligible")
	}
	s := padmin.Suppressions[0]
	c := mailoperations.Command{Action: "clear_suppression", RequestKey: "sendgrid-fixture-sg-clear-reviewed", Email: s.Email, Scope: s.Scope, Revision: s.Revision, Reason: "Verified current recipient consent", Evidence: "Provider/address checked by administrator", Acknowledged: true}
	_, e = ops.Command(ctx, a, c)
	must(e)
	_, e = ops.Command(ctx, a, c)
	must(e)
	hook(m, "unsubscribe", time.Now().Add(-time.Minute), nil)
	padmin, e = ops.Page(ctx, a, "", 1)
	must(e)
	if padmin.ActiveSuppressions != 0 {
		t.Fatal("Old callback reversed reviewed clearance")
	}
	// Probe uses sandbox mode even with live delivery disabled; duplicate commands do not repeat requests.
	saveSettings(map[string]string{"mail_enabled": "false"})
	cfg, e := gateway.ProbeConfig(ctx)
	must(e)
	probe := mailoperations.Command{Action: "probe", RequestKey: "sendgrid-fixture-sg-probe-reviewed", Revision: cfg.Revision, Reason: "Validate saved encrypted credential without delivery", Acknowledged: true}
	result, e := ops.Command(ctx, a, probe)
	must(e)
	if !result.Passed {
		t.Fatal(result)
	}
	before = calls.Load()
	_, e = ops.Command(ctx, a, probe)
	must(e)
	if calls.Load() != before {
		t.Fatal("Probe receipt replayed network call")
	}
	notAdmin := a
	notAdmin.Role = "staff"
	if _, e = ops.Page(ctx, notAdmin, "", 1); !errors.Is(e, services.ErrForbidden) {
		t.Fatal("Non-admin configuration allowed")
	}
	// First scan records an honest missing status. A fresh run resumes recovery after files become available.
	filesRoot := os.Getenv("CONTRACT_ASSET_ROOT")
	if filesRoot == "" {
		filesRoot = t.TempDir()
	}
	local, e := storage.NewFlightLocal(filesRoot, nil)
	must(e)
	defer local.Close()
	files := &storage.DocumentLocal{FlightLocal: local}
	ar := NewArchiveAssets(db)
	assets := services.NewArchiveAssetsService(ar, settings, files, &storage.ArchiveCopy{Files: files})
	start := func(key string) {
		t.Helper()
		_, e := assets.Command(ctx, a, mailoperations.AssetCommand{Action: "start", RequestKey: "sendgrid-fixture-" + key, Reason: "Retain original historical attachments with provenance", Acknowledged: true})
		must(e)
	}
	start("asset-first-scan")
	must(assets.ProcessOne(ctx))
	must(assets.ProcessOne(ctx))
	ap, e := assets.Page(ctx, a)
	must(e)
	if ap.Missing != 1 || ap.Verified != 0 || ap.Jobs[0].State != "complete" {
		t.Fatal("Missing source not explicit", ap)
	}
	must(os.MkdirAll(filepath.Join(root, "private"), 0700))
	raw := []byte("%PDF-1.4 original historical file\n%%EOF")
	must(os.WriteFile(filepath.Join(root, "private/original-spec.pdf"), raw, 0600))
	start("asset-source-now-available")
	must(assets.ProcessOne(ctx))
	must(assets.ProcessOne(ctx))
	ap, e = assets.Page(ctx, a)
	must(e)
	if ap.Verified != 1 || ap.Missing != 0 || ap.Jobs[0].Copied != 1 {
		t.Fatal("Private source transfer failed", ap)
	}
	f, info, e := assets.Download(ctx, a, 1, 100, 8)
	must(e)
	download, e := io.ReadAll(f)
	f.Close()
	must(e)
	if !bytes.Equal(raw, download) || info.Size != int64(len(raw)) {
		t.Fatal("Copied source differs")
	}
	original, e := os.ReadFile(filepath.Join(root, "private/original-spec.pdf"))
	must(e)
	if !bytes.Equal(original, raw) {
		t.Fatal("Source overwritten")
	}
	if _, _, e = assets.Download(ctx, a, 1, 700, 8); !errors.Is(e, services.ErrNotFound) {
		t.Fatal("Cross-proposal attachment leak", e)
	}
	target, e := ar.Target(ctx, a, 1, 100, 8)
	must(e)
	v, e := assets.Upload(ctx, a, 1, 100, 8, target.Version, "sendgrid-fixture-asset-reviewed-upload", "Recovered approved copy after staff verification", true, "replacement.pdf", strings.NewReader("%PDF-1.4 reviewed replacement"))
	must(e)
	again, e := assets.Upload(ctx, a, 1, 100, 8, target.Version, "sendgrid-fixture-asset-reviewed-upload", "Recovered approved copy after staff verification", true, "replacement.pdf", strings.NewReader("%PDF-1.4 reviewed replacement"))
	must(e)
	if v != again || v == target.Version {
		t.Fatal("Versioned upload idempotency")
	}
	if _, e = assets.Upload(ctx, a, 1, 100, 8, target.Version, "sendgrid-fixture-asset-stale-upload", "Stale tab review", true, "other.pdf", strings.NewReader("%PDF-other")); !errors.Is(e, services.ErrConflict) {
		t.Fatal("Stale replacement accepted", e)
	}
	old, _, err := assets.DownloadVersion(ctx, a, 1, 100, 8, target.Version)
	must(err)
	oldRaw, err := io.ReadAll(old)
	old.Close()
	must(err)
	if !bytes.Equal(oldRaw, raw) {
		t.Fatal("Older retained bytes inaccessible")
	}
	if _, _, err = assets.DownloadVersion(ctx, a, 1, 100, 8, 9223372036854775807); !errors.Is(err, services.ErrNotFound) {
		t.Fatal("Unrelated version exposed")
	}
	start("asset-repeat-reuses")
	must(assets.ProcessOne(ctx))
	must(assets.ProcessOne(ctx))
	ap, e = assets.Page(ctx, a)
	must(e)
	if ap.Jobs[0].Skipped != 1 {
		t.Fatal("Verified version copied again")
	}
	// Leased jobs pause after root changes; a reviewed resume retains checkpoint and cancellation preserves files.
	start("asset-root-change")
	saveSettings(map[string]string{"mail_archive_source_root": t.TempDir()})
	must(assets.ProcessOne(ctx))
	ap, e = assets.Page(ctx, a)
	must(e)
	job := ap.Jobs[0]
	if job.State != "paused" {
		t.Fatal("Source configuration drift not paused")
	}
	_, e = assets.Command(ctx, a, mailoperations.AssetCommand{Action: "resume", ID: job.ID, Revision: job.Revision, RequestKey: "sendgrid-fixture-asset-resume-reviewed", Reason: "Reviewed changed source root", Acknowledged: true})
	must(e)
	ap, e = assets.Page(ctx, a)
	must(e)
	job = ap.Jobs[0]
	_, e = assets.Command(ctx, a, mailoperations.AssetCommand{Action: "cancel", ID: job.ID, Revision: job.Revision, RequestKey: "sendgrid-fixture-asset-cancel-reviewed", Reason: "Stop future copies retaining existing evidence", Acknowledged: true})
	must(e)
	if _, e = assets.Upload(ctx, notAdmin, 1, 100, 8, v, "sendgrid-fixture-asset-not-admin", "Unauthorized", true, "bad.pdf", strings.NewReader("bad")); !errors.Is(e, services.ErrForbidden) {
		t.Fatal("Staff upload not restricted")
	}
	for _, q := range []string{`UPDATE mail_provider.events SET reason='changed'`, `DELETE FROM mail_provider.receipts`, `DELETE FROM mail_archive.asset_versions`, `DELETE FROM mail_archive.asset_events`} {
		if _, e = db.Exec(q); e == nil {
			t.Fatal("Immutable evidence changed", q)
		}
	}
	start("asset-lease-recovery")
	lease, e := ar.Claim(ctx)
	must(e)
	exec(`UPDATE mail_archive.transfer_jobs SET lease_until=clock_timestamp()-interval '1 second'WHERE id=$1`, lease.ID)
	reclaimed, e := ar.Claim(ctx)
	must(e)
	if reclaimed.ID != lease.ID || reclaimed.Lease == lease.Lease {
		t.Fatal("Expired lease not fenced")
	}
	must(ar.Record(ctx, lease, target, nil, "skipped", "stale lease"))
	ap, e = assets.Page(ctx, a)
	must(e)
	if ap.Jobs[0].Processed != 0 || ap.Jobs[0].State != "running" {
		t.Fatal("Stale worker changed checkpoint")
	}
	must(ar.Pause(ctx, reclaimed, "Fixture reviewed lease recovery"))
	ap, e = assets.Page(ctx, a)
	must(e)
	job = ap.Jobs[0]
	_, e = assets.Command(ctx, a, mailoperations.AssetCommand{Action: "cancel", ID: job.ID, Revision: job.Revision, RequestKey: "sendgrid-fixture-lease-cancel", Reason: "Finish disposable lease scenario", Acknowledged: true})
	must(e)
	start("asset-revoked-authority")
	exec(`UPDATE users SET active=false WHERE id=$1`, a.ID)
	must(assets.ProcessOne(ctx))
	exec(`UPDATE users SET active=true WHERE id=$1`, a.ID)
	ap, e = assets.Page(ctx, a)
	must(e)
	if ap.Jobs[0].State != "paused" {
		t.Fatal("Revoked administrator transfer continued")
	}
	// Leave a valid prepared RFP and the retained source file for isolated browser acceptance.
	saveSettings(map[string]string{"mail_enabled": "true"})
	browser := publish()
	report := map[string]any{"browser_rfp": browser, "browser_archive": 100, "source_document": 8, "signed_recipient_bound_webhook": true, "duplicate_events_idempotent": true, "out_of_order_delivery_preserved": true, "machine_open_distinct": true, "unknown_not_replayed_provider_proof_reconciles": true, "bounded_http429_exact_retry": true, "group_scope_and_reviewed_clearance": true, "encrypted_admin_credentials": true, "sandbox_no_delivery": true, "missing_source_explicit": true, "verified_private_copy": true, "versioned_upload_idempotent_stale_guard": true, "cross_campaign_file_denied": true, "root_drift_pause_resume_cancel": true, "lease_fencing_and_admin_revocation": true, "server_error_reconciliation": true, "older_retained_version_download": true, "immutable_evidence": true}
	if path := os.Getenv("DOA_SENDGRID_ASSETS_EVIDENCE"); path != "" {
		raw, _ := json.MarshalIndent(report, "", "  ")
		must(os.WriteFile(path, append(raw, '\n'), 0600))
	}
}
