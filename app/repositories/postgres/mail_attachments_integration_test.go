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
	"gohst/app/integrations/sendgrid"
	"gohst/app/maildelivery"
	"gohst/app/models"
	"gohst/app/services"
	"gohst/app/storage"
	"gohst/app/testsupport/smtpfixture"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

func TestMailAttachments(t *testing.T) {
	if os.Getenv("DOA_CONFIRMATIONS_TEST_DSN") == "" {
		t.Skip("Run scripts/verify_mail_attachments.py")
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
	p, e := settings.Page(ctx, a)
	must(e)
	_, e = settings.Save(ctx, a, integrationconfig.Command{RequestKey: "attachments-fixture-relay-settings", Revision: p.Revision, Values: map[string]string{"mail_provider": "smtp", "mail_port": relay.Port()}})
	must(e)
	root := os.Getenv("CONTRACT_ASSET_ROOT")
	if root == "" {
		root = t.TempDir()
	}
	local, e := storage.NewFlightLocal(root, nil)
	must(e)
	defer local.Close()
	files := &storage.DocumentLocal{FlightLocal: local}
	docs := services.NewDocumentService(NewDocuments(db), files)
	attachmentRepo := NewMailAttachments(db)
	attachments := services.NewMailAttachmentsService(attachmentRepo, files, docs)
	smtp := &confirmationsmtp.Client{Settings: settings, Development: true, AppURL: "https://vendor.example.invalid"}
	delivery := services.NewMailDeliveryService(NewMailDelivery(db), smtp).WithAttachments(attachments)
	rfps := services.NewRFPService(NewRFPs(db))
	serial := 0
	key := func() string { serial++; return fmt.Sprintf("mail-attachments-fixture-%d", serial) }
	publish := func() int64 {
		t.Helper()
		var rev int64
		must(db.QueryRow(`SELECT revision FROM rfp.requests WHERE campaign_id=1 AND company_id=1`).Scan(&rev))
		q, e := rfps.Create(ctx, a, 1, 1, models.RFPCreate{Revision: rev, ContactIDs: []int64{10}, Subject: "RFP with exact attachment versions", Message: "Please review the attached specifications and respond at {PORTAL_LINK}"})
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
	selection := func(id int64, refs []maildelivery.Attachment) maildelivery.AttachmentCommand {
		t.Helper()
		p, e := attachments.Page(ctx, a, 1, id, maildelivery.AttachmentQuery{})
		must(e)
		return maildelivery.AttachmentCommand{Revision: p.Revision, RequestKey: key(), Reason: "Review exact file versions for this captured vendor recipient", Acknowledged: true, Files: refs}
	}
	preview := func(id int64, retries int) (maildelivery.Command, maildelivery.Response) {
		t.Helper()
		n := page(id).Detail
		cmd := maildelivery.Command{Action: "send", Preview: true, RequestKey: key(), Reason: "Review captured vendor and exact files", Acknowledged: true, RetryLimit: retries, Targets: []maildelivery.Target{{ID: id, Revision: n.Revision, Proof: n.Proof}}}
		out, e := delivery.Command(ctx, a, 1, cmd)
		must(e)
		return cmd, out
	}
	save := func(cmd maildelivery.Command, out maildelivery.Response) {
		t.Helper()
		cmd.Preview = false
		cmd.ReviewToken = out.Review.Token
		_, e := delivery.Command(ctx, a, 1, cmd)
		must(e)
	}
	id := publish()
	raw := []byte("%PDF-1.4 original specification\n%%EOF")
	doc, e := attachments.Upload(ctx, a, 1, id, key(), "Vendor specification", true, "specification.pdf", bytes.NewReader(raw))
	must(e)
	doc2, e := attachments.Upload(ctx, a, 1, id, key(), "Public locations", true, "locations.csv", strings.NewReader("location,city\n1,Miami\n"))
	must(e)
	other, e := attachments.Upload(ctx, a, 1, id, key(), "Different vendor private file", true, "other.pdf", strings.NewReader("private other vendor"))
	must(e)
	exec(`UPDATE documents.links SET is_deleted=true WHERE document_id=$1`, other.ID)
	exec(`INSERT INTO documents.links(document_id,owner_type,owner_id,vendor_id)VALUES($1,6,1,2)`, other.ID)
	ap, e := attachments.Page(ctx, a, 1, id, maildelivery.AttachmentQuery{})
	must(e)
	find := func(document int64) maildelivery.Attachment {
		t.Helper()
		for _, f := range ap.Candidates {
			if f.DocumentID == document {
				return f
			}
		}
		t.Fatal("Missing expected candidate", document)
		return maildelivery.Attachment{}
	}
	f1, f2 := find(doc.ID), find(doc2.ID)
	for _, f := range ap.Candidates {
		if f.DocumentID == other.ID {
			t.Fatal("Other vendor document exposed")
		}
	}
	cmd := selection(id, []maildelivery.Attachment{f2, f1})
	revision, e := attachments.Save(ctx, a, 1, id, cmd)
	must(e)
	again, e := attachments.Save(ctx, a, 1, id, cmd)
	must(e)
	if revision != again {
		t.Fatal("Selection receipt not idempotent")
	}
	stale := cmd
	stale.RequestKey = key()
	if _, e = attachments.Save(ctx, a, 1, id, stale); !errors.Is(e, services.ErrConflict) {
		t.Fatal("Stale draft accepted", e)
	}
	duplicate := selection(id, []maildelivery.Attachment{f1, f1})
	if _, e = attachments.Save(ctx, a, 1, id, duplicate); e == nil {
		t.Fatal("Duplicate attachment accepted")
	}
	forged := f1
	forged.LinkID = 9223372036854775807
	if _, e = attachments.Save(ctx, a, 1, id, selection(id, []maildelivery.Attachment{forged})); !errors.Is(e, services.ErrForbidden) {
		t.Fatal("Unscoped file accepted", e)
	}
	first, review := preview(id, 1)
	if !maildelivery.SameAttachments(review.Review.Rows[0].Content.Attachments, []maildelivery.Attachment{f2, f1}) {
		t.Fatal("Review omitted ordered attachment evidence")
	}
	changed := selection(id, []maildelivery.Attachment{f1})
	_, e = attachments.Save(ctx, a, 1, id, changed)
	must(e)
	first.Preview = false
	first.ReviewToken = review.Review.Token
	if _, e = delivery.Command(ctx, a, 1, first); !errors.Is(e, services.ErrConflict) {
		t.Fatal("Stale preview sent changed attachment list", e)
	}
	// Missing/corrupt physical content cannot pass approval; catalog metadata alone is insufficient.
	path := filepath.Join(root, strings.TrimPrefix(f1.StorageKey, "native/"))
	must(os.Remove(path))
	n := page(id).Detail
	attempt := maildelivery.Command{Action: "send", Preview: true, RequestKey: key(), Reason: "Missing attachment review", Acknowledged: true, Targets: []maildelivery.Target{{ID: id, Revision: n.Revision, Proof: n.Proof}}}
	if _, e = delivery.Command(ctx, a, 1, attempt); e == nil {
		t.Fatal("Missing source bytes approved")
	}
	must(os.WriteFile(path, []byte("corrupt"), 0600))
	if _, e = delivery.Command(ctx, a, 1, attempt); e == nil {
		t.Fatal("Corrupt source approved")
	}
	must(os.WriteFile(path, raw, 0600))
	first, review = preview(id, 1)
	save(first, review)
	m, e := delivery.Message(ctx, a, 1, id)
	must(e)
	if len(m.Attachments) != 1 {
		t.Fatal("Captured attachment missing")
	}
	_, retained, e := delivery.CapturedAttachment(ctx, a, 1, id, f1.FileID)
	must(e)
	if !bytes.Equal(retained, raw) {
		t.Fatal("Captured attachment bytes changed")
	}
	if _, e = db.Exec(`UPDATE mail_queue.attachment_sets SET reason='changed' WHERE notice_id=$1`, id); e == nil {
		t.Fatal("Retained attachment set mutable directly")
	}
	if _, e = attachments.Save(ctx, a, 1, id, selection(id, nil)); e == nil {
		t.Fatal("Approved attachment selection editable")
	}
	relay.Mode("reject_after_body")
	must(delivery.ProcessOne(ctx))
	if page(id).Detail.State != "scheduled" {
		t.Fatal("Attachment retry not bounded")
	}
	exec(`UPDATE confirmation.deliveries SET available_at=clock_timestamp()-interval '1 second',revision=revision+1 WHERE notice_id=$1`, id)
	relay.Mode("accept")
	must(delivery.ProcessOne(ctx))
	if page(id).Detail.State != "accepted" {
		t.Fatal("Exact attachment retry failed")
	}
	observed := relay.Messages()
	normalized := bytes.ReplaceAll(m.MIME, []byte("\r\n"), []byte("\n"))
	if len(observed) != 2 || !bytes.Equal(observed[0], normalized) || !bytes.Equal(observed[1], normalized) {
		t.Fatal("SMTP received different retained MIME")
	}
	// Replacing/deleting original catalog content cannot rewrite issued bytes, and is visible in history.
	_, e = docs.Change(ctx, a, 1, 0, doc.ID, "update", models.DocumentChange{Revision: doc.Revision, RequestKey: key(), Title: "New current specification"}, "new.pdf", strings.NewReader("%PDF-1.4 newer current file"))
	must(e)
	_, retained, e = delivery.CapturedAttachment(ctx, a, 1, id, f1.FileID)
	must(e)
	if !bytes.Equal(retained, raw) {
		t.Fatal("Current file replaced historical bytes")
	}
	id = publish()
	ap, e = attachments.Page(ctx, a, 1, id, maildelivery.AttachmentQuery{})
	must(e)
	f1 = find(doc.ID)
	_, e = attachments.Save(ctx, a, 1, id, selection(id, []maildelivery.Attachment{f1}))
	must(e)
	first, review = preview(id, 0)
	save(first, review)
	exec(`UPDATE documents.links SET is_deleted=true WHERE id=$1`, f1.LinkID)
	before := len(relay.Messages())
	must(delivery.ProcessOne(ctx))
	if page(id).Detail.State != "blocked" || len(relay.Messages()) != before {
		t.Fatal("Revoked attachment link dispatched")
	}
	exec(`UPDATE documents.links SET is_deleted=false WHERE id=$1`, f1.LinkID)
	// SendGrid receives the same decoded file bytes; actual request/response stays on a local HTTP fixture.
	p, e = settings.Page(ctx, a)
	must(e)
	_, e = settings.Save(ctx, a, integrationconfig.Command{RequestKey: key(), Revision: p.Revision, Values: map[string]string{"mail_provider": "sendgrid"}, Secrets: map[string]string{"mail_sendgrid_api_key": "SG.local-attachment-fixture"}})
	must(e)
	var requests atomic.Int32
	var payload []byte
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		payload = raw
		requests.Add(1)
		w.WriteHeader(202)
	}))
	defer provider.Close()
	sg := &sendgrid.Client{Settings: settings, SMTP: smtp, BaseURL: provider.URL, Fixture: true}
	sgDelivery := services.NewMailDeliveryService(NewMailDelivery(db), sg).WithAttachments(attachments)
	id = publish()
	ap, e = attachments.Page(ctx, a, 1, id, maildelivery.AttachmentQuery{})
	must(e)
	f1 = find(doc.ID)
	_, e = attachments.Save(ctx, a, 1, id, selection(id, []maildelivery.Attachment{f1}))
	must(e)
	n = page(id).Detail
	sgCmd := maildelivery.Command{Action: "send", Preview: true, RequestKey: key(), Reason: "Review exact API attachments", Acknowledged: true, Targets: []maildelivery.Target{{ID: id, Revision: n.Revision, Proof: n.Proof}}}
	sgReview, e := sgDelivery.Command(ctx, a, 1, sgCmd)
	must(e)
	sgCmd.Preview = false
	sgCmd.ReviewToken = sgReview.Review.Token
	_, e = sgDelivery.Command(ctx, a, 1, sgCmd)
	must(e)
	must(sgDelivery.ProcessOne(ctx))
	if requests.Load() != 1 {
		t.Fatal("Provider did not receive one exact request")
	}
	sgMessage, e := sgDelivery.Message(ctx, a, 1, id)
	must(e)
	if !bytes.Equal(payload, sgMessage.ProviderRequest) {
		t.Fatal("API request changed")
	}
	var body struct{ Attachments []struct{ Content string } }
	must(json.Unmarshal(payload, &body))
	if len(body.Attachments) != 1 {
		t.Fatal("API attachment missing")
	}
	decoded, e := base64.StdEncoding.DecodeString(body.Attachments[0].Content)
	must(e)
	if maildelivery.Digest(decoded) != f1.Digest {
		t.Fatal("Provider file content differs")
	}
	if _, _, e = sgDelivery.CapturedAttachment(ctx, a, 2, id, f1.FileID); !errors.Is(e, services.ErrNotFound) {
		t.Fatal("Cross campaign download leaked", e)
	}
	vendor := a
	vendor.Role = "vendor"
	if _, e = attachments.Page(ctx, vendor, 1, id, maildelivery.AttachmentQuery{}); !errors.Is(e, services.ErrForbidden) {
		t.Fatal("Vendor entered staff attachment selection")
	}
	if _, e = db.Exec(`DELETE FROM mail_queue.attachment_events`); e == nil {
		t.Fatal("Attachment history mutable")
	}
	// A browser-ready prepared email uses the installed local fixture transport, not this closed provider server.
	p, e = settings.Page(ctx, a)
	must(e)
	_, e = settings.Save(ctx, a, integrationconfig.Command{RequestKey: key(), Revision: p.Revision, Values: map[string]string{"mail_provider": "smtp"}})
	must(e)
	// Concurrent edits serialize on the notice; one stale selection loses without partial writes.
	concurrentID := publish()
	one, two := selection(concurrentID, []maildelivery.Attachment{f1}), selection(concurrentID, []maildelivery.Attachment{f2})
	results := make(chan error, 2)
	var wait sync.WaitGroup
	for _, change := range []maildelivery.AttachmentCommand{one, two} {
		wait.Add(1)
		go func(change maildelivery.AttachmentCommand) {
			defer wait.Done()
			_, err := attachments.Save(ctx, a, 1, concurrentID, change)
			results <- err
		}(change)
	}
	wait.Wait()
	close(results)
	wins, conflicts := 0, 0
	for err := range results {
		if err == nil {
			wins++
		} else if errors.Is(err, services.ErrConflict) {
			conflicts++
		} else {
			t.Fatal(err)
		}
	}
	if wins != 1 || conflicts != 1 {
		t.Fatal("Concurrent selection was not atomic", wins, conflicts)
	}
	// A bounded catalog page searches the whole campaign, rather than only its first page.
	exec(`WITH d AS(INSERT INTO documents.records(data)SELECT jsonb_build_object('title','Catalog fixture '||i)FROM generate_series(1,30)i RETURNING id),f AS(INSERT INTO documents.files(document_id,revision,storage_key,name,mime,size,digest)SELECT id,1,$1,'catalog.pdf','application/pdf',$2,$3 FROM d RETURNING id,document_id),linked AS(INSERT INTO documents.links(document_id,owner_type,owner_id)SELECT document_id,2,1 FROM f)SELECT count(*)FROM f`, f1.StorageKey, f1.Size, f1.Digest)
	exec(`UPDATE documents.records d SET current_file=f.id FROM documents.files f WHERE d.id=f.document_id AND d.current_file IS NULL AND d.data->>'title'LIKE 'Catalog fixture %'`)
	catalogID := publish()
	catalog, e := attachments.Page(ctx, a, 1, catalogID, maildelivery.AttachmentQuery{})
	must(e)
	if len(catalog.Candidates) != 25 || !catalog.More {
		t.Fatal("Catalog not bounded", len(catalog.Candidates), catalog.More)
	}
	secondPage, e := attachments.Page(ctx, a, 1, catalogID, maildelivery.AttachmentQuery{Page: 2})
	must(e)
	if len(secondPage.Candidates) == 0 || secondPage.Candidates[0].FileID == catalog.Candidates[0].FileID {
		t.Fatal("Catalog pagination repeats")
	}
	filtered, e := attachments.Page(ctx, a, 1, catalogID, maildelivery.AttachmentQuery{Query: "Catalog fixture 28"})
	must(e)
	if len(filtered.Candidates) != 1 || filtered.More {
		t.Fatal("Full-set catalog filtering failed")
	}
	browser := publish()
	report := map[string]any{"browser_rfp": browser, "document_id": doc.ID, "file_id": f1.FileID, "versioned_explicit_selection": true, "selection_receipt_and_stale_guards": true, "wrong_vendor_campaign_denied": true, "missing_corrupt_bytes_rejected": true, "ordered_review_file_evidence": true, "selection_frozen_after_approval": true, "exact_smtp_mime_retry": true, "old_bytes_survive_new_version": true, "revoked_link_blocks_dispatch": true, "exact_sendgrid_attachment_bytes": true, "immutable_attributed_history": true, "concurrent_selection_atomic": true, "bounded_catalog_full_set_search": true}
	if path := os.Getenv("DOA_MAIL_ATTACHMENTS_EVIDENCE"); path != "" {
		raw, _ := json.MarshalIndent(report, "", "  ")
		must(os.WriteFile(path, append(raw, '\n'), 0600))
	}
}
