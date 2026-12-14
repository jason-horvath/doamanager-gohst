package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"gohst/app/models"
	"gohst/app/planner"
	"gohst/app/purchases"
	"gohst/app/recordaudit"
	"gohst/app/services"
	"strings"
	"testing"
)

// Called only after the parent test checks the disposable database guard.
func verifyPurchaseHistory(t *testing.T, db *sql.DB, a models.StaffProfile) {
	t.Helper()
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	ctx := recordaudit.WithAccount(context.Background(), a)
	exec := func(q string, args ...any) {
		t.Helper()
		tx, e := beginTrackedTx(ctx, db, nil, a, "PurchaseHistoryFixture")
		must(e)
		defer tx.Rollback()
		_, e = tx.ExecContext(ctx, q, args...)
		if e != nil {
			t.Fatalf("Fixture SQL %s: %v", q, e)
		}
		must(tx.Commit())
	}
	var snapshot int64
	must(db.QueryRow(`SELECT snapshot_id FROM legacy.current_snapshot`).Scan(&snapshot))
	exec(`INSERT INTO readmodel.campaigns(snapshot_id,id,name,title,row_status,stage_id,job_stage_id,agency_id,client_id,start_raw,end_raw,start_date,end_date,due_raw,client_due_raw,created_raw,budget,brief) SELECT snapshot_id,103,'Purchase History Fixture','Purchase History Fixture',row_status,stage_id,job_stage_id,agency_id,client_id,start_raw,end_raw,start_date,end_date,due_raw,client_due_raw,created_raw,budget,brief FROM readmodel.campaigns WHERE snapshot_id=$1 AND id=102`, snapshot)
	exec(`INSERT INTO campaign.briefs(campaign_id,source_snapshot_id,source_content,content)VALUES(103,$1,'{}','{}');`, snapshot)
	exec(`INSERT INTO legacy.records(snapshot_id,source_table,source_id,data)VALUES($1,'proposal',103,'{"id":103}');`, snapshot)
	exec(`INSERT INTO readmodel.campaign_markets(snapshot_id,id,campaign_id,market_id,sort_order)VALUES($1,103,103,777,1)`, snapshot)
	exec(`INSERT INTO readmodel.rfp_ad_types(snapshot_id,source_row,campaign_id,type_id)VALUES($1,103,103,1)`, snapshot)
	exec(`INSERT INTO readmodel.rfp_availability(snapshot_id,id,campaign_id,unit_id,row_status,available,four_week_rate,production,installation,spots,start_raw,end_raw)VALUES($1,889998,103,81000,1,1,100,0,0,1,'2027-01-01','2027-01-28')`, snapshot)
	exec(`INSERT INTO legacy.records(snapshot_id,source_table,source_id,data)VALUES($1,'availability',889998,'{"id":889998,"proposalId":103,"billboardId":81000,"askingPrice":"100","available":1,"rowStatus":1}'),($1,'proposal_billboard',889999,'{"id":889999,"proposalId":103,"billboardId":81000,"status":1,"rowStatus":1,"vendorQuote":"100","clientRate":"500","spots":1}')`, snapshot)
	exec(`INSERT INTO readmodel.campaign_media(snapshot_id,id,campaign_id,unit_id,status,row_status,client_rate,vendor_quote,spots)VALUES($1,889999,103,81000,1,1,500,100,1)`, snapshot)
	// Every history campaign has the client; half also have this agency. No assignments.
	exec(`INSERT INTO readmodel.campaigns(snapshot_id,id,name,title,row_status,stage_id,job_stage_id,agency_id,client_id,start_raw,end_raw,start_date,end_date,due_raw,client_due_raw,created_raw,budget,brief)SELECT $1,87000+i,'Purchase evidence '||i,'Purchase evidence '||i,CASE WHEN i=63 THEN 0 ELSE 1 END,CASE WHEN i=62 THEN 1 ELSE 2 END,1,CASE WHEN i%2=0 THEN 2 ELSE 1 END,CASE WHEN i=65 THEN 1 ELSE 3 END,'','',CASE WHEN i=0 THEN NULL ELSE make_date(2020+(i%6)::int,1,1) END,'2027-01-28','','','','10000','{}' FROM generate_series(0,65)i`, snapshot)
	exec(`INSERT INTO readmodel.campaign_media(snapshot_id,id,campaign_id,unit_id,status,row_status,client_rate,vendor_quote,spots)SELECT $1,880000+i,87000+i,81000,CASE WHEN i=60 THEN 2 ELSE 1 END,CASE WHEN i=61 THEN 0 ELSE 1 END,CASE WHEN i=0 THEN NULL WHEN i=1 THEN 0 WHEN i=2 THEN -1 ELSE 100+i::numeric/10000 END,50+i::numeric/10000,2 FROM generate_series(0,65)i`, snapshot)
	exec(`INSERT INTO readmodel.campaign_media(snapshot_id,id,campaign_id,unit_id,status,row_status,client_rate,vendor_quote,spots)VALUES($1,888888,87004,81000,1,1,123.4567,51.2345,3)`, snapshot)
	// Overlay one source entry, without double-counting its original; one native deleted context.
	exec(`INSERT INTO campaign.briefs(campaign_id,source_snapshot_id,source_content,content)SELECT id,$1,'{}','{}' FROM readmodel.campaigns WHERE snapshot_id=$1 AND id IN(87004,87064)`, snapshot)
	exec(`INSERT INTO campaign_media.entries(id,campaign_id,unit_id,source_snapshot_id,data,updated_by)VALUES(880004,87004,81000,$1,'{"status":1,"rowStatus":1,"clientRate":"222.2222","vendorQuote":"77.7777","spots":4}',$2),(880064,87064,81000,$1,'{"status":1,"rowStatus":0,"clientRate":"999","vendorQuote":"9","spots":1}',$2)`, snapshot, a.ID)
	history := services.NewPurchaseHistoryService(NewPurchaseHistory(db))
	q := purchases.Query{BoardID: 81000}
	get := func(q purchases.Query) purchases.Report {
		t.Helper()
		v, e := history.Inspect(ctx, a, 103, q)
		must(e)
		return v
	}
	report := get(q)
	if *report.Counts.Client != 60 || *report.Counts.Agency != 30 || *report.Counts.Campaigns != 60 || *report.Counts.Entries != 61 || report.QualifiedEntries != 61 || report.ContextEntries != 5 || report.Total != 61 || len(report.Items) != 25 || report.UnknownDates != 1 {
		t.Fatalf("Canonical source/native history: %+v", report)
	}
	if report.ClientRates.Positive != 58 || report.ClientRates.Zero != 1 || report.ClientRates.Negative != 1 || report.ClientRates.Unknown != 1 || *report.ClientRates.Max != "222.2222" || report.Quote == nil || report.Quote.Status != "available" || report.VendorDifference == nil {
		t.Fatalf("Rate and quote evidence: %+v", report)
	}
	ids := map[int64]bool{}
	for page := 1; page <= 3; page++ {
		v := get(purchases.Query{BoardID: 81000, Page: page, Fingerprint: report.Fingerprint})
		for _, row := range v.Items {
			if ids[row.ID] || row.CampaignID == 103 || !row.Qualified {
				t.Fatal("Own/duplicate/context record leaked")
			}
			ids[row.ID] = true
		}
	}
	if len(ids) != 61 {
		t.Fatal("Incomplete paged history", len(ids))
	}
	// Details do not change full counts or benchmark cohort.
	v := get(purchases.Query{BoardID: 81000, State: "context", Fingerprint: report.Fingerprint})
	if v.Total != 5 || len(v.Items) != 5 || *v.ClientRates.Median != *report.ClientRates.Median {
		t.Fatal("Context filter changed benchmarks", v)
	}
	v = get(purchases.Query{BoardID: 81000, Sort: "client_rate"})
	if v.Items[0].ID != 880004 || !v.Items[0].Native || v.Items[0].UpdatedAt == nil || v.Items[0].Revision != 1 || *v.Items[0].ClientRate != "222.2222" {
		t.Fatal("Native precedence/exact rate", v.Items[0])
	}
	v = get(purchases.Query{BoardID: 81000, Party: "agency"})
	if v.ScopeEntries != 34 || v.QualifiedEntries != 31 || *v.Counts.Client != 60 {
		t.Fatal("Agency scope and all-date counts", v)
	}
	v = get(purchases.Query{BoardID: 81000, From: "2022-01-01", To: "2022-12-31"})
	if v.UnknownDates != 0 || len(v.Years) != 1 || v.Years[0].Year != "2022" || *v.Counts.Client != 60 {
		t.Fatal("Date cohort", v)
	}
	v = get(purchases.Query{BoardID: 81000, Search: "Purchase evidence 4", Sort: "vendor_rate"})
	if v.Total == 0 || *v.VendorRates.Median != *report.VendorRates.Median {
		t.Fatal("Detail search changed cohort")
	}
	// Missing flight import does not turn known selected won-Media purchases into unknown.
	var flightSnapshot int64
	must(db.QueryRow(`SELECT snapshot_id FROM flights.import`).Scan(&flightSnapshot))
	exec(`DELETE FROM flights.import`)
	v = get(q)
	if v.FlightsImported || v.Items[0].Assignments != nil || *v.Counts.Client != 60 {
		t.Fatal("Flight import incorrectly controls purchases")
	}
	exec(`INSERT INTO flights.import(singleton,snapshot_id)VALUES(true,$1)`, flightSnapshot)
	// Request/worker capture pins the new purchase policy and exact same counts.
	svc := services.NewPlannerService(NewPlanner(db), plannerTestRanker{}, services.NewGeographyService(NewGeography(db)))
	job, e := svc.Request(ctx, a, 103, planner.Request{RequestKey: "purchase-history-fixture-0001", Criteria: planner.Criteria{Engine: "solver", Budget: "1000.00", Periods: "1", Units: 2, Strategy: "balanced", AnchorMode: "auto", ZIPMode: "prefer", BorderMiles: 2, Objective: "Purchase history fixture"}})
	must(e)
	must(svc.ProcessOne(ctx))
	job, e = svc.Job(ctx, a, 103, job.ID)
	must(e)
	if job.State != "ready" {
		t.Fatal(job.State, job.Error)
	}
	v = get(purchases.Query{BoardID: 81000, RunID: job.ID})
	if v.Frozen == nil || *v.Frozen.Client != 60 || v.FrozenPolicy != purchases.PolicyVersion {
		t.Fatal("Frozen count capture", v)
	}
	// Current evidence changes without changing frozen counts or previously saved source.
	exec(`UPDATE campaign_media.entries SET data=jsonb_set(data,'{clientRate}','"333.3333"'),revision=revision+1 WHERE id=880004`)
	_, e = history.Inspect(ctx, a, 103, purchases.Query{BoardID: 81000, Fingerprint: report.Fingerprint})
	if !errors.Is(e, services.ErrConflict) {
		t.Fatal("Mixed evidence pages accepted", e)
	}
	exec(`UPDATE readmodel.campaigns SET agency_id=1,client_id=1 WHERE snapshot_id=$1 AND id=103`, snapshot)
	v = get(purchases.Query{BoardID: 81000, RunID: job.ID})
	if v.ClientID != 3 || *v.Frozen.Client != 60 || *v.Counts.Client != 60 {
		t.Fatal("Captured party context changed", v)
	}
	current := get(q)
	if current.ClientID != 1 || *current.Counts.Client != 1 {
		t.Fatal("Current party context", current)
	}
	exec(`UPDATE readmodel.campaigns SET agency_id=2,client_id=3 WHERE snapshot_id=$1 AND id=103`, snapshot)
	must(svc.Cancel(ctx, a, 103, job.ID, true))
	_ = get(purchases.Query{BoardID: 81000, RunID: job.ID})
	// Keep a nonarchived run for the browser fixture; archived history remains inspectable.
	job, e = svc.Request(ctx, a, 103, planner.Request{RequestKey: "purchase-history-fixture-0002", Criteria: job.Criteria})
	must(e)
	must(svc.ProcessOne(ctx))
	for _, invalid := range []purchases.Query{{BoardID: 81000, Party: "other"}, {BoardID: 81000, From: "2026-02-30"}, {BoardID: 81000, From: "2026-12-01", To: "2026-01-01"}, {BoardID: 81000, Fingerprint: "bad"}, {BoardID: 81000, Page: -1}, {BoardID: -1}} {
		if _, e = history.Inspect(ctx, a, 103, invalid); !errors.Is(e, services.ErrInvalidFilter) {
			t.Fatal("Invalid filter accepted", invalid, e)
		}
	}
	if _, e = history.Inspect(ctx, models.StaffProfile{Role: "vendor"}, 103, q); !errors.Is(e, services.ErrForbidden) {
		t.Fatal("Vendor history access", e)
	}
	if _, e = history.Inspect(ctx, a, 101, purchases.Query{BoardID: 81000, RunID: job.ID}); !errors.Is(e, services.ErrNotFound) {
		t.Fatal("Cross campaign run", e)
	}
	if _, e = history.Inspect(ctx, a, 103, purchases.Query{BoardID: 123456789, RunID: job.ID}); !errors.Is(e, services.ErrNotFound) {
		t.Fatal("Unrelated run board", e)
	}
	workspace, e := history.Page(ctx, a, 103, 1, "DISC-81000", "active", 0)
	must(e)
	if workspace.Total != 1 || len(workspace.Subjects) != 1 || *workspace.Subjects[0].Counts.Client != 60 {
		t.Fatal("Workspace batch", workspace)
	}
	// Bounded cohorts fail explicitly rather than reporting partial benchmarks.
	exec(`INSERT INTO readmodel.campaign_media(snapshot_id,id,campaign_id,unit_id,status,row_status,client_rate,vendor_quote,spots)SELECT $1,900000000+i,87000,81002,1,1,100,50,1 FROM generate_series(1,10001)i`, snapshot)
	_, e = history.Inspect(ctx, a, 103, purchases.Query{BoardID: 81002})
	var validation *services.ValidationError
	if !errors.As(e, &validation) || !strings.Contains(validation.Fields["_form"], "10,000") {
		t.Fatal("Incomplete over-limit cohort accepted", e)
	}
	// Missing identities are unknown, never invented zero counts.
	exec(`UPDATE readmodel.campaigns SET agency_id=0,client_id=0 WHERE snapshot_id=$1 AND id=103`, snapshot)
	unknown := get(q)
	if unknown.Counts.Agency != nil || unknown.Counts.Client != nil || unknown.Counts.Campaigns != nil || unknown.Total != 0 {
		t.Fatal("Unknown party identity became zero purchase history")
	}
	exec(`UPDATE readmodel.campaigns SET agency_id=2,client_id=3 WHERE snapshot_id=$1 AND id=103`, snapshot)
	// Legacy queued inputs may be inspected as evidence, but cannot score or retry
	// with a purchase definition that the current application no longer uses.
	exec(`INSERT INTO planner.runs(campaign_id,actor_id,auth_version,request_key,request_hash,criteria,payload,fingerprint)SELECT campaign_id,actor_id,auth_version,'purchase-policy-old-capture',repeat('a',64),jsonb_set(criteria,'{objective}','"Legacy purchase policy fixture"'),payload-'purchase_history_version',fingerprint FROM planner.runs WHERE id=$1`, job.ID)
	var oldID int64
	must(db.QueryRow(`SELECT id FROM planner.runs WHERE request_key='purchase-policy-old-capture'`).Scan(&oldID))
	if e = svc.ProcessOne(ctx); e == nil || !strings.Contains(e.Error(), "old purchase history") {
		t.Fatal("Old purchase policy was scored", e)
	}
	old, e := svc.Job(ctx, a, 103, oldID)
	must(e)
	if old.State != "failed" || !strings.Contains(old.Error, "fresh planning run") {
		t.Fatal("Old input failure was unclear", old.State, old.Error)
	}
	_, e = svc.Request(ctx, a, 103, planner.Request{RequestKey: "purchase-policy-retry-denied", RetryOf: oldID})
	if !errors.As(e, &validation) || !strings.Contains(validation.Fields["_form"], "purchase-history policy") {
		t.Fatal("Old policy retry accepted", e)
	}
	// Count evidence reads do not produce entity mutations.
	var before, after int64
	must(db.QueryRow(`SELECT count(*) FROM record_audit.events`).Scan(&before))
	_ = get(q)
	must(db.QueryRow(`SELECT count(*) FROM record_audit.events`).Scan(&after))
	if before != after {
		t.Fatal("History inspection mutated entities")
	}
	t.Log("Purchase history: canonical won selections independent of assignments; exact parties/source-native precedence; duplicate campaigns; retained states; exact rates/dates; frozen/current context; archive/access/pagination/fingerprint; no read mutations")
	raw, _ := json.Marshal(map[string]any{"counts": report.Counts, "qualified_entries": report.QualifiedEntries, "retained_entries": report.ContextEntries, "fixture_run": job.ID})
	t.Log(fmt.Sprintf("purchase_fixture %s", raw))
}
