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
	"os"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
)

func TestRealVendorNotes(t *testing.T) {
	if os.Getenv("DOA_ALLOW_VENDOR_NOTE_MUTATIONS") != "1" {
		t.Skip("run scripts/verify_vendor_notes.py")
	}
	db, e := sql.Open("postgres", os.Getenv("DOA_TEST_DATABASE_DSN"))
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	var name string
	if e = db.QueryRow(`SELECT current_database()`).Scan(&name); e != nil || !strings.HasPrefix(name, "doamanager_slice_test_") {
		t.Fatal("disposable database only", e)
	}
	ctx := context.Background()
	report, e := migration.VerifyVendorNotes(ctx, db)
	if e != nil || report.Differences != 0 || report.SourceRows < 26000 {
		t.Fatal("source notes lost", e, report)
	}
	accounts, e := services.NewAccountService(postgres.NewAccounts(db))
	if e != nil {
		t.Fatal(e)
	}
	staff, e := accounts.Authenticate(ctx, os.Getenv("DOA_BROWSER_STAFF_EMAIL"), os.Getenv("DOA_BROWSER_STAFF_PASSWORD"))
	if e != nil {
		t.Fatal(e)
	}
	campaign, _ := strconv.ParseInt(os.Getenv("DOA_RFP_CAMPAIGN"), 10, 64)
	company, _ := strconv.ParseInt(os.Getenv("DOA_RFP_COMPANY"), 10, 64)
	svc := services.NewVendorNoteService(postgres.NewVendorNotes(db))
	var expected []int64
	raw, e := os.ReadFile(os.Getenv("DOA_VENDOR_NOTE_EXPECTED"))
	if e != nil {
		t.Fatal(e)
	}
	if e = json.Unmarshal(raw, &expected); e != nil {
		t.Fatal(e)
	}
	actual := []int64{}
	var legacy models.VendorNote
	for page := 1; ; page++ {
		d, e := svc.List(ctx, staff, 29414, 0, models.VendorNoteFilter{Page: page, PageSize: 25})
		if e != nil {
			t.Fatal(e)
		}
		for _, n := range d.Items {
			if n.LegacyID != nil {
				actual = append(actual, *n.LegacyID)
				legacy = n
			}
		}
		if len(d.Items) < 25 {
			break
		}
	}
	sort.Slice(actual, func(i, j int) bool { return actual[i] < actual[j] })
	sort.Slice(expected, func(i, j int) bool { return expected[i] < expected[j] })
	if !reflect.DeepEqual(actual, expected) {
		t.Fatal("original PHP active-company predicate differs")
	}
	var count int64
	var captures int64
	if e = db.QueryRow(`SELECT coalesce(sum((btrim(note)<>'')::integer+(outcome='declined' AND btrim(decline_reason)<>'')::integer),0) FROM rfp.submissions`).Scan(&count); e != nil {
		t.Fatal(e)
	}
	if e = db.QueryRow(`SELECT count(*) FROM vendor_notes.records WHERE submission_id IS NOT NULL`).Scan(&captures); e != nil || captures != count || captures == 0 {
		t.Fatal("RFP note capture omitted or duplicated", e, count, captures)
	}
	counter := 0
	key := func() string { counter++; return "vendor-note-verification-0123456789-" + strconv.Itoa(counter) }
	original := legacy.Body
	sourceDate := legacy.SourceDate
	corrected, e := svc.Change(ctx, staff, 29414, legacy.ID, "correct", models.VendorNoteChange{Revision: legacy.Revision, RequestKey: key(), Body: "<p>Reviewed vendor clarification</p><script>unsafe()</script>", Reason: "Original source wording reviewed"})
	if e != nil || strings.Contains(corrected.Body, "<script>") || corrected.SourceDate != sourceDate || corrected.Author != legacy.Author {
		t.Fatal("correction lost provenance", e)
	}
	detail, e := svc.Detail(ctx, staff, 29414, 0, legacy.ID, 1)
	if e != nil || len(detail.History.Items) != 1 {
		t.Fatal(e)
	}
	var originalFields map[string]any
	if e = json.Unmarshal(detail.Detail.Source, &originalFields); e != nil || originalFields["note"] != original {
		t.Fatal("source note rewritten", e)
	}
	noop, e := svc.Change(ctx, staff, 29414, legacy.ID, "correct", models.VendorNoteChange{Revision: corrected.Revision, RequestKey: key(), Body: corrected.Body, Reason: "No change"})
	if e != nil || noop.Revision != corrected.Revision {
		t.Fatal("no-op advanced revision", e)
	}
	// Concurrent corrections admit one new revision.
	var wg sync.WaitGroup
	results := make(chan error, 2)
	for i := 0; i < 2; i++ {
		change := models.VendorNoteChange{Revision: corrected.Revision, RequestKey: key(), Body: "Concurrent clarification " + strconv.Itoa(i), Reason: "Concurrent review"}
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, e := svc.Change(ctx, staff, 29414, legacy.ID, "correct", change)
			results <- e
		}()
	}
	wg.Wait()
	close(results)
	ok, conflict := 0, 0
	for e := range results {
		if e == nil {
			ok++
		} else if errors.Is(e, services.ErrConflict) {
			conflict++
		} else {
			t.Fatal(e)
		}
	}
	if ok != 1 || conflict != 1 {
		t.Fatal("concurrent corrections not guarded")
	}
	if _, e = svc.Detail(ctx, staff, campaign, 0, legacy.ID, 1); !errors.Is(e, services.ErrNotFound) {
		t.Fatal("cross-campaign note exposed", e)
	}
	// Internal staff annotations remain outside the vendor-visible predicate.
	internalChange := models.VendorNoteChange{VendorID: company, Body: "<p>Private staff-only vendor review</p>", RequestKey: key()}
	internal, e := svc.Change(ctx, staff, campaign, 0, "create", internalChange)
	if e != nil {
		t.Fatal(e)
	}
	again, e := svc.Change(ctx, staff, campaign, 0, "create", internalChange)
	if e != nil || again.ID != internal.ID {
		t.Fatal("duplicate internal note", e)
	}
	for _, action := range []string{"archive", "restore"} {
		internal, e = svc.Change(ctx, staff, campaign, internal.ID, action, models.VendorNoteChange{Revision: internal.Revision, RequestKey: key(), Reason: "Review staff list organization"})
		if e != nil {
			t.Fatal(e)
		}
	}
	var vendor models.StaffProfile
	vendor.Role = "vendor"
	var membership int64
	if e = db.QueryRow(`SELECT u.id,u.auth_version,m.id FROM users u JOIN portal.memberships m ON m.account_id=u.id WHERE m.company_id=$1 AND m.state='active' ORDER BY m.id LIMIT 1`, company).Scan(&vendor.ID, &vendor.AuthVersion, &membership); e != nil {
		t.Fatal(e)
	}
	listed, e := svc.List(ctx, vendor, campaign, company, models.VendorNoteFilter{})
	if e != nil {
		t.Fatal(e)
	}
	for _, n := range listed.Items {
		if n.Visibility != "vendor" || n.VendorID != company || n.SourceUserID != nil || n.LegacyID != nil || n.Source != nil {
			t.Fatal("vendor received private evidence")
		}
	}
	if _, e = svc.Detail(ctx, vendor, campaign, company, internal.ID, 1); !errors.Is(e, services.ErrNotFound) {
		t.Fatal("internal note exposed", e)
	}
	if _, e = svc.List(ctx, vendor, campaign, company+1, models.VendorNoteFilter{}); !errors.Is(e, services.ErrForbidden) {
		t.Fatal("cross-company notes", e)
	}
	if _, e = svc.Change(ctx, vendor, campaign, internal.ID, "correct", models.VendorNoteChange{Revision: internal.Revision, RequestKey: key(), Body: "Attempt", Reason: "Attempt"}); !errors.Is(e, services.ErrForbidden) {
		t.Fatal("vendor changed staff evidence", e)
	}
	// Capture failure rolls back the entire real RFP submission.
	rfps := services.NewRFPService(postgres.NewRFPs(db))
	var request int64
	if e = db.QueryRow(`SELECT id FROM rfp.requests WHERE campaign_id=$1 AND company_id=$2`, campaign, company).Scan(&request); e != nil {
		t.Fatal(e)
	}
	work, e := rfps.Workspace(ctx, vendor, company, request, "", 1)
	if e != nil {
		t.Fatal(e)
	}
	changed, e := rfps.Save(ctx, vendor, company, request, models.RFPEdit{Revision: work.Request.Revision, Note: "Capture should roll back"})
	if e != nil {
		t.Fatal(e)
	}
	var before int
	if e = db.QueryRow(`SELECT count(*) FROM rfp.submissions WHERE request_id=$1`, request).Scan(&before); e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec(`ALTER TABLE vendor_notes.records ADD CONSTRAINT fixture_capture_reject CHECK(body<>'Capture should roll back') NOT VALID`); e != nil {
		t.Fatal(e)
	}
	_, failure := rfps.Submit(ctx, vendor, company, request, models.RFPSubmit{Revision: changed.Revision, Confirmed: true})
	if _, e = db.Exec(`ALTER TABLE vendor_notes.records DROP CONSTRAINT fixture_capture_reject`); e != nil {
		t.Fatal(e)
	}
	var after int
	if e = db.QueryRow(`SELECT count(*) FROM rfp.submissions WHERE request_id=$1`, request).Scan(&after); e != nil || failure == nil || after != before {
		t.Fatal("partial RFP submission after note failure", e, failure)
	}
	saved, e := rfps.Save(ctx, vendor, company, request, models.RFPEdit{Revision: changed.Revision, Note: "Vendor follow-up with <b>literal text</b>"})
	if e != nil {
		t.Fatal(e)
	}
	submitted, e := rfps.Submit(ctx, vendor, company, request, models.RFPSubmit{Revision: saved.Revision, Confirmed: true})
	if e != nil {
		t.Fatal(e)
	}
	var noteID, receiptID int64
	var originalReceipt string
	if e = db.QueryRow(`SELECT n.id,n.submission_id,s.note FROM vendor_notes.records n JOIN rfp.submissions s ON s.id=n.submission_id WHERE s.request_id=$1 AND n.origin='response' ORDER BY s.id DESC LIMIT 1`, request).Scan(&noteID, &receiptID, &originalReceipt); e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec(`SELECT vendor_notes.capture_submission($1)`, receiptID); e != nil {
		t.Fatal(e)
	}
	var receiptNotes int
	if e = db.QueryRow(`SELECT count(*) FROM vendor_notes.records WHERE submission_id=$1 AND origin='response'`, receiptID).Scan(&receiptNotes); e != nil || receiptNotes != 1 {
		t.Fatal("receipt projected twice", e)
	}
	native, e := svc.Detail(ctx, staff, campaign, 0, noteID, 1)
	if e != nil || native.Detail.Format != "plain" || native.Detail.Body != originalReceipt {
		t.Fatal("plain response note altered", e)
	}
	edited, e := svc.Change(ctx, staff, campaign, noteID, "correct", models.VendorNoteChange{Revision: 1, RequestKey: key(), Body: "<p>Staff clarified a vendor response</p>", Reason: "Confirming receipt wording"})
	if e != nil {
		t.Fatal(e)
	}
	var retained string
	if e = db.QueryRow(`SELECT note FROM rfp.submissions WHERE id=$1`, receiptID).Scan(&retained); e != nil || retained != originalReceipt {
		t.Fatal("correction rewrote immutable quote receipt", e)
	}
	archived, e := svc.Change(ctx, staff, campaign, noteID, "archive", models.VendorNoteChange{Revision: edited.Revision, RequestKey: key(), Reason: "Filed reviewed response"})
	if e != nil {
		t.Fatal(e)
	}
	if _, e = svc.Detail(ctx, vendor, campaign, company, noteID, 1); e != nil {
		t.Fatal("staff archive erased vendor evidence", e)
	}
	if _, e = svc.Change(ctx, staff, campaign, noteID, "restore", models.VendorNoteChange{Revision: archived.Revision, RequestKey: key(), Reason: "Restore browser review"}); e != nil {
		t.Fatal(e)
	}
	if _, e = rfps.Transition(ctx, staff, company, request, models.RFPTransition{Revision: submitted.Revision, Action: "reopen", Reason: "Leave disposable request open for browser checks"}); e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec(`UPDATE portal.memberships SET state='revoked' WHERE id=$1`, membership); e != nil {
		t.Fatal(e)
	}
	if _, e = svc.List(ctx, vendor, campaign, company, models.VendorNoteFilter{}); !errors.Is(e, services.ErrForbidden) {
		t.Fatal("revoked member read notes", e)
	}
	if _, e = db.Exec(`UPDATE portal.memberships SET state='active' WHERE id=$1`, membership); e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec(`UPDATE vendor_notes.source SET data='{}' WHERE source_id=$1`, *legacy.LegacyID); e == nil {
		t.Fatal("source note evidence mutable")
	}
	if _, e = db.Exec(`UPDATE vendor_notes.records SET vendor_id=vendor_id+1 WHERE id=$1`, noteID); e == nil {
		t.Fatal("note ownership mutable")
	}
	evidence := map[string]any{"source_rows": report.SourceRows, "canonical_rows": report.CanonicalRows, "untouched_field_differences": report.Differences, "php_predicate_ids_compared": len(expected), "request_id": request, "vendor_id": company, "native_note_id": noteID, "internal_note_id": internal.ID, "submission_notes_captured": count, "tested": "source metadata/body equality, PHP active-company list, corrections/provenance, no-op/stale/concurrent commands, internal visibility, RFP atomic capture/rollback/replay and immutable receipts, archive/restore, scoped vendor access and revocation"}
	out, _ := json.MarshalIndent(evidence, "", "  ")
	if e = os.WriteFile(os.Getenv("DOA_VENDOR_NOTE_EVIDENCE"), out, 0600); e != nil {
		t.Fatal(e)
	}
}
