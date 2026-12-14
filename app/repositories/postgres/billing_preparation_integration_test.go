package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"gohst/app/billingprep"
	"gohst/app/models"
	"gohst/app/recordaudit"
	"gohst/app/services"
	"os"
	"strings"
	"testing"
)

func TestBillingPreparation(t *testing.T) {
	dsn := os.Getenv("DOA_PREPARATION_TEST_DSN")
	if dsn == "" {
		t.Skip("run scripts/verify_billing_preparation.py")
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
	var name string
	must(db.QueryRow(`SELECT current_database()`).Scan(&name))
	if !strings.HasPrefix(name, "doamanager_slice_test_") {
		t.Fatal("Disposable database required")
	}
	a := models.StaffProfile{Role: "admin"}
	must(db.QueryRow(`SELECT id,auth_version FROM users WHERE email='billing@example.invalid'`).Scan(&a.ID, &a.AuthVersion))
	ctx := recordaudit.WithAccount(context.Background(), a)
	exec := func(q string, args ...any) {
		t.Helper()
		tx, e := beginTrackedTx(ctx, db, nil, a, "PreparationFixture")
		must(e)
		defer tx.Rollback()
		_, e = tx.ExecContext(ctx, q, args...)
		must(e)
		must(tx.Commit())
	}
	var snap int64
	must(db.QueryRow(`SELECT snapshot_id FROM legacy.current_snapshot`).Scan(&snap))
	exec(`INSERT INTO crm.companies(id,name,type_id,email,phone,business_status,legacy_row_status,is_deleted)VALUES(2,'Preparation buyer',2,'','',1,1,false),(3,'Parent A',2,'','',1,1,false),(4,'Parent B',2,'','',1,1,false)`)
	exec(`UPDATE crm.companies SET legacy_id=id,source_snapshot_id=$1 WHERE id IN(2,3,4)`, snap)
	exec(`INSERT INTO legacy.records(snapshot_id,source_table,source_id,data)VALUES($1,'company',2,'{"quickbooksMemoTemplate":"","quickbooksMemoTemplateColumnsJSON":"[]"}'),($1,'company',3,'{"quickbooksMemoTemplate":"Estimate {3}; Dates {0}","quickbooksMemoTemplateColumnsJSON":"[\"3\",\"0\"]","billingPreference":"STANDARD"}'),($1,'company',4,'{"quickbooksMemoTemplate":"Other {3}","quickbooksMemoTemplateColumnsJSON":"[\"3\"]"}')`, snap)
	exec(`UPDATE readmodel.campaigns SET agency_id=2 WHERE id=1; UPDATE flights.records SET legacy_id=id WHERE kind='assignment' AND id=10`)
	exec(`INSERT INTO financial.snapshots(digest,captured_at,metadata,counts)VALUES(repeat('c',64),clock_timestamp(),'{}','{}');INSERT INTO financial.import SELECT true,id FROM financial.snapshots;INSERT INTO financial.relationships(snapshot_id,source_id,parent_id,child_id,row_status)SELECT snapshot_id,1,3,2,1 FROM financial.import UNION ALL SELECT snapshot_id,2,4,2,1 FROM financial.import`)
	exec(`INSERT INTO financial.source(snapshot_id,source_table,source_id,data)SELECT snapshot_id,'lu_agency_billing_code_type',3,'{"content":"Estimate code","rowStatus":1}'::jsonb FROM financial.import UNION ALL SELECT snapshot_id,'agency_billing_code',1,'{"billboardPopId":10,"billingDate":"2027-01-01","lineItemType":"MEDIA_COST","agencyBillingCodeType":3,"codeValue":"source-A","rowStatus":1}'::jsonb FROM financial.import UNION ALL SELECT snapshot_id,'agency_billing_code',2,'{"billboardPopId":10,"billingDate":"2027-01-01","lineItemType":"MEDIA_COST","agencyBillingCodeType":3,"codeValue":"source-B","rowStatus":1}'::jsonb FROM financial.import`)
	for i := int64(100); i < 130; i++ {
		exec(`INSERT INTO flights.records(kind,id,legacy_id,campaign_id,flight_id,creative_id,data)VALUES('assignment',$1,$1,1,1,5,'{"billboardId":1,"periodCost":"10","clientSpots":"1","installCost":"0","productionCost":"0"}')`, i)
	}
	exec(`INSERT INTO financial.relationships(snapshot_id,source_id,parent_source_id,child_id,row_status)SELECT snapshot_id,3,9999,2,1 FROM financial.import`)
	svc := services.NewBillingPreparationService(NewBillingPreparation(db))
	get := func(q billingprep.Query) billingprep.Report {
		t.Helper()
		r, e := svc.Page(ctx, a, 1, q)
		must(e)
		return r
	}
	r := get(billingprep.Query{})
	if len(r.Parents) != 3 || r.RowCount < 60 || r.Ready || !strings.Contains(strings.Join(r.Issues, " "), "Choose a parent") {
		t.Fatal("Missing full set or ambiguous inheritance", r.RowCount, r.Issues)
	}
	p := billingprep.Profile{Mode: "inherit", ParentID: 3, UnitPreference: "DOA_UNIT_ID", Revision: r.Profile.Revision}
	must(svc.Command(ctx, a, 1, billingprep.Command{Action: "profile", Fingerprint: r.Fingerprint, Reason: "Select verified parent billing template", Profile: &p}))
	r = get(billingprep.Query{})
	if r.Conflicts != 1 || len(r.Columns) != 1 || r.TemplateSource != "Parent agency Parent A" {
		t.Fatal("Inherited template/code conflict", r.Issues, r.TemplateSource, r.Conflicts)
	}
	var anchor billingprep.Row
	for _, v := range r.All {
		if v.AssignmentID == 10 && v.Kind == "MEDIA_COST" && v.Date == "2027-01-01" {
			anchor = v
		}
	}
	if anchor.Key == "" {
		t.Fatal("Canonical assignment not bound")
	}
	old := r.Fingerprint
	cmd := billingprep.Command{Action: "cells", Fingerprint: old, Reason: "Record literal zero estimate code", Edits: []billingprep.Edit{{RowKey: anchor.Key, Type: 3, Value: "0"}}}
	must(svc.Command(ctx, a, 1, cmd))
	if e = svc.Command(ctx, a, 1, cmd); !errors.Is(e, services.ErrConflict) {
		t.Fatal("Stale save accepted", e)
	}
	r = get(billingprep.Query{})
	if r.Conflicts != 0 {
		t.Fatal("Explicit resolution ignored")
	}
	count := func() int {
		var n int
		must(db.QueryRow(`SELECT count(*) FROM financial.preparation_cells`).Scan(&n))
		return n
	}
	before := count()
	if e = svc.Command(ctx, a, 1, billingprep.Command{Action: "cells", Fingerprint: r.Fingerprint, Reason: "Invalid batch must roll back", Edits: []billingprep.Edit{{RowKey: anchor.Key, Type: 3, Value: "bad"}, {RowKey: strings.Repeat("a", 64), Type: 3, Value: "foreign"}}}); e == nil || count() != before {
		t.Fatal("Invalid batch partially applied")
	}
	q := billingprep.Query{Kind: "MEDIA_COST", Sort: "date"}
	r = get(q)
	must(svc.Command(ctx, a, 1, billingprep.Command{Action: "copy_below", Fingerprint: r.Fingerprint, Query: q, Anchor: anchor.Key, Type: 3, Value: "all-page-copy", Reason: "Fill blank media codes across every matching page"}))
	r = get(q)
	copied := 0
	for _, v := range r.All {
		if v.Kind == "MEDIA_COST" && v.Key != anchor.Key && v.Cells[0].Value == "all-page-copy" {
			copied++
		}
	}
	if copied < 50 {
		t.Fatal("Copy only affected visible page", copied)
	}
	change := func(action, value string) {
		t.Helper()
		r = get(billingprep.Query{})
		must(svc.Command(ctx, a, 1, billingprep.Command{Action: "cells", Fingerprint: r.Fingerprint, Reason: "Verify retained override transition", Edits: []billingprep.Edit{{RowKey: anchor.Key, Type: 3, Action: action, Value: value}}}))
	}
	change("value", "")
	r = get(billingprep.Query{})
	for _, v := range r.All {
		if v.Key == anchor.Key && v.Cells[0].Origin != "cleared" {
			t.Fatal("Clear fell back to old source")
		}
	}
	change("restore", "")
	change("source", "")
	r = get(billingprep.Query{})
	if r.Conflicts != 1 {
		t.Fatal("Reset hid original ambiguity")
	}
	change("value", "=SUM(A1)")
	r = get(billingprep.Query{})
	raw, e := svc.CSV(ctx, a, 1, billingprep.Query{}, r.Fingerprint)
	must(e)
	if !strings.Contains(string(raw), "'=SUM(A1)") || !strings.Contains(string(raw), "Preparation only") {
		t.Fatal("CSV formula safety or artifact meaning lost")
	}
	if _, e = svc.CSV(ctx, a, 1, billingprep.Query{}, old); !errors.Is(e, services.ErrConflict) {
		t.Fatal("Stale export accepted")
	}
	original, e := svc.Source(ctx, a, 1, 1)
	must(e)
	var source map[string]any
	must(json.Unmarshal(original, &source))
	if source["codeValue"] != "source-A" {
		t.Fatal("Source was overwritten")
	}
	if _, e = svc.Source(ctx, a, 999, 1); e == nil {
		t.Fatal("Foreign campaign source access")
	}

	// Concurrent saves from the same reviewed version must have exactly one winner.
	r = get(billingprep.Query{})
	results := make(chan error, 2)
	for _, v := range []string{"concurrent-A", "concurrent-B"} {
		go func(value string) {
			results <- svc.Command(ctx, a, 1, billingprep.Command{Action: "cells", Fingerprint: r.Fingerprint, Reason: "Concurrent reviewed code save", Edits: []billingprep.Edit{{RowKey: anchor.Key, Type: 3, Value: value}}})
		}(v)
	}
	wins, conflicts := 0, 0
	for i := 0; i < 2; i++ {
		err := <-results
		if err == nil {
			wins++
		} else if errors.Is(err, services.ErrConflict) {
			conflicts++
		} else {
			t.Fatal(err)
		}
	}
	if wins != 1 || conflicts != 1 {
		t.Fatal("Concurrent edits overwrote each other", wins, conflicts)
	}

	// A changed rate invalidates a preparation export without discarding its codes.
	beforeRate := get(billingprep.Query{})
	var flightRevision int64
	must(db.QueryRow(`SELECT revision FROM flights.records WHERE kind='assignment' AND id=10`).Scan(&flightRevision))
	flights := services.NewFlightService(NewFlights(db))
	changed, err := flights.Change(ctx, a, 1, "assignment", 10, "updated", models.FlightChange{Revision: flightRevision, Fields: map[string]string{"periodCost": "100.02"}})
	must(err)
	if get(billingprep.Query{}).Fingerprint == beforeRate.Fingerprint {
		t.Fatal("Edited billing amount did not invalidate preparation")
	}
	if _, err = svc.CSV(ctx, a, 1, billingprep.Query{}, beforeRate.Fingerprint); !errors.Is(err, services.ErrConflict) {
		t.Fatal("Export accepted stale flight pricing", err)
	}
	_, err = flights.Change(ctx, a, 1, "assignment", 10, "updated", models.FlightChange{Revision: changed.Revision, Fields: map[string]string{"periodCost": "100.01"}})
	must(err)
	var clearContext bool
	must(db.QueryRow(`SELECT bool_and(record_kind IN('assignment','line') AND record_id>0 AND billing_date IS NOT NULL AND charge_type IN('MEDIA_COST','INSTALL_COST','PRODUCTION_COST')) FROM financial.preparation_cells`).Scan(&clearContext))
	if !clearContext {
		t.Fatal("Billing-code history lost its business identity")
	}
	var attributed bool
	must(db.QueryRow(`SELECT bool_and(actor_id=$1) FROM record_audit.events WHERE relation IN('financial.preparation_profiles','financial.preparation_cells')`, a.ID).Scan(&attributed))
	if !attributed {
		t.Fatal("Actor attribution missing")
	}
	bad := a
	bad.AuthVersion++
	if _, e = svc.Page(context.Background(), bad, 1, billingprep.Query{}); !errors.Is(e, services.ErrForbidden) {
		t.Fatal("Revoked account accepted", e)
	}
	var jobs, facts int
	must(db.QueryRow(`SELECT (SELECT count(*) FROM financial.quickbooks_jobs),(SELECT count(*) FROM financial.observations)`).Scan(&jobs, &facts))
	if jobs != 0 || facts != 0 {
		t.Fatal("Preparation issued financial activity")
	}
	t.Log(fmt.Sprintf("Preparation verified: %d full rows, %d all-page copies; parent ambiguity, source conflicts, zero values, atomic saves, stale guards, clear/restore/reset, canonical source, actor attribution and no accounting/provider mutations", r.RowCount, copied))
}
