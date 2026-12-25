package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"gohst/app/models"
	"gohst/app/recordaudit"
	"gohst/app/services"
	"os"
	"strings"
	"testing"
)

func TestCampaignMap(t *testing.T) {
	dsn := os.Getenv("DOA_MAP_TEST_DSN")
	if dsn == "" {
		t.Skip("run scripts/verify_campaign_map.py")
	}
	db, e := sql.Open("postgres", dsn)
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	var name string
	if e = db.QueryRow(`SELECT current_database()`).Scan(&name); e != nil || !strings.HasPrefix(name, "doamanager_slice_test_") {
		t.Fatal("disposable database required", e)
	}
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	exec := func(q string, args ...any) { t.Helper(); _, e := db.Exec(q, args...); must(e) }
	exec(`INSERT INTO roles(name)VALUES('admin')ON CONFLICT DO NOTHING`)
	a := models.StaffProfile{Role: "admin"}
	must(db.QueryRow(`INSERT INTO users(firstname,lastname,email,password_hash,role_id) VALUES('Map','Tester','map@example.invalid','unused',(SELECT id FROM roles WHERE name='admin')) RETURNING id,auth_version`).Scan(&a.ID, &a.AuthVersion))
	ctx := recordaudit.WithAccount(context.Background(), a)
	var snap int64
	must(db.QueryRow(`INSERT INTO legacy.snapshots(digest,source,captured_at,metadata) VALUES(repeat('c',64),'doa_manager',clock_timestamp(),'{}') RETURNING id`).Scan(&snap))
	exec(`INSERT INTO legacy.current_snapshot VALUES(true,$1)`, snap)
	exec(`INSERT INTO crm.companies(id,name,type_id,email,phone,business_status,legacy_row_status,is_deleted) VALUES(1,'Map Vendor',3,'','',1,1,false),(2,'Map Agency',2,'','',1,1,false),(3,'Map Client',1,'','',1,1,false)`)
	exec(`INSERT INTO readmodel.campaigns(snapshot_id,id,name,title,row_status,stage_id,job_stage_id,agency_id,client_id,start_raw,end_raw,due_raw,client_due_raw,created_raw,budget,brief) SELECT $1,i,'Map Fixture '||i,'Map Fixture '||i,CASE WHEN i=4 THEN 0 ELSE 1 END,2,CASE WHEN i IN(1,3)THEN 1 ELSE 2 END,CASE WHEN i=5 THEN 99 ELSE 2 END,CASE WHEN i=5 THEN 99 ELSE 3 END,'','','','','','','{}'::jsonb FROM generate_series(1,6)i`, snap)
	exec(`INSERT INTO campaign.briefs(campaign_id,source_snapshot_id,source_content,content) VALUES(1,$1,'{}','{}')`, snap)
	exec(`INSERT INTO readmodel.markets(snapshot_id,id,name,short_name) VALUES($1,1,'Map Fixture Market','Map Market')`, snap)
	source := func(table string, id int64, v any) {
		t.Helper()
		b, e := json.Marshal(v)
		must(e)
		exec(`INSERT INTO legacy.records(snapshot_id,source_table,source_id,data)VALUES($1,$2,$3,$4)`, snap, table, id, b)
	}
	source("proposal", 1, map[string]any{"id": 1, "maxClientProximity": "10", "locationRadius1": "1", "vendorOnMap": 1, "billingTypeId": 1})
	source("lu_market", 1, map[string]any{"id": 1, "dmaShort": "Map Market", "latitude": "40", "longitude": "-75"})
	for _, v := range []struct {
		id            int64
		digital, show string
	}{{1, "1", "1"}, {2, "0", "0"}, {3, "0", "1"}} {
		source("lu_advertisingtype", v.id, map[string]any{"id": v.id, "content": "Map format", "isDigital": v.digital, "showOnMapPDF": v.show})
	}
	for i := int64(1); i <= 5; i++ {
		lat := "40"
		typ := int64(1)
		row := 1
		if i == 2 {
			lat = "40.02"
			typ = 3
		}
		if i == 3 {
			lat = ""
		}
		if i == 4 {
			row = 0
		}
		if i == 5 {
			typ = 2
		}
		source("billboard", i, map[string]any{"id": i, "unitNumber": "MAP-00" + string(rune('0'+i)), "locationName": "Map board", "companyId": 1, "marketId": 1, "typeId": typ, "latitude": lat, "longitude": "-75", "rowStatus": row, "locationImgType": 1, "height": "120", "width": "240", "address": "Test address"})
		exec(`INSERT INTO readmodel.inventory(snapshot_id,id,company_id,unit_number,status,row_status)VALUES($1,$2,1,'MAP-'||$2::bigint::text,1,$3)`, snap, i, row)
	}
	for i := int64(1); i <= 7; i++ {
		board := i - 1
		if i == 1 {
			board = 1
		}
		status, keep := 1, 0
		if i == 3 {
			status, keep = 2, 1
		}
		source("proposal_billboard", i, map[string]any{"id": i, "proposalId": 1, "billboardId": board, "status": status, "rowStatus": 1, "leaveOnMap": keep})
		exec(`INSERT INTO readmodel.campaign_media(snapshot_id,id,campaign_id,unit_id,status,row_status)VALUES($1,$2,1,$3,$4,1)`, snap, i, board, status)
	}
	exec(`INSERT INTO flights.snapshots(digest,captured_at,metadata,counts)VALUES(repeat('c',64),clock_timestamp(),'{}','{}');INSERT INTO flights.import SELECT true,id FROM flights.snapshots`)
	exec(`INSERT INTO flights.records(kind,id,campaign_id,data,is_deleted)VALUES('assignment',100,2,'{"billboardId":1}',false),('assignment',101,2,'{"billboardId":1}',false),('assignment',102,3,'{"billboardId":1}',false),('assignment',103,4,'{"billboardId":1}',false),('assignment',104,5,'{"billboardId":1}',false),('assignment',105,6,'{"billboardId":1}',true)`)
	exec(`INSERT INTO readmodel.campaign_media(snapshot_id,id,campaign_id,unit_id,status,row_status) SELECT $1,100+i,i,1,1,1 FROM generate_series(2,6)i`, snap)
	exec(`INSERT INTO readmodel.campaign_media(snapshot_id,id,campaign_id,unit_id,status,row_status)VALUES($1,200,2,1,1,1)`, snap)
	exec(`INSERT INTO rfp_coverage.snapshots(digest,captured_at,metadata,counts)VALUES(repeat('c',64),clock_timestamp(),'{}','{}');INSERT INTO rfp_coverage.import SELECT true,id FROM rfp_coverage.snapshots`)
	target := func(table string, id int64, v any) {
		t.Helper()
		b, e := json.Marshal(v)
		must(e)
		exec(`INSERT INTO rfp_coverage.source(snapshot_id,source_table,source_id,data)SELECT snapshot_id,$1,$2,$3 FROM rfp_coverage.import`, table, id, b)
	}
	for _, l := range []struct{ id, owner int64 }{{1, 3}, {2, 99}, {3, 0}} {
		target("location_lists", l.id, map[string]any{"id": l.id, "company_id": l.owner, "createdByApi": 0, "rowStatus": 1})
	}
	for i, list := range []int64{1, 1, 2, 3} {
		target("proposal_locations", int64(i+1), map[string]any{"proposalId": 1, "locationListId": list})
	}
	for _, l := range []struct {
		id, list int64
		lat      string
		status   int
	}{{1, 1, "40.001", 1}, {2, 2, "40.001", 1}, {3, 3, "50", 1}, {4, 1, "40.001", 0}, {5, 1, "0", 1}, {6, 1, "malformed", 1}} {
		target("location", l.id, map[string]any{"id": l.id, "locationListId": l.list, "locationName": "Client target", "latitude": l.lat, "longitude": "-75", "rowStatus": l.status, "address": "Target address"})
	}
	svc := services.NewCampaignMapService(NewCampaignMap(db))
	d, e := svc.Page(ctx, a, 1, models.CampaignMapFilter{})
	must(e)
	if d.BoardTotal != 7 || d.UniqueBoards != 6 || d.PinTotal != 2 || d.TargetTotal != 1 || d.Unmapped != 4 || d.MapOnly != 1 {
		t.Fatal("geographic scope/dedupe/owner rules", d)
	}
	for _, b := range d.Boards {
		if b.ID == 1 && (*b.PreviousAgency != 1 || *b.PreviousClient != 1 || b.InRange != 1) {
			t.Fatal("duplicated/completed/deleted purchase counts", b)
		}
	}
	first := d.Fingerprint
	media := services.NewCampaignMediaService(NewCampaignMedia(db))
	keep := false
	_, e = media.Apply(ctx, a, 1, models.MediaCommand{Action: "remove", RequestKey: "map-native-overlay-removal-0001", Reason: "Review map-only visibility", LeaveOnMap: &keep, Choices: []models.MediaChoice{{ID: 3, Revision: 0}}})
	must(e)
	d, e = svc.Page(ctx, a, 1, models.CampaignMapFilter{})
	must(e)
	if d.BoardTotal != 6 || d.Fingerprint == first {
		t.Fatal("map ignored native overlay", d)
	}
	if _, e = svc.Points(ctx, a, 1, models.CampaignMapFilter{}, first); !errors.Is(e, services.ErrConflict) {
		t.Fatal("stale map accepted", e)
	}
	var actor int64
	must(db.QueryRow(`SELECT actor_id FROM campaign_media.audit WHERE record_id=3 ORDER BY id DESC LIMIT 1`).Scan(&actor))
	if actor != a.ID {
		t.Fatal("map-input edit actor missing")
	}
	keep = true
	_, e = media.Apply(ctx, a, 1, models.MediaCommand{Action: "remove", RequestKey: "map-native-overlay-restore-0001", Reason: "Restore reviewed map-only location", LeaveOnMap: &keep, Choices: []models.MediaChoice{{ID: 3, Revision: 1}}})
	must(e)
	bad := a
	bad.AuthVersion++
	if _, e = svc.Page(context.Background(), bad, 1, models.CampaignMapFilter{}); !errors.Is(e, services.ErrForbidden) {
		t.Fatal("stale account accepted", e)
	}
	if _, e = svc.Page(ctx, a, 1, models.CampaignMapFilter{MarketID: 999}); !errors.Is(e, services.ErrNotFound) {
		t.Fatal("foreign market scope", e)
	}
	exec(`DELETE FROM rfp_coverage.import`)
	d, e = svc.Page(ctx, a, 1, models.CampaignMapFilter{})
	must(e)
	if !d.TargetIncomplete || d.TargetTotal != 0 || d.TargetCapturedAt != nil {
		t.Fatal("missing target cohort became known empty", d)
	}
	exec(`INSERT INTO rfp_coverage.import SELECT true,id FROM rfp_coverage.snapshots`)
	exec(`DELETE FROM flights.import`)
	d, e = svc.Page(ctx, a, 1, models.CampaignMapFilter{})
	must(e)
	for _, b := range d.Boards {
		if b.PreviousAgency != nil || b.PreviousClient != nil {
			t.Fatal("missing history became zero", b)
		}
	}
	exec(`INSERT INTO flights.import SELECT true,id FROM flights.snapshots`)
	exec(`INSERT INTO readmodel.campaign_media(snapshot_id,id,campaign_id,unit_id,status,row_status) SELECT $1,i,1,1,1,1 FROM generate_series(1000,21001)i`, snap)
	_, e = svc.Page(ctx, a, 1, models.CampaignMapFilter{})
	var validation *services.ValidationError
	if !errors.As(e, &validation) {
		t.Fatal("oversized map silently truncated", e)
	}
	exec(`DELETE FROM readmodel.campaign_media WHERE campaign_id=1 AND id>=1000`)

}
