package migration_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"gohst/app/media"
	"gohst/app/models"
	"gohst/app/repositories/postgres"
	"gohst/app/services"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestRealCampaignMedia(t *testing.T) {
	if os.Getenv("DOA_ALLOW_MEDIA_MUTATIONS") != "1" {
		t.Skip("run scripts/verify_campaign_media.py")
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
	var a models.StaffProfile
	a.Role = "admin"
	if e = db.QueryRow(`SELECT id,auth_version FROM users WHERE email='media-verification@example.invalid'`).Scan(&a.ID, &a.AuthVersion); e != nil {
		t.Fatal(e)
	}
	repo := postgres.NewCampaignMedia(db)
	svc := services.NewCampaignMediaService(repo)
	q := models.MediaQuery{Page: 1, PageSize: 25}
	const campaign int64 = 29624
	// Initial effective projection must match every original scalar, duplicate,
	// deletion marker, price and source association in this actual-data fixture.
	var differences int64
	if e = db.QueryRow(`SELECT count(*) FROM((SELECT * FROM readmodel.campaign_media EXCEPT SELECT * FROM readmodel.effective_campaign_media) UNION ALL(SELECT * FROM readmodel.effective_campaign_media EXCEPT SELECT * FROM readmodel.campaign_media)) diff`).Scan(&differences); e != nil || differences != 0 {
		t.Fatal("initial source projection differs", differences, e)
	}
	baseline, e := svc.Browse(ctx, a, campaign, q)
	if e != nil {
		t.Fatal(e)
	}
	if baseline.Selected != 7 {
		t.Fatal("source selected occurrences missing", baseline.Selected)
	}
	var entry models.MediaEntry
	for _, v := range baseline.Entries {
		if v.Board.Active && v.Board.Found {
			entry = v
			break
		}
	}
	if entry.ID == 0 {
		t.Fatal("active source selection missing")
	}
	original := append([]byte{}, entry.Data...)
	for _, state := range []string{"removed", "deleted", "all", "excluded"} {
		f := q
		f.State = state
		if _, e = svc.Browse(ctx, a, campaign, f); e != nil {
			t.Fatal(state, e)
		}
	}
	if _, e = svc.Browse(ctx, models.StaffProfile{ID: a.ID, Role: "vendor", AuthVersion: a.AuthVersion}, campaign, q); !errors.Is(e, services.ErrForbidden) {
		t.Fatal("vendor entered staff pricing", e)
	}
	detail, e := svc.Detail(ctx, a, campaign, entry.ID, 1, 1)
	if e != nil || detail.Detail.ID != entry.ID {
		t.Fatal(e)
	}
	if _, e = svc.Detail(ctx, a, 29631, entry.ID, 1, 1); !errors.Is(e, services.ErrNotFound) {
		t.Fatal("cross-campaign detail visible", e)
	}
	cmd := models.MediaCommand{Action: "update", RequestKey: "media-real-price-verification-0001", Reason: "Actual-source pricing verification", Choices: []models.MediaChoice{{ID: entry.ID, Revision: entry.Revision, Fields: map[string]string{"clientRate": "1250.05", "vendorQuote": "750.12", "agencyCommission": "10", "install": "35", "production": "40", "clientProductionCost": "60", "clientInstallCost": "50", "spots": "0"}}}}
	preview, e := svc.Preview(ctx, a, campaign, cmd)
	if e != nil {
		t.Fatal(e)
	}
	if preview.Rows[0].After.Value("doaProfit") != "374.92" || preview.Rows[0].After.Value("agencyPay") != "125.01" {
		t.Fatal("exact pricing", preview.Rows[0].After.Values)
	}
	before, e := svc.Detail(ctx, a, campaign, entry.ID, 1, 1)
	if e != nil || string(before.Detail.Data) != string(original) {
		t.Fatal("preview mutated source", e)
	}
	cmd = preview.Command
	result, e := svc.Apply(ctx, a, campaign, cmd)
	if e != nil || result.Changed != 1 {
		t.Fatal("save", result, e)
	}
	same, e := svc.Apply(ctx, a, campaign, cmd)
	if e != nil || !same.Replayed {
		t.Fatal("receipt did not dedupe", e)
	}
	changed := cmd
	changed.Reason = "different command"
	if _, e = svc.Apply(ctx, a, campaign, changed); !errors.Is(e, services.ErrConflict) {
		t.Fatal("receipt reused for a different command", e)
	}
	updated, e := svc.Detail(ctx, a, campaign, entry.ID, 1, 1)
	if e != nil {
		t.Fatal(e)
	}
	if updated.Detail.Value("spots") != "1" || updated.Detail.Value("clientRate") != "1250.05" || updated.History.Total != 1 {
		t.Fatal("saved fields/history", updated.Detail.Values)
	}
	var raw []byte
	if e = db.QueryRow(`SELECT r.data FROM legacy.records r JOIN legacy.current_snapshot s ON s.snapshot_id=r.snapshot_id WHERE r.source_table='proposal_billboard' AND r.source_id=$1`, entry.ID).Scan(&raw); e != nil || string(raw) != string(original) {
		t.Fatal("original source overwritten", e)
	}
	if _, e = svc.Apply(ctx, a, campaign, models.MediaCommand{Action: "remove", RequestKey: "media-stale-write-verification", Choices: []models.MediaChoice{{ID: entry.ID, Revision: 0}}}); !errors.Is(e, services.ErrConflict) {
		t.Fatal("stale write accepted", e)
	}
	// Editing Media never rewrites existing assignment rates; explicit matching
	// adopts the current canonical Media price through the shared projection.
	flights := services.NewFlightService(postgres.NewFlights(db))
	seq := 0
	create := func(kind string, flight, creative, source int64, fields map[string]string) models.FlightRecord {
		t.Helper()
		seq++
		v, e := flights.Change(ctx, a, campaign, kind, 0, "created", models.FlightChange{RequestKey: fmt.Sprintf("media-flight-verification-%03d", seq), FlightID: flight, CreativeID: creative, MediaID: source, Fields: fields})
		if e != nil {
			t.Fatal(kind, e)
		}
		return v
	}
	flight := create("flight", 0, 0, 0, map[string]string{"startDate": "2027-01-01", "endDate": "2027-01-28", "isBillable": "1"})
	creative := create("creative", flight.ID, 0, 0, map[string]string{"creativeName": "Media integration verification"})
	assignment := create("assignment", flight.ID, creative.ID, entry.ID, nil)
	// Change the media rate after assignment creation.
	next := models.MediaCommand{Action: "update", RequestKey: "media-after-flight-verification", Choices: []models.MediaChoice{{ID: entry.ID, Revision: updated.Detail.Revision, Fields: map[string]string{"clientRate": "1300.05"}}}}
	if _, e = svc.Apply(ctx, a, campaign, next); e != nil {
		t.Fatal(e)
	}
	var assigned string
	if e = db.QueryRow(`SELECT data->>'periodCost' FROM flights.records WHERE kind='assignment' AND id=$1`, assignment.ID).Scan(&assigned); e != nil || media.Zero(assigned).Cmp(media.Zero("1250.05")) != 0 {
		t.Fatal("media silently changed a flight", assigned, e)
	}
	matched, e := flights.SyncRates(ctx, a, campaign, flight.ID, models.FlightRateChange{Assignments: []models.FlightRateChoice{{ID: assignment.ID, Revision: assignment.Revision}}})
	if e != nil || len(matched) != 1 || media.Zero(matched[0].Value("periodCost")).Cmp(media.Zero("1300.05")) != 0 {
		t.Fatal("explicit rate matching missed native price", e)
	}
	current, e := svc.Detail(ctx, a, campaign, entry.ID, 1, 1)
	if e != nil {
		t.Fatal(e)
	}
	// A stale second row rejects every change in the batch.
	second := baseline.Entries[len(baseline.Entries)-1]
	batch := models.MediaCommand{Action: "remove", RequestKey: "media-atomic-batch-verification", Choices: []models.MediaChoice{{ID: entry.ID, Revision: current.Detail.Revision}, {ID: second.ID, Revision: 999}}}
	if _, e = svc.Apply(ctx, a, campaign, batch); !errors.Is(e, services.ErrConflict) {
		t.Fatal("stale batch accepted", e)
	}
	current, e = svc.Detail(ctx, a, campaign, entry.ID, 1, 1)
	if e != nil || current.Detail.Value("status") != "1" {
		t.Fatal("partial batch persisted", e)
	}
	// Remove with a map-only pin, reselect, soft delete and restore independently.
	command := func(action string, id, revision int64, mapOnly *bool) models.MediaEntry {
		t.Helper()
		seq++
		c := models.MediaCommand{Action: action, RequestKey: fmt.Sprintf("media-transition-verification-%03d", seq), Choices: []models.MediaChoice{{ID: id, Revision: revision}}, LeaveOnMap: mapOnly}
		if _, e = svc.Apply(ctx, a, campaign, c); e != nil {
			t.Fatal(action, e)
		}
		d, e := svc.Detail(ctx, a, campaign, id, 1, 1)
		if e != nil {
			t.Fatal(e)
		}
		return *d.Detail
	}
	yes := true
	removed := command("remove", entry.ID, current.Detail.Revision, &yes)
	if removed.Value("status") != "2" || removed.Value("leaveOnMap") != "1" {
		t.Fatal("map-only removal missing")
	}
	pdfs := postgres.NewCampaignPDFs(db)
	pdf, e := pdfs.Snapshot(ctx, a, campaign, models.CampaignPDFOptions{UseDefaults: true})
	if e != nil {
		t.Fatal(e)
	}
	foundMapOnly := false
	for _, m := range pdf.Markets {
		for _, b := range m.Boards {
			if b.EntryID == entry.ID {
				foundMapOnly = b.MapOnly && !b.Selected
			}
		}
	}
	if !foundMapOnly {
		t.Fatal("PDF did not use native map-only state")
	}
	// Individual one-sheets address the exact active association, even Removed.
	single, e := pdfs.Snapshot(ctx, a, campaign, models.CampaignPDFOptions{EntryID: entry.ID, UseDefaults: true})
	if e != nil || single.Selected != 1 || len(single.Markets) != 1 || len(single.Markets[0].Boards) != 1 || single.Markets[0].Boards[0].EntryID != entry.ID || single.Options.Cover || single.Options.Key || single.Options.MapOnly {
		t.Fatal("individual one-sheet scope", e)
	}
	if _, e = pdfs.Snapshot(ctx, a, 29631, models.CampaignPDFOptions{EntryID: entry.ID, UseDefaults: true}); !errors.Is(e, services.ErrNotFound) {
		t.Fatal("cross-campaign one-sheet visible", e)
	}
	selected := command("select", entry.ID, removed.Revision, nil)
	deleted := command("delete", entry.ID, selected.Revision, nil)
	if deleted.Value("status") != "1" || deleted.Value("rowStatus") != "0" {
		t.Fatal("selection/deletion states conflated")
	}
	restored := command("restore", entry.ID, deleted.Revision, nil)
	if restored.Value("status") != "1" || restored.Value("rowStatus") != "1" {
		t.Fatal("record restoration lost selection")
	}
	// Add current vendor responses using reviewed immutable quote evidence.
	candidates, e := svc.Candidates(ctx, a, 28536, models.MediaQuery{Page: 1, PageSize: 100, Source: "responses", RequestedOnly: true})
	if e != nil {
		t.Fatal(e)
	}
	var candidate models.MediaCandidate
	for _, v := range candidates.Candidates {
		if !v.Excluded && len(v.Existing) == 0 {
			candidate = v
			break
		}
	}
	if candidate.Board.ID == 0 && len(candidates.Candidates) > 0 {
		// This source campaign's positive quotes may already have Media entries.
		// Retire those associations in the disposable fixture, preserving their
		// original rows, to exercise adding the same real immutable quote anew.
		source := candidates.Candidates[0]
		choices := []models.MediaChoice{}
		for _, existing := range source.Existing {
			choices = append(choices, models.MediaChoice{ID: existing.ID, Revision: existing.Revision})
		}
		if len(choices) > 0 {
			if _, err := svc.Apply(ctx, a, 28536, models.MediaCommand{Action: "delete", RequestKey: "media-quote-retire-verification", Choices: choices}); err != nil {
				t.Fatal(err)
			}
		}
		candidates, e = svc.Candidates(ctx, a, 28536, models.MediaQuery{Page: 1, PageSize: 100, Source: "responses", RequestedOnly: true})
		if e != nil {
			t.Fatal(e)
		}
		for _, v := range candidates.Candidates {
			if !v.Excluded && len(v.Existing) == 0 {
				candidate = v
				break
			}
		}
	}
	if candidate.Board.ID == 0 {
		t.Fatalf("unselected source availability missing; candidates=%d", len(candidates.Candidates))
	}
	add := models.MediaCommand{Action: "add", Source: "responses", UseHistory: true, RequestKey: "media-response-add-verification", Choices: []models.MediaChoice{{ID: candidate.Board.ID, Fingerprint: candidate.Fingerprint}}}
	var wg sync.WaitGroup
	out := make(chan models.MediaResult, 4)
	errs := make(chan error, 4)
	for range 4 {
		wg.Add(1)
		go func() { defer wg.Done(); v, e := svc.Apply(ctx, a, 28536, add); out <- v; errs <- e }()
	}
	wg.Wait()
	close(out)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	var newID int64
	for v := range out {
		if len(v.IDs) != 1 {
			t.Fatal(v)
		}
		if newID != 0 && newID != v.IDs[0] {
			t.Fatal("retry created duplicate media")
		}
		newID = v.IDs[0]
	}
	added, e := svc.Detail(ctx, a, 28536, newID, 1, 1)
	if e != nil || media.Zero(added.Detail.Value("vendorQuote")).Cmp(media.Zero(candidate.Quote.Rate)) != 0 || media.Zero(added.Detail.Value("install")).Cmp(media.Zero(candidate.Quote.Install)) != 0 {
		t.Fatal("response prices lost", e)
	}
	if added.Detail.SelectedQuote == nil || added.Detail.SelectedQuote.ID != candidate.Quote.ID || added.Detail.SelectedQuote.Rate != candidate.Quote.Rate || added.Detail.SelectedQuote.Origin != candidate.Quote.Origin {
		t.Fatal("captured selection quote evidence missing")
	}
	add.RequestKey = "media-duplicate-add-verification"
	if _, e = svc.Apply(ctx, a, 28536, add); e == nil {
		t.Fatal("duplicate add accepted")
	}
	fresh, e := svc.Candidates(ctx, a, campaign, models.MediaQuery{Page: 1, PageSize: 100, Source: "inventory", RequestedOnly: false})
	if e != nil {
		t.Fatal(e)
	}
	var inventory models.MediaCandidate
	for _, v := range fresh.Candidates {
		if len(v.Existing) == 0 && !v.Excluded {
			inventory = v
			break
		}
	}
	if inventory.Board.ID == 0 {
		t.Fatal("inventory picker missing")
	}
	// Exclusion affects shared eligibility; unexclude preserves the original row.
	exclude := models.MediaCommand{Action: "exclude", RequestKey: "media-exclusion-verification-001", Choices: []models.MediaChoice{{ID: inventory.Board.ID}}}
	excluded, e := svc.Apply(ctx, a, campaign, exclude)
	if e != nil || len(excluded.IDs) != 1 {
		t.Fatal(e)
	}
	xq := q
	xq.State = "excluded"
	exclusions, e := svc.Browse(ctx, a, campaign, xq)
	if e != nil || exclusions.Total < 1 {
		t.Fatal("native exclusion missing", e)
	}
	var exclusion models.MediaEntry
	for _, v := range exclusions.Entries {
		if v.ID == excluded.IDs[0] {
			exclusion = v
		}
	}
	staleAdd := models.MediaCommand{Action: "add", Source: "inventory", RequestKey: "media-excluded-add-verification", Choices: []models.MediaChoice{{ID: inventory.Board.ID, Fingerprint: inventory.Fingerprint}}}
	if _, e = svc.Apply(ctx, a, campaign, staleAdd); e == nil {
		t.Fatal("stale/excluded candidate accepted")
	}
	if _, e = svc.Apply(ctx, a, campaign, models.MediaCommand{Action: "unexclude", RequestKey: "media-unexclude-verification-001", Choices: []models.MediaChoice{{ID: exclusion.ID, Revision: exclusion.Revision}}}); e != nil {
		t.Fatal(e)
	}
	// Native exclusions must also govern the SQL function used by the vendor portal.
	var eligibleID int64
	err := db.QueryRow(`SELECT unit_id FROM rfp.eligible_units((SELECT snapshot_id FROM legacy.current_snapshot),28536,NULL,false) ORDER BY unit_id LIMIT 1`).Scan(&eligibleID)
	if err != nil {
		t.Fatal("eligible source inventory missing", err)
	}
	er, e := svc.Apply(ctx, a, 28536, models.MediaCommand{Action: "exclude", RequestKey: "media-rfp-eligibility-verification", Choices: []models.MediaChoice{{ID: eligibleID}}})
	if e != nil {
		t.Fatal(e)
	}
	var eligible bool
	if e = db.QueryRow(`SELECT EXISTS(SELECT 1 FROM rfp.eligible_units((SELECT snapshot_id FROM legacy.current_snapshot),28536,NULL,false) WHERE unit_id=$1)`, eligibleID).Scan(&eligible); e != nil || eligible {
		t.Fatal("vendor eligibility ignored native exclusion", e)
	}
	if _, e = svc.Apply(ctx, a, 28536, models.MediaCommand{Action: "unexclude", RequestKey: "media-rfp-unexclude-verification", Choices: []models.MediaChoice{{ID: er.IDs[0], Revision: 1}}}); e != nil {
		t.Fatal(e)
	}
	history, e := svc.History(ctx, a, 28536, 1)
	if e != nil {
		t.Fatal(e)
	}
	hasExclusionAudit := false
	for _, event := range history.AuditEntries {
		if event.Kind == "exclusion" && event.Action == "unexcluded" {
			hasExclusionAudit = true
		}
	}
	if !hasExclusionAudit {
		t.Fatal("removed exclusion history not accessible")
	}
	// A database audit failure rolls back the data and receipt together.
	if _, e = db.Exec(`CREATE FUNCTION campaign_media.reject_test_audit() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'fixture audit failure';END $$;CREATE TRIGGER reject_test_media_audit BEFORE INSERT ON campaign_media.audit FOR EACH ROW EXECUTE FUNCTION campaign_media.reject_test_audit()`); e != nil {
		t.Fatal(e)
	}
	failed := models.MediaCommand{Action: "update", RequestKey: "media-audit-rollback-verification", Choices: []models.MediaChoice{{ID: entry.ID, Revision: restored.Revision, Fields: map[string]string{"clientRate": "999"}}}}
	if _, e = svc.Apply(ctx, a, campaign, failed); e == nil {
		t.Fatal("audit failure did not fail command")
	}
	if _, e = db.Exec(`DROP TRIGGER reject_test_media_audit ON campaign_media.audit;DROP FUNCTION campaign_media.reject_test_audit()`); e != nil {
		t.Fatal(e)
	}
	afterFailure, e := svc.Detail(ctx, a, campaign, entry.ID, 1, 1)
	if e != nil || afterFailure.Detail.Revision != restored.Revision || afterFailure.Detail.Value("clientRate") != "1300.05" {
		t.Fatal("audit failure persisted data", e)
	}
	if _, e = db.Exec(`UPDATE campaign_media.audit SET reason='changed' WHERE campaign_id=$1`, campaign); e == nil {
		t.Fatal("audit mutable")
	}
	if _, e = db.Exec(`UPDATE campaign_media.entries SET source_data='{}' WHERE id=$1`, entry.ID); e == nil {
		t.Fatal("original source mutable")
	}
	var snapshot int64
	if e = db.QueryRow(`SELECT snapshot_id FROM legacy.current_snapshot`).Scan(&snapshot); e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec(`SELECT campaign_media.check_source($1)`, snapshot); e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec(`SELECT campaign_media.check_source(0)`); e == nil {
		t.Fatal("source drift silently accepted")
	}
	if _, e = db.Exec(`UPDATE users SET auth_version=auth_version+1 WHERE id=$1`, a.ID); e != nil {
		t.Fatal(e)
	}
	if _, e = svc.Apply(ctx, a, campaign, failed); !errors.Is(e, services.ErrForbidden) {
		t.Fatal("revoked account wrote prices", e)
	}
	if _, e = db.Exec(`UPDATE users SET auth_version=auth_version-1 WHERE id=$1`, a.ID); e != nil {
		t.Fatal(e)
	}
	evidence := map[string]any{"source_projection_differences": differences, "original_selected_occurrences": baseline.Selected, "immutable_original_and_audit": true, "exact_decimal_pricing_and_preview": true, "receipt_concurrency_and_no_duplicates": true, "atomic_batch_and_audit_rollback": true, "removed_map_only_reselect_delete_restore": true, "current_submitted_response_add": true, "native_rfp_eligibility_and_exclusion_history": true, "native_exclusions": true, "flight_matching_explicit": true, "pdf_reads_native_selection": true, "individual_one_sheet_and_scope": true, "captured_selection_quote": true, "source_drift_and_account_revocation": true, "verified_at": time.Now().UTC(), "browser_edit_entry": entry.ID, "browser_quote_entry": newID}
	raw, _ = json.MarshalIndent(evidence, "", "  ")
	if e = os.WriteFile(os.Getenv("DOA_MEDIA_EVIDENCE_FILE"), raw, 0600); e != nil {
		t.Fatal(e)
	}
}
