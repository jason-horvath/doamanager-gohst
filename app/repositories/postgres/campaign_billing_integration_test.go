package postgres

import (
	"context"
	"database/sql"
	"errors"
	"gohst/app/models"
	"gohst/app/recordaudit"
	"gohst/app/services"
	"os"
	"strings"
	"testing"
)

func TestCampaignBilling(t *testing.T) {
	dsn := os.Getenv("DOA_BILLING_TEST_DSN")
	if dsn == "" {
		t.Skip("run scripts/verify_campaign_billing.py")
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
	exec(`INSERT INTO roles(name) VALUES('admin') ON CONFLICT DO NOTHING`)
	a := models.StaffProfile{Role: "admin"}
	must(db.QueryRow(`INSERT INTO users(firstname,lastname,email,password_hash,role_id) VALUES('Billing','Tester','billing@example.invalid','unused',(SELECT id FROM roles WHERE name='admin')) RETURNING id,auth_version`).Scan(&a.ID, &a.AuthVersion))
	ctx := recordaudit.WithAccount(context.Background(), a)
	var snap int64
	must(db.QueryRow(`INSERT INTO legacy.snapshots(digest,source,captured_at,metadata) VALUES(repeat('b',64),'doa_manager',clock_timestamp(),'{}') RETURNING id`).Scan(&snap))
	exec(`INSERT INTO legacy.current_snapshot VALUES(true,$1)`, snap)
	exec(`INSERT INTO legacy.records(snapshot_id,source_table,source_id,data) VALUES($1,'proposal',1,'{"billingTypeId":1,"billingTime":1}'),($1,'billboard',1,'{"unitNumber":"BILLING-001","companyId":1,"marketId":1}')`, snap)
	exec(`INSERT INTO crm.companies(id,name,type_id,email,phone,business_status,legacy_row_status,is_deleted) VALUES(1,'Billing Vendor',3,'','',1,1,false)`)
	exec(`INSERT INTO readmodel.campaigns(snapshot_id,id,name,title,row_status,stage_id,job_stage_id,start_raw,end_raw,due_raw,client_due_raw,created_raw,budget,brief) VALUES($1,1,'Billing Fixture','Billing Fixture',1,2,1,'','','','','','','{}')`, snap)
	exec(`INSERT INTO campaign.briefs(campaign_id,source_snapshot_id,source_content,content) VALUES(1,$1,'{}','{}')`, snap)
	exec(`INSERT INTO readmodel.campaign_media(snapshot_id,id,campaign_id,unit_id,status,row_status) VALUES($1,1,1,1,1,1),($1,2,1,1,1,1)`, snap)
	exec(`INSERT INTO flights.snapshots(digest,captured_at,metadata,counts) VALUES(repeat('b',64),clock_timestamp(),'{}','{}');INSERT INTO flights.import SELECT true,id FROM flights.snapshots`)
	exec(`INSERT INTO contracts.snapshots(digest,captured_at,metadata,counts) VALUES(repeat('b',64),clock_timestamp(),'{}','{}');INSERT INTO contracts.import SELECT true,id FROM contracts.snapshots`)
	exec(`INSERT INTO flights.records(kind,id,campaign_id,flight_id,data) VALUES('flight',1,1,0,'{"name":"Billing flight","startDate":"2027-01-01","endDate":"2027-02-04","periods":"1.25","isBillable":1}'),('assignment',10,1,1,'{"billboardId":1,"periodCost":"100.01","clientSpots":"1.5","installCost":"10.25","productionCost":"20.50"}')`)
	exec(`INSERT INTO flights.records(kind,id,campaign_id,flight_id,data) VALUES('creative',5,1,1,'{"name":"Billing creative"}');UPDATE flights.records SET creative_id=5 WHERE kind='assignment' AND id=10`)
	exec(`INSERT INTO contracts.records(kind,id,campaign_id,party_id,data) VALUES('line',20,1,1,'{"unitNumber":"Custom fee","clientPeriodCost":"5","quantity":"999","periods":"1","startDate":"2027-01-01","endDate":"2027-01-28"}')`)
	svc := services.NewCampaignBillingService(NewCampaignBilling(db))
	d, e := svc.Page(ctx, a, 1, models.BillingFilter{})
	must(e)
	if !d.Ready || d.Total != "223.27" || d.ChargeTotal != 3 || d.RowTotal != 2 || d.IssueTotal != 1 || d.Rows[0].Market != "" {
		t.Fatal("projection/source joins", d)
	}
	first := d.Fingerprint
	fsvc := services.NewFlightService(NewFlights(db))
	updated, e := fsvc.Change(ctx, a, 1, "assignment", 10, "updated", models.FlightChange{Revision: 1, Fields: map[string]string{"periodCost": "200.01"}})
	must(e)
	if updated.Revision != 2 {
		t.Fatal("native edit revision")
	}
	d, e = svc.Page(ctx, a, 1, models.BillingFilter{})
	must(e)
	if d.Total != "410.77" || d.Fingerprint == first {
		t.Fatal("current native edit ignored", d)
	}
	if _, e = svc.CSV(ctx, a, 1, models.BillingFilter{}, first); !errors.Is(e, services.ErrConflict) {
		t.Fatal("stale export accepted", e)
	}
	history, e := fsvc.History(ctx, a, 1, 1)
	must(e)
	if len(history.History.Items) == 0 || history.History.Items[0].ActorID != a.ID || history.History.Items[0].CreatedAt.IsZero() || !strings.Contains(string(history.History.Items[0].After), "200.01") {
		t.Fatal("missing native edit history")
	}
	_, e = fsvc.Change(ctx, a, 1, "assignment", 10, "deleted", models.FlightChange{Revision: 2})
	must(e)
	d, e = svc.Page(ctx, a, 1, models.BillingFilter{})
	must(e)
	if d.Total != "5.00" || d.ChargeTotal != 1 {
		t.Fatal("soft-deleted assignment still billed", d)
	}
	_, e = fsvc.Change(ctx, a, 1, "assignment", 10, "restored", models.FlightChange{Revision: 3})
	must(e)
	if _, e = svc.Page(ctx, a, 1, models.BillingFilter{FlightID: 999}); !errors.Is(e, services.ErrNotFound) {
		t.Fatal("foreign flight accepted", e)
	}
	bad := a
	bad.AuthVersion++
	if _, e = svc.Page(context.Background(), bad, 1, models.BillingFilter{}); !errors.Is(e, services.ErrForbidden) {
		t.Fatal("stale account accepted", e)
	}
	// Restore fixture price through the same audited command for browser assertions.
	_, e = fsvc.Change(ctx, a, 1, "assignment", 10, "updated", models.FlightChange{Revision: 4, Fields: map[string]string{"periodCost": "100.01"}})
	must(e)
}
