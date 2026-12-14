package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"gohst/app/models"
	"gohst/app/planner"
	"gohst/app/recordaudit"
	"gohst/app/services"
	"math"
	"strings"
	"testing"
)

func verifyPlannerNearby(t *testing.T, db *sql.DB, a models.StaffProfile) {
	t.Helper()
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	exec := func(q string, args ...any) { t.Helper(); _, e := db.Exec(q, args...); must(e) }
	var snap int64
	must(db.QueryRow(`SELECT snapshot_id FROM legacy.current_snapshot`).Scan(&snap))
	ctx := recordaudit.WithAccount(context.Background(), a)
	put := func(table string, id int64, data any) {
		raw, e := json.Marshal(data)
		must(e)
		exec(`INSERT INTO legacy.records(snapshot_id,source_table,source_id,data)VALUES($1,$2,$3,$4)`, snap, table, id, string(raw))
	}
	exec(`INSERT INTO crm.companies(id,name,type_id,email,phone,business_status,legacy_row_status,is_deleted)VALUES(901,'Nearby Other Vendor',3,'','',1,1,false),(902,'Nearby Deleted Vendor',3,'','',1,0,true)`)
	put("lu_billboardread", 71, map[string]any{"id": 71, "content": "Right hand read", "rowStatus": 1})
	exec(`WITH s AS(INSERT INTO campaign_pdf.direction_snapshots(digest,captured_at,rows)VALUES(repeat('9',64),clock_timestamp(),'[]')RETURNING id) INSERT INTO campaign_pdf.directions(source_id,data,snapshot_id)SELECT 71,'{"id":71,"content":"North facing","abbreviation":"N"}',id FROM s`)
	exec(`WITH s AS(INSERT INTO image_history.snapshots(digest,captured_at,metadata,counts)VALUES(repeat('8',64),clock_timestamp(),'{}','{}')RETURNING id)INSERT INTO image_history.import(singleton,snapshot_id)SELECT true,id FROM s`)
	exec(`INSERT INTO image_history.source(snapshot_id,source_table,source_id,data)SELECT snapshot_id,'lu_direction',72,'{"id":72,"content":"South facing","rowStatus":1}'::jsonb FROM image_history.import UNION ALL SELECT snapshot_id,'lu_billboardread',72,'{"id":72,"content":"Left hand read","rowStatus":1}'::jsonb FROM image_history.import`)
	board := func(id int64, lat, lon float64, status, row int, vendor int64, tab, daily any) {
		data := map[string]any{"id": id, "companyId": vendor, "marketId": 999, "typeId": 1, "rowStatus": row, "status": status, "unitNumber": fmt.Sprintf("NEARBY-%d", id), "locationName": "Nearby comparison fixture", "latitude": lat, "longitude": lon, "tab18Plus": tab, "dailyEffectiveCirculation": daily, "direction": 71, "bbRead": 71, "imageId": 30001, "county": "Reference", "privateKey": "must-not-leak"}
		if id == 72000 {
			data["direction"] = 72
			data["bbRead"] = 72
		}
		put("billboard", id, data)
		exec(`INSERT INTO readmodel.inventory(snapshot_id,id,company_id,unit_number,name,market,media_type,status,row_status,latitude,longitude,city,state,postal_code)VALUES($1,$2,$3,'NEARBY-'||$2::bigint::text,'Nearby comparison fixture','Other Market','Static',$4,$5,$6,$7,'Nearby','PA','00102')`, snap, id, vendor, status, row, lat, lon)
		exec(`INSERT INTO readmodel.inventory_markets(snapshot_id,unit_id,market_id)VALUES($1,$2,999)`, snap, id)
	}
	board(71000, 40.0201, -75, 1, 1, 1, 10000, 1000)
	for i := int64(1); i <= 62; i++ {
		var tab, daily any
		switch i % 3 {
		case 1:
			tab = 20000 + i
		case 2:
			daily = 500.25
		}
		lat := 40.0201 + float64(i)*.00003
		if i == 3 {
			lat = 40.0201 + 2*.00003
		}
		board(71000+i, lat, -75, 1, 1, 1, tab, daily)
	}
	board(71071, 40.0201, -75, 0, 1, 1, 20000, nil)
	board(71072, 40.0201, -75, 1, 0, 1, 20000, nil)
	board(71073, 0, 0, 1, 1, 1, 20000, nil)
	board(71074, 40.02011, -75, 1, 1, 901, 20000, nil)
	board(71075, 40.0201, -75, 1, 1, 902, 20000, nil)
	board(72000, 10, 179.99, 1, 1, 1, 10000, nil)
	board(72001, 10, -179.99, 1, 1, 1, 20000, nil)
	board(73000, 89.99, 0, 1, 1, 1, 10000, nil)
	board(73001, 89.99, 90, 1, 1, 1, 20000, nil)
	for _, bid := range []int64{71000, 72000, 73000, 71073, 71071, 71072} {
		entry := bid + 100000
		put("proposal_billboard", entry, map[string]any{"id": entry, "proposalId": 101, "billboardId": bid, "status": 2, "rowStatus": 1})
		exec(`INSERT INTO readmodel.campaign_media(snapshot_id,id,campaign_id,unit_id,status,row_status)VALUES($1,$2,101,$3,2,1)`, snap, entry, bid)
	}
	repo := NewPlanner(db)
	svc := services.NewPlannerService(repo, plannerTestRanker{}, services.NewGeographyService(NewGeography(db)))
	job, e := svc.Request(ctx, a, 101, planner.Request{RequestKey: "nearby-fixture-comparison-run", Criteria: planner.Criteria{Engine: "solver", Budget: "1000", Periods: "1", Units: 3, Strategy: "balanced", ZIPMode: "legacy"}})
	must(e)
	must(svc.ProcessOne(ctx))
	counts := func() string {
		var v string
		must(db.QueryRow(`SELECT jsonb_build_array((SELECT count(*) FROM campaign_media.entries),(SELECT count(*) FROM rfp.submission_lines),(SELECT count(*) FROM planner.provider_calls),(SELECT count(*) FROM planner.reviews),(SELECT count(*) FROM planner.review_receipts),(SELECT count(*) FROM record_audit.events))::text`).Scan(&v))
		return v
	}
	beforeReads := counts()
	q := planner.NearbyQuery{BoardID: 71000, RadiusMiles: 1, Limit: 50}
	d, e := svc.Nearby(ctx, a, 101, job.ID, q)
	must(e)
	if d.Total != 64 || !d.Truncated || len(d.Items) != 50 || d.Frozen != nil || d.Current.Impressions == nil || *d.Current.Impressions != 10000 || d.Current.AudienceSource != "tab18_plus" || d.Current.Facing != "North facing" || d.Current.Read != "Right hand read" {
		t.Fatalf("Nearby result %+v", d)
	}
	foundVendor, foundDEC, foundUnknown := false, false, false
	for i, b := range d.Items {
		if b.Board.ID >= 71071 && b.Board.ID != 71074 {
			t.Fatal("Hidden/deleted inventory included", b)
		}
		if i > 0 && (b.DistanceMiles < d.Items[i-1].DistanceMiles || b.DistanceMiles == d.Items[i-1].DistanceMiles && b.Board.ID < d.Items[i-1].Board.ID) {
			t.Fatal("Unstable ordering")
		}
		foundVendor = foundVendor || b.Board.VendorID == 901
		if b.AudienceSource == "dec_28" {
			foundDEC = true
			if b.Impressions == nil || *b.Impressions != 14007 {
				t.Fatal(b)
			}
		}
		foundUnknown = foundUnknown || b.Impressions == nil
	}
	if !foundVendor || !foundDEC || !foundUnknown || d.Statistics.Measured == 0 || d.Statistics.Estimated == 0 || d.Statistics.Unknown == 0 {
		t.Fatal("Audience/vendor sample incomplete", d.Statistics)
	}
	raw, _ := json.Marshal(d)
	if !json.Valid(raw) || strings.Contains(string(raw), "must-not-leak") || strings.Contains(string(raw), "privateKey") {
		t.Fatal("Private source fields leaked")
	}
	if d.Fingerprint == "" || d.SourceID != snap || d.ObservedAt.IsZero() {
		t.Fatal("Missing current snapshot evidence")
	}
	q.Limit = 10
	small, e := svc.Nearby(ctx, a, 101, job.ID, q)
	must(e)
	if small.Total != d.Total || len(small.Items) != 10 || small.Fingerprint == d.Fingerprint {
		t.Fatal("Truncation/fingerprint", small)
	}
	repeated, e := svc.Nearby(ctx, a, 101, job.ID, q)
	must(e)
	if repeated.Fingerprint != small.Fingerprint {
		t.Fatal("Read time contaminated content fingerprint")
	}
	q.BoardID = 72000
	q.RadiusMiles = 2
	cross, e := svc.Nearby(ctx, a, 101, job.ID, q)
	must(e)
	if cross.Current.Facing != "South facing" || cross.Current.Read != "Left hand read" {
		t.Fatal("Imported lookup fallback", cross.Current)
	}
	if len(cross.Items) != 1 || cross.Items[0].Board.ID != 72001 || cross.Items[0].DistanceMiles < 1 || cross.Items[0].DistanceMiles > 2 {
		t.Fatal("Antimeridian", cross)
	}
	q.BoardID = 73000
	polar, e := svc.Nearby(ctx, a, 101, job.ID, q)
	must(e)
	if len(polar.Items) != 1 || polar.Items[0].Board.ID != 73001 {
		t.Fatal("Polar radius", polar)
	}
	q.BoardID = 10001
	q.RadiusMiles = 1
	frozen, e := svc.Nearby(ctx, a, 101, job.ID, q)
	must(e)
	if frozen.Frozen == nil || frozen.Frozen.Impressions == nil || frozen.Current.Impressions != nil {
		t.Fatal("Frozen audience silently substituted into current generic comparison", frozen)
	}
	q.BoardID = 71073
	if _, e = svc.Nearby(ctx, a, 101, job.ID, q); e == nil {
		t.Fatal("Unknown coordinates accepted")
	}
	q.BoardID = 71071
	inactive, e := svc.Nearby(ctx, a, 101, job.ID, q)
	must(e)
	if inactive.Current.Board.Active {
		t.Fatal("Inactive starting record relabelled active")
	}
	q.BoardID = 71072
	if _, e = svc.Nearby(ctx, a, 101, job.ID, q); !errors.Is(e, services.ErrNotFound) {
		t.Fatal("Deleted starting record exposed", e)
	}
	q.BoardID = 71001
	if _, e = svc.Nearby(ctx, a, 101, job.ID, q); !errors.Is(e, services.ErrNotFound) {
		t.Fatal("Reference board gained run membership", e)
	}
	q.BoardID = 71000
	if _, e = svc.Nearby(ctx, a, 1, job.ID, q); !errors.Is(e, services.ErrNotFound) {
		t.Fatal("Cross-campaign", e)
	}
	if _, e = svc.Nearby(ctx, models.StaffProfile{ID: a.ID, Role: "vendor"}, 101, job.ID, q); !errors.Is(e, services.ErrForbidden) {
		t.Fatal("Vendor access", e)
	}
	for _, radius := range []float64{0, .09, 25.1, math.NaN(), math.Inf(1)} {
		q.RadiusMiles = radius
		if _, e = svc.Nearby(ctx, a, 101, job.ID, q); !errors.Is(e, services.ErrInvalidFilter) {
			t.Fatal("Unbounded radius", radius, e)
		}
	}
	q.RadiusMiles = 1
	q.Limit = 51
	if _, e = svc.Nearby(ctx, a, 101, job.ID, q); !errors.Is(e, services.ErrInvalidFilter) {
		t.Fatal("Unbounded limit", e)
	}
	q.Limit = 50
	if afterReads := counts(); afterReads != beforeReads {
		t.Fatal("Inspection mutated Media/RFP/provider/review/audit records", beforeReads, afterReads)
	}
	var failed int64
	must(db.QueryRow(`SELECT id FROM planner.runs WHERE campaign_id=101 AND state='failed' ORDER BY id LIMIT 1`).Scan(&failed))
	if _, e = svc.Nearby(ctx, a, 101, failed, q); !errors.Is(e, services.ErrConflict) {
		t.Fatal("Unfinished/failed run inspection", e)
	}
	must(svc.Cancel(ctx, a, 101, job.ID, true))
	if _, e = svc.Nearby(ctx, a, 101, job.ID, q); e != nil {
		t.Fatal("Archived inspection rejected", e)
	}
	t.Log("Verified nearby generic audience/source/unknown samples, exact totals/truncation/stable ordering, cross-vendor/context-only inventory, antimeridian/polar distances, frozen/current distinction, archived access and run/role validation")
}
