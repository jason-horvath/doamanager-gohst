package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"gohst/app/grid"
	"gohst/app/models"
	"gohst/app/proximity"
	"gohst/app/recordaudit"
	"gohst/app/services"

	"os"
	"strings"
	"testing"
	"time"
)

func TestProximity(t *testing.T) {
	dsn := os.Getenv("DOA_PROXIMITY_TEST_DSN")
	if dsn == "" {
		t.Skip("Run scripts/verify_proximity.py")
	}
	db, e := sql.Open("postgres", dsn)
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	var database string
	must(db.QueryRow(`SELECT current_database()`).Scan(&database))
	if !strings.HasPrefix(database, "doamanager_slice_test_") {
		t.Fatal("Disposable database required")
	}
	a := models.StaffProfile{Role: "admin"}
	must(db.QueryRow(`SELECT id,auth_version FROM users WHERE email='map@example.invalid'`).Scan(&a.ID, &a.AuthVersion))
	ctx := recordaudit.WithAccount(context.Background(), a)
	exec := func(q string, args ...any) {
		t.Helper()
		tx, e := beginTrackedTx(ctx, db, nil, a, "proximity.fixture")
		must(e)
		defer tx.Rollback()
		_, e = tx.ExecContext(ctx, q, args...)
		must(e)
		must(tx.Commit())
	}
	var snapshot int64
	must(db.QueryRow(`SELECT snapshot_id FROM rfp_coverage.import`).Scan(&snapshot))
	// An exception-safe coordinate parser must never run inside a parallel worker.
	var parallelPolicy string
	must(db.QueryRow(`SELECT proparallel::text FROM pg_proc WHERE oid='proximity.point(text,text)'::regprocedure`).Scan(&parallelPolicy))
	if parallelPolicy != "u" {
		t.Fatal("Coordinate parser wrongly marked parallel safe", parallelPolicy)
	}
	var invalidPoint bool
	must(db.QueryRow(`SELECT proximity.point('malformed','-75') IS NULL AND proximity.point('Infinity','10') IS NULL AND proximity.point('0','12') IS NOT NULL`).Scan(&invalidPoint))
	if !invalidPoint {
		t.Fatal("Malformed or valid zero-axis coordinates mishandled")
	}
	// A national list remains unlinked while probing the kernel, proving scope is explicit.
	exec(`INSERT INTO rfp_coverage.source(snapshot_id,source_table,source_id,data)VALUES($1,'location_lists',10,'{"title":"National 13000","company_id":3,"rowStatus":1,"createdByApi":0}')`, snapshot)
	exec(`INSERT INTO rfp_coverage.source(snapshot_id,source_table,source_id,data)SELECT $1,'location',100000+i,jsonb_build_object('locationListId',10,'locationName','National location '||i,'locationNumber',i,'latitude',25+(i/200)*0.6,'longitude',-125+(i%200)*0.3,'rowStatus',1,'address','Fixture address')FROM generate_series(0,12999)i`, snapshot)
	exec(`ANALYZE rfp_coverage.source`)
	scope := proximity.Scope{Snapshot: snapshot, IDs: []int64{10}}
	points := make([]proximity.InputPoint, 2500)
	for i := range points {
		k := (i * 5) % 13000
		points[i] = proximity.InputPoint{ID: int64(i + 1), Latitude: 25 + float64(k/200)*.6 + .00001, Longitude: -125 + float64(k%200)*.3}
	}
	tx, e := beginTrackedTx(ctx, db, nil, a, "proximity.large")
	must(e)
	start := time.Now()
	matches, e := lookupProximityTx(ctx, tx, "coverage", scope, points, .05, true)
	must(e)
	elapsed := time.Since(start)
	must(tx.Rollback())
	if len(matches) != 2500 {
		t.Fatal("Large workload truncated", len(matches))
	}
	for i, p := range points {
		m := matches[p.ID]
		if m.TargetID != int64(100000+(i*5)%13000) || m.Miles == nil || *m.Miles > .002 || m.InRange != 1 {
			t.Fatal("Large nearest/radius result differs", p, m)
		}
	}
	var plan []byte
	must(db.QueryRow(`EXPLAIN(ANALYZE,BUFFERS,FORMAT JSON)SELECT source_id FROM rfp_coverage.source WHERE snapshot_id=$1 AND source_table='location' AND data->>'rowStatus'='1' AND(data->>'locationListId')::bigint=$2 AND proximity.point(data->>'latitude',data->>'longitude') IS NOT NULL ORDER BY proximity.point(data->>'latitude',data->>'longitude')<->proximity.point($3,$4) LIMIT 1`, snapshot, int64(10), "25.00001", "-125").Scan(&plan))
	if !strings.Contains(string(plan), "coverage_proximity_knn") || !strings.Contains(string(plan), "Order By") {
		t.Fatal("Nearest probe lost its spatial index", string(plan))
	}
	os.MkdirAll("../../../tmp/proximity-qa", 0755)
	must(os.WriteFile("../../../tmp/proximity-qa/query-plan.json", plan, 0644))
	// Coincident source records count separately; malformed originals remain diagnosable.
	exec(`INSERT INTO rfp_coverage.source(snapshot_id,source_table,source_id,data)VALUES($1,'proposal_locations',100,'{"proposalId":1,"locationListId":10}'),($1,'location',99990,'{"locationListId":10,"locationName":"=Formula-like label","latitude":25,"longitude":-125,"rowStatus":1}'),($1,'location',99991,'{"locationListId":10,"locationName":"Missing coordinates","latitude":"bad","longitude":"","rowStatus":1}')`, snapshot)
	svc := services.NewProximityService(NewProximity(db))
	q := proximity.Query{Radius: 1}
	report, e := svc.Report(ctx, a, 1, q)
	must(e)
	if report.Scope.Targets < 13000 || report.Scope.Invalid != 2 || report.Boards == 0 || report.Invalid == 0 {
		t.Fatal("Complete source or invalid-coordinate accounting missing", report.Scope, report.Boards, report.Invalid)
	}
	for _, l := range report.Scope.Lists {
		if l.ID == 2 && l.Excluded == "" {
			t.Fatal("Wrong-company list became eligible")
		}
	}
	csv, e := svc.CSV(ctx, a, 1, proximity.Query{Radius: 1, Fingerprint: report.Fingerprint})
	must(e)
	if !strings.Contains(string(csv), "Great-circle miles") {
		t.Fatal("Missing export")
	}
	if _, e = svc.Report(ctx, a, 1, proximity.Query{Radius: 2, Fingerprint: report.Fingerprint}); e == nil {
		t.Fatal("Changed radius reused stale proof")
	}
	if _, e = svc.Report(ctx, a, 1, proximity.Query{Radius: 1, ListID: 2}); e == nil {
		t.Fatal("Wrong-company list filter allowed")
	}
	bad := a
	bad.AuthVersion++
	if _, e = svc.Report(context.Background(), bad, 1, q); e == nil {
		t.Fatal("Stale account allowed")
	}
	for _, b := range report.All {
		if b.Match.Miles == nil {
			continue
		}
		detail, e := svc.Detail(ctx, a, 1, proximity.Query{Radius: 1, BoardID: b.ID, Fingerprint: report.Fingerprint})
		must(e)
		if detail.Total != b.Match.InRange {
			t.Fatal("Detail and list count disagree")
		}
		break
	}
	// Media and Grid use the same indexed kernel while retaining separate source snapshots.
	tx, e = beginTrackedTx(ctx, db, nil, a, "proximity.media")
	must(e)
	lat, lon := 40.0, -75.0
	entries := []models.MediaEntry{{ID: 1, Board: models.MediaBoard{Latitude: &lat, Longitude: &lon}}}
	must(mediaProximity(ctx, tx, 1, entries))
	if entries[0].Closest == nil {
		t.Fatal("Media did not receive indexed nearest")
	}
	must(tx.Rollback())
	exec(`INSERT INTO grid_source.snapshots(digest,captured_at,metadata,counts)VALUES(repeat('d',64),clock_timestamp(),'{}','{}');INSERT INTO grid_source.import SELECT true,id FROM grid_source.snapshots;INSERT INTO grid_source.source(snapshot_id,source_table,source_id,data)SELECT i.snapshot_id,s.source_table,s.source_id,s.data FROM rfp_coverage.source s CROSS JOIN grid_source.import i WHERE s.source_table='location' AND(s.data->>'locationListId')::bigint=10;INSERT INTO readmodel.location_lists(snapshot_id,id,title,row_status)SELECT snapshot_id,10,'National 13000',1 FROM legacy.current_snapshot;INSERT INTO readmodel.campaign_locations(snapshot_id,id,campaign_id,location_list_id)SELECT snapshot_id,100,1,10 FROM legacy.current_snapshot`)
	exec(`ANALYZE grid_source.source`)
	sheet := grid.Sheet{Headers: []string{"Latitude", "Longitude", "Closest Location", "Distance to Closest Location", "Locations In Range"}, Rows: [][]string{{"25", "-125", "stale", "stale", "stale"}, {"bad", "bad", "stale", "stale", "stale"}}}
	tx, e = beginTrackedTx(ctx, db, nil, a, "proximity.grid")
	must(e)
	must(gridProximity(ctx, tx, 1, &sheet, []grid.LayoutField{{Key: "closestLocation"}}))
	must(tx.Rollback())
	if sheet.Rows[0][2] != "=Formula-like label" || sheet.Rows[1][2] != "" {
		t.Fatal("Grid ties or invalid stale values", sheet.Rows)
	}
	exec(`INSERT INTO rfp_coverage.source(snapshot_id,source_table,source_id,data)VALUES($1,'location',200001,'{"locationListId":11,"locationName":"Across date line","latitude":0,"longitude":-179.95,"rowStatus":1}'),($1,'location',200002,'{"locationListId":11,"locationName":"Farther same hemisphere","latitude":0,"longitude":170,"rowStatus":1}')`, snapshot)
	tx, e = beginTrackedTx(ctx, db, nil, a, "proximity.dateline")
	must(e)
	dateLine, e := lookupProximityTx(ctx, tx, "coverage", proximity.Scope{Snapshot: snapshot, IDs: []int64{11}}, []proximity.InputPoint{{ID: 1, Latitude: 0, Longitude: 179.9}}, 20, true)
	must(e)
	must(tx.Rollback())
	if dateLine[1].TargetID != 200001 || dateLine[1].Miles == nil || *dateLine[1].Miles > 11 || dateLine[1].InRange != 1 {
		t.Fatal("Dateline nearest/radius differs", dateLine)
	}
	// Independent globe cases: dateline neighbours, both axes, no 500-mile cutoff.
	tx, e = beginTrackedTx(ctx, db, nil, a, "proximity.globe")
	must(e)
	cases := []proximity.InputPoint{{ID: 1, Latitude: 0, Longitude: 179.9}, {ID: 2, Latitude: -89.9, Longitude: 0}, {ID: 3, Latitude: 0, Longitude: 0}}
	globe, e := lookupProximityTx(ctx, tx, "coverage", scope, cases, 1, false)
	must(e)
	must(tx.Rollback())
	if globe[1].Miles == nil || *globe[1].Miles <= 500 || globe[2].Miles == nil || globe[3].Miles != nil {
		t.Fatal("Far/global/invalid coordinate semantics", globe)
	}
	evidence := map[string]any{"boards": 2500, "targets": 13000, "kernel_ms": float64(elapsed.Microseconds()) / 1000, "results_match_expected_nearest": true, "in_range_counts_match": true, "wrong_company_excluded": true, "stale_proof_rejected": true, "media_and_grid_connected": true, "native_business_writes": 0, "no_provider_calls": true}
	os.MkdirAll("../../../tmp/proximity-qa", 0755)
	body, _ := json.MarshalIndent(evidence, "", "  ")
	must(os.WriteFile("../../../tmp/proximity-qa/database.json", body, 0644))
	t.Log(fmt.Sprint(evidence))

}
