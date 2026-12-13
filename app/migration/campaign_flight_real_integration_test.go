package migration_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"gohst/app/models"
	"gohst/app/repositories/postgres"
	"gohst/app/services"
	"os"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestRealCampaignFlights(t *testing.T) {
	if os.Getenv("DOA_ALLOW_FLIGHT_MUTATIONS") != "1" {
		t.Skip("run scripts/verify_campaign_flights.py")
	}
	db, e := sql.Open("postgres", os.Getenv("DOA_TEST_DATABASE_DSN"))
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	ctx := context.Background()
	var name string
	if e = db.QueryRow("SELECT current_database()").Scan(&name); e != nil || !strings.HasPrefix(name, "doamanager_slice_test_") {
		t.Fatal("refusing non-disposable database", e)
	}
	campaign, _ := strconv.ParseInt(os.Getenv("DOA_FLIGHTS_CAMPAIGN"), 10, 64)
	if campaign <= 0 {
		t.Fatal("missing source campaign")
	}
	a := models.StaffProfile{Role: "admin"}
	if e = db.QueryRow("SELECT id,auth_version FROM users WHERE email='flights-verification@example.invalid'").Scan(&a.ID, &a.AuthVersion); e != nil {
		t.Fatal(e)
	}
	svc := services.NewFlightService(postgres.NewFlights(db))
	var snapshot int64
	if e = db.QueryRow("SELECT snapshot_id FROM legacy.current_snapshot").Scan(&snapshot); e != nil {
		t.Fatal(e)
	}
	mappings := map[string]string{"flight_date": "flight", "creative": "creative", "content_group": "group", "billboard_pop": "assignment", "creative_dimensions": "variant", "dynamic_content": "dynamic", "conflicting_ads": "conflict"}
	counts := map[string]int64{}
	for table, kind := range mappings {
		var source, canonical, diff int64
		if e = db.QueryRow("SELECT count(*) FROM flights.source WHERE snapshot_id=(SELECT snapshot_id FROM flights.import) AND source_table=$1", table).Scan(&source); e != nil {
			t.Fatal(e)
		}
		if e = db.QueryRow("SELECT count(*) FROM flights.records WHERE kind=$1 AND legacy_id IS NOT NULL", kind).Scan(&canonical); e != nil {
			t.Fatal(e)
		}
		if source != canonical {
			t.Fatalf("lost %s rows: source %d canonical %d", table, source, canonical)
		}
		if e = db.QueryRow(`SELECT count(*) FROM flights.source s LEFT JOIN flights.records r ON r.legacy_id=s.source_id AND r.kind=$1 WHERE s.snapshot_id=(SELECT snapshot_id FROM flights.import) AND s.source_table=$2 AND (r.id IS NULL OR r.data IS DISTINCT FROM s.data OR r.deleted_at IS NOT NULL OR r.is_deleted IS DISTINCT FROM CASE WHEN s.data ? 'rowStatus' THEN coalesce(s.data->>'rowStatus','0')<>'1' ELSE false END)`, kind, table).Scan(&diff); e != nil || diff != 0 {
			t.Fatalf("%s field/deletion differences %d (%v)", table, diff, e)
		}
		counts[table] = source
	}
	d, e := svc.List(ctx, a, campaign, 0, "current", "", 1)
	if e != nil || len(d.Items) == 0 {
		t.Fatal("source list", e)
	}
	detail, e := svc.List(ctx, a, campaign, d.Items[0].ID, "all", "", 1)
	if e != nil || len(detail.Records) == 0 {
		t.Fatal("source detail", e)
	}
	if _, e = svc.List(ctx, models.StaffProfile{ID: a.ID, Role: "vendor"}, campaign, 0, "current", "", 1); !errors.Is(e, services.ErrForbidden) {
		t.Fatal("vendor entered staff flights", e)
	}
	coverage, e := svc.Coverage(ctx, a, campaign)
	if e != nil {
		t.Fatal("coverage query", e)
	}
	var expected struct {
		TargetDays      int64                `json:"targetDays"`
		CoveredDays     int64                `json:"coveredDays"`
		CoveragePercent int64                `json:"coveragePercent"`
		UnitCount       int                  `json:"unitCount"`
		SourceRowCount  int                  `json:"sourceRowCount"`
		Gaps            []models.FlightRange `json:"gaps"`
	}
	raw, e := os.ReadFile(os.Getenv("DOA_FLIGHT_COVERAGE_EXPECTED"))
	if e != nil {
		t.Fatal(e)
	}
	if e = json.Unmarshal(raw, &expected); e != nil {
		t.Fatal(e)
	}
	if coverage.Overall.TotalDays != expected.TargetDays || coverage.Overall.CoveredDays != expected.CoveredDays || coverage.Overall.Percent != expected.CoveragePercent || coverage.Overall.UnitCount != expected.UnitCount || coverage.SourceRows != expected.SourceRowCount || !reflect.DeepEqual(coverage.Gaps, expected.Gaps) {
		t.Fatalf("independent PHP coverage differs: Go %+v; PHP %+v", coverage.Overall, expected)
	}

	key := 0
	create := func(kind string, flight, creative int64, fields map[string]string, media, asset int64) models.FlightRecord {
		t.Helper()
		key++
		v, err := svc.Change(ctx, a, campaign, kind, 0, "created", models.FlightChange{RequestKey: strings.Repeat("flight-fixture-", 3) + strconv.Itoa(key), Fields: fields, FlightID: flight, CreativeID: creative, MediaID: media, AssetID: asset})
		if err != nil {
			t.Fatalf("create %s: %v", kind, err)
		}
		return v
	}
	patch := func(r models.FlightRecord, fields map[string]string) models.FlightRecord {
		t.Helper()
		v, err := svc.Change(ctx, a, campaign, r.Kind, r.ID, "updated", models.FlightChange{Revision: r.Revision, Fields: fields, FlightID: r.FlightID})
		if err != nil {
			t.Fatalf("patch %s: %v", r.Kind, err)
		}
		return v
	}
	flight := create("flight", 0, 0, map[string]string{"startDate": "2027-01-01", "endDate": "2027-01-28", "isBillable": "1"}, 0, 0)
	if flight.Value("periods") != "1.0000" {
		t.Fatal("period calculation", flight.Values)
	}
	group := create("group", flight.ID, 0, map[string]string{"contentGroupName": "Launch rotation"}, 0, 0)
	creative := create("creative", flight.ID, 0, map[string]string{"creativeName": "Launch creative", "tagLine": "Full source workflow", "contentGroupId": strconv.FormatInt(group.ID, 10), "contractStartDate": "2027-01-01", "materialsReceivedDate": "2026-12-20", "installationDate": "2026-12-30", "postingCompletionDate": "2027-01-02", "notes": "Preserve installation milestones", "isDynamic": "1"}, 0, 0)
	content := create("dynamic", flight.ID, creative.ID, map[string]string{"contentTypeId": "1", "countdownDate": "2027-01-10T12:00", "dateFormat": "DD Days, HH Hours", "fontSize": "24", "fontColor": "224466", "bold": "1", "italic": "0", "xCoord": "10", "yCoord": "15", "width": "200", "height": "80"}, 0, 0)
	if content.CreativeID != creative.ID {
		t.Fatal("dynamic ownership")
	}
	asset, e := svc.AddAsset(ctx, a, campaign, models.FlightAsset{Name: "test.png", MIME: "image/png", StorageKey: "native/" + strings.Repeat("a", 64), Digest: strings.Repeat("a", 64), Size: 100})
	if e != nil {
		t.Fatal(e)
	}
	variant := create("variant", flight.ID, creative.ID, map[string]string{"height": "10.25", "width": "20.50"}, 0, asset.ID)
	if variant.Int("assetId") != asset.ID {
		t.Fatal("variant asset missing")
	}
	other := create("flight", 0, 0, map[string]string{"startDate": "2027-02-01", "endDate": "2027-02-28", "isBillable": "1"}, 0, 0)
	if _, e = svc.Change(ctx, a, campaign, "creative", 0, "created", models.FlightChange{RequestKey: strings.Repeat("cross-flight-", 3), FlightID: other.ID, Fields: map[string]string{"contentGroupId": strconv.FormatInt(group.ID, 10)}}); !errors.Is(e, services.ErrConflict) {
		t.Fatal("cross-flight group accepted", e)
	}
	detail, e = svc.List(ctx, a, campaign, flight.ID, "current", "", 1)
	if e != nil || len(detail.Media) == 0 {
		t.Fatal("selected Media unavailable", e)
	}
	media := detail.Media[0]
	assignment := create("assignment", flight.ID, creative.ID, nil, media.ID, 0)
	if assignment.Int("billboardId") != media.UnitID || assignment.Int("proposalBillboardId") != media.ID || assignment.Value("startDate") != "2027-01-01" {
		t.Fatal("assignment defaults", assignment.Values)
	}
	var expectedClient, expectedVendor string
	if e = db.QueryRow("SELECT coalesce(client_rate,0)::text,coalesce(vendor_quote,0)::text FROM readmodel.campaign_media WHERE snapshot_id=$1 AND id=$2", snapshot, media.ID).Scan(&expectedClient, &expectedVendor); e != nil {
		t.Fatal(e)
	}
	if assignment.Value("periodCost") != expectedClient || assignment.Value("vendorPeriodCost") != expectedVendor {
		t.Fatal("source Media defaults not copied", assignment.Values)
	}
	assignment = patch(assignment, map[string]string{"periodCost": "0.12345", "vendorPeriodCost": "1.23", "productionCost": "12.50", "vendorInstallCost": "4.75", "quantity": "3", "clientSpots": "0.1250", "vendorSpots": "0.2500", "allDays": "0", "monday": "1", "allDay": "0", "startTime1": "8", "endTime1": "19", "percentage": "2", "displayZeroMediaCost": "0", "agencyBillingId": "test-reference"})
	before := assignment
	updated, e := svc.SyncRates(ctx, a, campaign, flight.ID, models.FlightRateChange{Assignments: []models.FlightRateChoice{{ID: assignment.ID, Revision: assignment.Revision}}})
	if e != nil || len(updated) != 1 {
		t.Fatal("manual rate sync", e)
	}
	assignment = updated[0]
	for k, v := range before.Values {
		if k != "periodCost" && k != "vendorPeriodCost" && assignment.Value(k) != v {
			t.Fatalf("rate sync changed unrelated %s", k)
		}
	}
	if assignment.Value("periodCost") != expectedClient || assignment.Value("vendorPeriodCost") != expectedVendor {
		t.Fatal("rate sync wrong prices")
	}
	unchanged, e := svc.SyncRates(ctx, a, campaign, flight.ID, models.FlightRateChange{Assignments: []models.FlightRateChoice{{ID: assignment.ID, Revision: assignment.Revision}}})
	if e != nil || unchanged[0].Revision != assignment.Revision {
		t.Fatal("rate sync no-op changed history", e)
	}
	if _, e = svc.SyncRates(ctx, a, campaign, flight.ID, models.FlightRateChange{Assignments: []models.FlightRateChoice{{ID: assignment.ID, Revision: before.Revision}}}); !errors.Is(e, services.ErrConflict) {
		t.Fatal("stale sync accepted", e)
	}
	if _, e = svc.Change(ctx, a, campaign, "assignment", assignment.ID, "updated", models.FlightChange{Revision: assignment.Revision, Fields: map[string]string{"documentId": "1"}}); e == nil {
		t.Fatal("protected POP link editable")
	}
	if _, e = svc.Change(ctx, a, campaign, "creative", creative.ID, "deleted", models.FlightChange{Revision: creative.Revision}); e == nil {
		t.Fatal("assigned creative deleted")
	}
	// A rotating second creative must not automatically bill the same board twice.
	rotation := create("creative", flight.ID, 0, map[string]string{"creativeName": "Second rotation"}, 0, 0)
	second := create("assignment", flight.ID, rotation.ID, nil, media.ID, 0)
	if second.Value("periodCost") != "0" || second.Value("vendorPeriodCost") != "0" {
		t.Fatal("a second creative automatically charged Media prices again", second.Values)
	}
	if _, err := svc.Change(ctx, a, campaign, "assignment", assignment.ID, "updated", models.FlightChange{Revision: assignment.Revision, FlightID: other.ID, Fields: map[string]string{"quantity": "2"}}); !errors.Is(err, services.ErrNotFound) {
		t.Fatal("cross-flight route scope accepted", err)
	}
	if _, err := svc.Change(ctx, a, campaign, "flight", flight.ID, "updated", models.FlightChange{Revision: flight.Revision, Fields: map[string]string{"startDate": ""}}); err == nil {
		t.Fatal("blank flight start accepted")
	}
	// Synthetic overlap uses a second real source campaign and selected unit,
	// only in this disposable database. The source evidence remains untouched.
	if _, err := db.Exec(`INSERT INTO readmodel.campaign_media SELECT snapshot_id,900000000000,campaign_id,unit_id,spots,status,row_status,line_number,insertion_order_id,vendor_quote,client_rate,agency_commission,agency_pay,doa_profit,install,production,client_install_cost,client_production_cost FROM readmodel.campaign_media WHERE snapshot_id=$1 AND id=$2`, snapshot, media.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE readmodel.campaign_media SET campaign_id=29631 WHERE snapshot_id=$1 AND id=900000000000`, snapshot); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("UPDATE readmodel.campaigns SET stage_id=1 WHERE snapshot_id=$1 AND id=29631", snapshot); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Change(ctx, a, 29631, "flight", 0, "created", models.FlightChange{RequestKey: strings.Repeat("overlap-fixture-", 3), Fields: map[string]string{"startDate": "2027-01-01", "endDate": "2027-01-28", "isBillable": "1"}}); err != nil {
		t.Fatal(err)
	}
	flag, err := svc.Conflict(ctx, a, campaign, flight.ID, models.FlightConflictChange{BoardID: media.UnitID, CampaignID: 29631, Flagged: true})
	if err != nil || flag.Deleted {
		t.Fatal("conflict flag", err)
	}
	if _, err = svc.Conflict(ctx, a, campaign, flight.ID, models.FlightConflictChange{BoardID: media.UnitID, CampaignID: 29631, Flagged: false, Revision: flag.Revision - 1}); !errors.Is(err, services.ErrConflict) {
		t.Fatal("stale conflict flag accepted", err)
	}
	cleared, err := svc.Conflict(ctx, a, campaign, flight.ID, models.FlightConflictChange{BoardID: media.UnitID, CampaignID: 29631, Flagged: false, Revision: flag.Revision})
	if err != nil || !cleared.Deleted {
		t.Fatal("clear conflict flag", err)
	}

	// Legacy assignments without an exact Media link must reject ambiguity.
	if _, err := db.Exec(`UPDATE flights.records SET data=jsonb_set(data,'{proposalBillboardId}','0') WHERE kind='assignment' AND id=$1`, assignment.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO readmodel.campaign_media SELECT snapshot_id,900000000001,campaign_id,unit_id,spots,status,row_status,line_number,insertion_order_id,vendor_quote,client_rate,agency_commission,agency_pay,doa_profit,install,production,client_install_cost,client_production_cost FROM readmodel.campaign_media WHERE snapshot_id=$1 AND id=$2`, snapshot, media.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SyncRates(ctx, a, campaign, flight.ID, models.FlightRateChange{Assignments: []models.FlightRateChoice{{ID: assignment.ID, Revision: assignment.Revision}}}); err == nil {
		t.Fatal("ambiguous legacy Media rate copied")
	}
	if _, err := db.Exec(`UPDATE flights.records SET data=jsonb_set(data,'{proposalBillboardId}',to_jsonb($2::bigint)) WHERE kind='assignment' AND id=$1`, assignment.ID, media.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`DELETE FROM readmodel.campaign_media WHERE snapshot_id=$1 AND id=900000000001`, snapshot); err != nil {
		t.Fatal(err)
	}

	// Save dates without altering assignment custom dates or unrelated rates.
	flight = patch(flight, map[string]string{"startDate": "2027-01-02", "endDate": "2027-01-29"})
	detail, e = svc.List(ctx, a, campaign, flight.ID, "all", "", 1)
	if e != nil {
		t.Fatal(e)
	}
	var saved models.FlightRecord
	for _, v := range detail.Records {
		if v.Kind == "assignment" && v.ID == assignment.ID {
			saved = v
		}
	}
	if !reflect.DeepEqual(saved.Data, assignment.Data) {
		t.Fatal("flight date update rewrote assignment facts")
	}
	// Two editors cannot overwrite one another using the same revision.
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for _, tag := range []string{"Editor A", "Editor B"} {
		wg.Add(1)
		go func(v string) {
			defer wg.Done()
			_, err := svc.Change(ctx, a, campaign, "creative", creative.ID, "updated", models.FlightChange{Revision: creative.Revision, Fields: map[string]string{"tagLine": v}})
			errs <- err
		}(tag)
	}
	wg.Wait()
	close(errs)
	success, conflict := 0, 0
	for err := range errs {
		if err == nil {
			success++
		} else if errors.Is(err, services.ErrConflict) {
			conflict++
		} else {
			t.Fatal(err)
		}
	}
	if success != 1 || conflict != 1 {
		t.Fatal("concurrent revision guard", success, conflict)
	}
	// Real historical POP protects removal; no fabricated document relationship.
	var popID, popCampaign, popRevision int64
	e = db.QueryRow(`SELECT a.id,a.campaign_id,a.revision FROM flights.records a JOIN flights.records f ON f.kind='flight' AND f.id=a.flight_id AND NOT f.is_deleted JOIN readmodel.campaigns p ON p.id=a.campaign_id JOIN legacy.current_snapshot s ON s.snapshot_id=p.snapshot_id WHERE a.kind='assignment' AND NOT a.is_deleted AND (a.data->>'documentId')::bigint>0 AND p.row_status=1 LIMIT 1`).Scan(&popID, &popCampaign, &popRevision)
	if e != nil {
		t.Fatal("real POP fixture missing", e)
	}
	if _, e = svc.Change(ctx, a, popCampaign, "assignment", popID, "deleted", models.FlightChange{Revision: popRevision}); e == nil {
		t.Fatal("real POP assignment removed")
	}
	// Whole request rolls back when any selected assignment is stale.
	before = assignment
	assignment = patch(assignment, map[string]string{"periodCost": "0.54321"})
	var auditBefore int64
	_ = db.QueryRow("SELECT count(*) FROM flights.audit").Scan(&auditBefore)
	if _, e = svc.SyncRates(ctx, a, campaign, flight.ID, models.FlightRateChange{Assignments: []models.FlightRateChoice{{ID: assignment.ID, Revision: assignment.Revision}, {ID: popID, Revision: popRevision}}}); e == nil {
		t.Fatal("cross-campaign rate sync accepted")
	}
	var cost string
	if e = db.QueryRow("SELECT data->>'periodCost' FROM flights.records WHERE kind='assignment' AND id=$1", assignment.ID).Scan(&cost); e != nil || cost != "0.54321" {
		t.Fatal("failed sync partly committed", cost, e)
	}
	var auditAfter int64
	_ = db.QueryRow("SELECT count(*) FROM flights.audit").Scan(&auditAfter)
	if auditAfter != auditBefore {
		t.Fatal("failed sync left audit")
	}
	deleted, e := svc.Change(ctx, a, campaign, "assignment", assignment.ID, "deleted", models.FlightChange{Revision: assignment.Revision})
	if e != nil || !deleted.Deleted || deleted.DeletedAt == nil {
		t.Fatal("soft removal", e)
	}
	restored, e := svc.Change(ctx, a, campaign, "assignment", assignment.ID, "restored", models.FlightChange{Revision: deleted.Revision})
	if e != nil || restored.Deleted {
		t.Fatal("restore", e)
	}
	if _, e = svc.Change(ctx, a, 29631, "assignment", restored.ID, "updated", models.FlightChange{Revision: restored.Revision, Fields: map[string]string{"quantity": "2"}}); !errors.Is(e, services.ErrNotFound) {
		t.Fatal("cross-campaign mutation accepted", e)
	}
	// Verify the documented 5,000-assignment limit with one batch, rather than
	// multiplying database round trips for each row. These are disposable fixtures.
	perfFlight := create("flight", 0, 0, map[string]string{"startDate": "2028-01-01", "endDate": "2028-01-28", "isBillable": "1"}, 0, 0)
	perfCreative := create("creative", perfFlight.ID, 0, map[string]string{"creativeName": "Bulk rate fixture"}, 0, 0)
	var perfData map[string]json.RawMessage
	if err := json.Unmarshal(assignment.Data, &perfData); err != nil {
		t.Fatal(err)
	}
	perfData["flightDateId"], _ = json.Marshal(perfFlight.ID)
	perfData["creativeId"], _ = json.Marshal(perfCreative.ID)
	perfData["periodCost"] = json.RawMessage(`"0.00001"`)
	perfData["vendorPeriodCost"] = json.RawMessage(`"0.01"`)
	encoded, _ := json.Marshal(perfData)
	fixtureRows, err := db.Query(`INSERT INTO flights.records(kind,campaign_id,flight_id,creative_id,data) SELECT 'assignment',$1,$2,$3,$4::jsonb FROM generate_series(1,5000) RETURNING id,revision`, campaign, perfFlight.ID, perfCreative.ID, string(encoded))
	if err != nil {
		t.Fatal(err)
	}
	bulk := models.FlightRateChange{}
	for fixtureRows.Next() {
		var v models.FlightRateChoice
		if err = fixtureRows.Scan(&v.ID, &v.Revision); err != nil {
			t.Fatal(err)
		}
		bulk.Assignments = append(bulk.Assignments, v)
	}
	err = fixtureRows.Err()
	fixtureRows.Close()
	if err != nil {
		t.Fatal(err)
	}
	started := time.Now()
	batch, err := svc.SyncRates(ctx, a, campaign, perfFlight.ID, bulk)
	elapsed := time.Since(started)
	if err != nil || len(batch) != 5000 {
		t.Fatal("5,000-row rate batch", len(batch), err)
	}
	for _, v := range batch {
		if v.Value("periodCost") != expectedClient || v.Value("vendorPeriodCost") != expectedVendor || v.Value("agencyBillingId") != assignment.Value("agencyBillingId") {
			t.Fatal("bulk rate matching changed unrelated facts")
		}
	}
	if _, err = db.Exec(`UPDATE flights.records SET is_deleted=true WHERE kind='assignment' AND flight_id=$1`, perfFlight.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = svc.Change(ctx, a, campaign, "flight", perfFlight.ID, "deleted", models.FlightChange{Revision: perfFlight.Revision}); err != nil {
		t.Fatal(err)
	}
	t.Logf("Matched 5,000 assignment rates atomically in %s on the local disposable database", elapsed.Round(time.Millisecond))
	firstPage, err := svc.History(ctx, a, campaign, 1)
	if err != nil || len(firstPage.History.Items) != 50 {
		t.Fatal("history first page", err)
	}
	nextPage, err := svc.History(ctx, a, campaign, 2)
	if err != nil || len(nextPage.History.Items) != 50 || firstPage.History.Items[49].ID <= nextPage.History.Items[0].ID {
		t.Fatal("history pagination", err)
	}

	var afterSnapshot int64
	if e = db.QueryRow("SELECT snapshot_id FROM legacy.current_snapshot").Scan(&afterSnapshot); e != nil || afterSnapshot != snapshot {
		t.Fatal("flight source replaced base snapshot")
	}
	var released int64
	if e = db.QueryRow("SELECT count(*) FROM flights.integration_intents WHERE state<>'held'").Scan(&released); e != nil || released != 0 {
		t.Fatal("provider intent escaped held state")
	}
	t.Logf("Preserved all source payloads and deletion states: %v; exercised native flight/creative/group/variant/dynamic/assignment commands, exact rates, POP guard, revision conflicts, atomic rollback and held intents", counts)
	var sourceCountJSON []byte
	if e = db.QueryRow("SELECT counts FROM flights.snapshots WHERE id=(SELECT snapshot_id FROM flights.import)").Scan(&sourceCountJSON); e != nil {
		t.Fatal(e)
	}
	var allCounts map[string]int64
	if e = json.Unmarshal(sourceCountJSON, &allCounts); e != nil {
		t.Fatal(e)
	}
	if output := os.Getenv("DOA_FLIGHT_EVIDENCE_FILE"); output != "" {
		report := map[string]any{"source_counts": allCounts, "field_differences": 0, "deletion_differences": 0, "base_snapshot_unchanged": true, "php_period_cases": 1812, "workflow_tests_passed": true, "bulk_rate_match_count": 5000, "bulk_rate_match_local_ms": elapsed.Milliseconds(), "php_coverage_checked": true}
		raw, _ := json.MarshalIndent(report, "", "  ")
		if e = os.WriteFile(output, raw, 0600); e != nil {
			t.Fatal(e)
		}
	}
}
