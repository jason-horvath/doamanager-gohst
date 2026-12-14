package postgres

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"gohst/app/finance"
	"gohst/app/migration"
	"gohst/app/models"
	"gohst/app/purchases"
	"gohst/app/recordaudit"
	"gohst/app/services"
	"gohst/app/storage"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestFinancial(t *testing.T) {
	dsn := os.Getenv("DOA_FINANCIAL_TEST_DSN")
	if dsn == "" {
		t.Skip("run scripts/verify_financial.py")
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
		tx, e := beginTrackedTx(ctx, db, nil, a, "FinancialFixture")
		must(e)
		defer tx.Rollback()
		if _, e = tx.ExecContext(ctx, q, args...); e != nil {
			t.Fatalf("Fixture SQL %s: %v", q, e)
		}
		must(tx.Commit())
	}
	// Reconcile the entire real read-only source file in an isolated target first.
	source := os.Getenv("DOA_FINANCIAL_SOURCE")
	if source != "" {
		result, e := migration.ImportFinancial(ctx, db, source)
		must(e)
		if result.Counts["association"] != 572 || result.Counts["quickbooks_export"] != 618 || result.Counts["billing_data"] != 0 {
			t.Fatal("Unexpected real source inventory", result.Counts)
		}
		same, e := migration.ImportFinancial(ctx, db, source)
		must(e)
		if !same.Existing || same.SnapshotID != result.SnapshotID {
			t.Fatal("Import replay duplicated evidence")
		}
		for table, count := range result.Counts {
			var n int64
			must(db.QueryRow(`SELECT count(*) FROM financial.source WHERE snapshot_id=$1 AND source_table=$2`, result.SnapshotID, table).Scan(&n))
			if n != count {
				t.Fatal("Source rows omitted", table)
			}
		}
		var n int64
		must(db.QueryRow(`SELECT count(*) FROM financial.observations WHERE snapshot_id=$1`, result.SnapshotID).Scan(&n))
		if n < 618 {
			t.Fatal("Export facts missing", n)
		}
		t.Logf("Real source preserved: 572 relationships, 618 exports, zero billing-data rows; %d scalar financial observations", n)
	}
	var snapshot int64
	must(db.QueryRow(`SELECT snapshot_id FROM legacy.current_snapshot`).Scan(&snapshot))
	exec(`UPDATE crm.companies SET legacy_id=id WHERE id IN(1,2,3)`)
	exec(`INSERT INTO crm.companies(id,legacy_id,name,type_id,email,phone,business_status,legacy_row_status,is_deleted)VALUES(20,20,'Agency sibling',2,'','',1,1,false),(21,21,'Agency parent A',2,'','',1,1,false),(22,22,'Agency parent B',2,'','',1,1,false),(23,23,'Other parent member',2,'','',1,1,false),(30,30,'Client parent',1,'','',1,1,false),(31,31,'Client sibling',1,'','',1,1,false)`)
	exec(`INSERT INTO campaign.briefs(campaign_id,source_snapshot_id,source_content,content)VALUES(2,$1,'{}','{}')`, snapshot)
	exec(`INSERT INTO readmodel.campaigns(snapshot_id,id,name,title,row_status,stage_id,job_stage_id,agency_id,client_id,start_raw,end_raw,due_raw,client_due_raw,created_raw,budget,brief)VALUES($1,201,'Sibling history fixture','Sibling history fixture',1,2,1,20,31,'2026-01-01','2026-01-28','','','','1000','{}')`, snapshot)
	exec(`INSERT INTO readmodel.campaign_media(snapshot_id,id,campaign_id,unit_id,status,row_status,spots,client_rate,vendor_quote)VALUES($1,9201,201,1,1,1,1,123.4567,100)`, snapshot)
	// A complete source-shaped mini export exercises ambiguity, faults, dedup and orphan retention.
	rows := map[string][]map[string]any{}
	rows["association"] = []map[string]any{{"id": 1, "companyId": 21, "company2Id": 2, "rowStatus": 1}, {"id": 2, "companyId": 21, "company2Id": 20, "rowStatus": 1}, {"id": 3, "companyId": 22, "company2Id": 2, "rowStatus": 1}, {"id": 4, "companyId": 22, "company2Id": 23, "rowStatus": 1}, {"id": 5, "companyId": 30, "company2Id": 3, "rowStatus": 1}, {"id": 6, "companyId": 30, "company2Id": 31, "rowStatus": 1}, {"id": 7, "companyId": 21, "company2Id": 20, "rowStatus": 1}, {"id": 8, "companyId": 23, "company2Id": 23, "rowStatus": 1}, {"id": 9, "companyId": 22, "company2Id": 9999, "rowStatus": 0}}
	for i := 1; i <= 32; i++ {
		record := map[string]any{"id": i, "proposalId": 1, "createdAt": "2026-12-01 12:00:00"}
		request := map[string]any{"bId": fmt.Sprint(i), "Invoice": map[string]any{"DocNumber": fmt.Sprintf("INV-%02d", i), "Line": []any{map[string]any{"Amount": json.Number("100.000001"), "DetailType": "SalesItemLineDetail"}}}}
		invoice := map[string]any{"Id": fmt.Sprintf("INV-ID-%02d", i), "DocNumber": fmt.Sprintf("INV-%02d", i), "TotalAmt": json.Number("100.000001"), "Balance": json.Number("100.000001"), "CurrencyRef": map[string]any{"value": "USD"}, "TxnDate": "2026-12-01", "DueDate": "2026-12-10", "MetaData": map[string]any{"LastUpdatedTime": "2026-12-01T12:00:00Z"}}
		if i == 31 {
			record["proposalId"] = 999999
		}
		record["invoiceRequestPayload"] = []any{map[string]any{"BatchItemRequest": []any{request}}}
		record["invoiceResponsePayload"] = []any{map[string]any{"BatchItemResponse": []any{map[string]any{"bId": fmt.Sprint(i), "Invoice": invoice}}}}
		rows["quickbooks_export"] = append(rows["quickbooks_export"], record)
	}
	duplicate := rows["quickbooks_export"][0]
	clone := map[string]any{}
	for k, v := range duplicate {
		clone[k] = v
	}
	clone["id"] = 33
	rows["quickbooks_export"] = append(rows["quickbooks_export"], clone, map[string]any{"id": 34, "proposalId": 1, "createdAt": "2026-12-01", "invoiceRequestPayload": "{malformed"})
	mini := financialFixtureFile(t, rows)
	result, e := migration.ImportFinancial(ctx, db, mini)
	must(e)
	if result.Counts["association"] != 9 || result.Counts["quickbooks_export"] != 34 {
		t.Fatal(result.Counts)
	}
	// Truncated imports roll back all provenance, projections and activation.
	contents, e := os.ReadFile(mini)
	must(e)
	bad := filepath.Join(t.TempDir(), "truncated.ndjson")
	must(os.WriteFile(bad, contents[:len(contents)-25], 0600))
	if _, e = migration.ImportFinancial(ctx, db, bad); e == nil {
		t.Fatal("Truncated import accepted")
	}
	var current int64
	must(db.QueryRow(`SELECT snapshot_id FROM financial.import`).Scan(&current))
	if current != result.SnapshotID {
		t.Fatal("Failed import changed activation")
	}
	history := services.NewPurchaseHistoryService(NewPurchaseHistory(db))
	exact, e := history.Inspect(ctx, a, 1, purchases.Query{BoardID: 1})
	must(e)
	choice, e := history.Inspect(ctx, a, 1, purchases.Query{BoardID: 1, Scope: "siblings"})
	must(e)
	if !choice.NeedsChoice || len(choice.Items) != 0 || len(choice.Family.Agency.Groups) != 2 {
		t.Fatal("Multiple parents arbitrarily expanded", choice)
	}
	family, e := history.Inspect(ctx, a, 1, purchases.Query{BoardID: 1, Scope: "siblings", AgencyParentID: 21})
	must(e)
	if family.NeedsChoice || family.FamilyCounts == nil || *family.FamilyCounts.Agency != *exact.Counts.Agency+1 || *family.Counts.Agency != *exact.Counts.Agency {
		t.Fatal("Sibling counts rewrote exact model history", family)
	}
	var sibling bool
	for _, v := range family.Items {
		if v.CampaignID == 201 {
			sibling = true
			if v.ExactAgencyMatch || !v.AgencyMatch {
				t.Fatal("Sibling identity disguised as exact")
			}
		}
	}
	if !sibling {
		t.Fatal("Sibling purchases absent")
	}
	_, e = history.Inspect(ctx, a, 1, purchases.Query{BoardID: 1, Scope: "siblings", AgencyParentID: 12345})
	if !errors.Is(e, services.ErrInvalidFilter) {
		t.Fatal("Foreign parent accepted")
	}
	retained, e := history.Inspect(ctx, a, 1, purchases.Query{BoardID: 1, Scope: "siblings", AgencyParentID: 22, RelationshipState: "all"})
	must(e)
	if !retained.NeedsChoice {
		t.Fatal("Unresolved member silently yielded partial counts")
	}
	store, e := storage.NewFlightLocal(os.Getenv("CONTRACT_ASSET_ROOT"), nil)
	must(e)
	defer store.Close()
	files := &storage.DocumentLocal{FlightLocal: store}
	svc := services.NewFinancialService(NewFinancial(db), files)
	report, e := svc.Page(ctx, a, 1, finance.Query{})
	must(e)
	if report.DocumentCount != 31 || report.AttemptCount != 1 || report.Total != 31 || len(report.Items) != 25 || len(report.Totals) != 1 || report.Totals[0].Amount != "3100.000031" {
		t.Fatalf("Distinct financial source evidence %d/%d total %v", report.DocumentCount, report.AttemptCount, report.Totals)
	}
	page2, e := svc.Page(ctx, a, 1, finance.Query{Page: 2, Fingerprint: report.Fingerprint})
	must(e)
	if len(page2.Items) != 6 {
		t.Fatal("Financial pagination")
	}
	key := finance.Key("legacy-quickbooks", "invoice", "INV-ID-01")
	detail, e := svc.Page(ctx, a, 1, finance.Query{Key: key})
	must(e)
	if detail.Detail.Status != "incomplete_history" || detail.Detail.Calculated != nil || detail.Detail.ObservationCount != 2 || len(detail.Evidence) != 2 || len(detail.Evidence[0].Details) == 0 {
		t.Fatal("Archived balance became payment proof", detail.Detail)
	}
	financialCSV := strings.Join(finance.StatementColumns, ",") + "\ninvoice,INV-ID-01,invoice,,1,USD,100.000001,25.000001,2026-12-01,2026-12-10,INV-01,statement balance\npayment,PAYMENT-01,invoice,INV-ID-01,1,USD,75.00,,2026-12-10,,,actual payment application\n"
	draft, e := svc.Preview(ctx, a, 1, "statement.csv", strings.NewReader(financialCSV), "legacy-quickbooks", "2026-12-12", "financial-draft-fixture-0001", true)
	must(e)
	if draft.State != "draft" || draft.DocumentID == 0 || draft.FileID == 0 || draft.Impact == nil || draft.Impact.Reconciled != 1 {
		t.Fatal("Draft lacked retained canonical document/preview", draft)
	}
	unchanged, e := svc.Page(ctx, a, 1, finance.Query{})
	must(e)
	if unchanged.Fingerprint != report.Fingerprint {
		t.Fatal("Draft changed working balances")
	}
	same, e := svc.Preview(ctx, a, 1, "statement.csv", strings.NewReader(financialCSV), "legacy-quickbooks", "2026-12-12", "financial-draft-fixture-replay", true)
	must(e)
	if same.ID != draft.ID {
		t.Fatal("Duplicate file made another draft")
	}
	command := finance.Command{Action: "confirm", StatementID: draft.ID, Revision: draft.Revision, Fingerprint: draft.Fingerprint, Reason: "Reviewed actual statement evidence", Reviewed: true}
	must(svc.Command(ctx, a, 1, command))
	must(svc.Command(ctx, a, 1, command))
	reconciled, e := svc.Page(ctx, a, 1, finance.Query{Key: key})
	must(e)
	if reconciled.Detail.Status != "reconciled" || *reconciled.Detail.Calculated != "25.000001" || reconciled.Detail.Paid != "75.00" {
		t.Fatal("Statement reconciliation", reconciled.Detail)
	}
	review := finance.Command{Action: "review", Key: key, Fingerprint: reconciled.Detail.Fingerprint, State: "accepted", Reason: "Reviewed source and supplied payment evidence"}
	must(svc.Command(ctx, a, 1, review))
	if e = svc.Command(ctx, a, 1, review); !errors.Is(e, services.ErrConflict) {
		t.Fatal("Concurrent review overwrite accepted", e)
	}
	confirmed, e := svc.Statement(ctx, a, 1, draft.ID)
	must(e)
	must(svc.Command(ctx, a, 1, finance.Command{Action: "exclude", StatementID: draft.ID, Revision: confirmed.Revision, Fingerprint: confirmed.Fingerprint, Reason: "Exclude statement while verifying records"}))
	excluded, e := svc.Page(ctx, a, 1, finance.Query{Key: key})
	must(e)
	if excluded.Detail.Calculated != nil || !excluded.Detail.Review.Stale {
		t.Fatal("Exclusion left a current accepted review")
	}
	confirmed, e = svc.Statement(ctx, a, 1, draft.ID)
	must(e)
	must(svc.Command(ctx, a, 1, finance.Command{Action: "restore", StatementID: draft.ID, Revision: confirmed.Revision, Fingerprint: confirmed.Fingerprint, Reason: "Confirmed retained statement should be included"}))
	restored, e := svc.Page(ctx, a, 1, finance.Query{Key: key})
	must(e)
	if restored.Detail.Status != "reconciled" || !restored.Detail.Review.Stale {
		t.Fatal("Restoration did not retain review provenance")
	}
	// A second draft becomes stale when another confirmation changes its basis.
	partial := strings.Replace(financialCSV, "PAYMENT-01", "PAYMENT-02", 1)
	stale, e := svc.Preview(ctx, a, 1, "partial.csv", strings.NewReader(partial), "legacy-quickbooks", "2026-12-12", "financial-stale-fixture-0001", false)
	must(e)
	other := strings.Replace(financialCSV, "PAYMENT-01", "PAYMENT-03", 1)
	newer, e := svc.Preview(ctx, a, 1, "other.csv", strings.NewReader(other), "legacy-quickbooks", "2026-12-12", "financial-other-fixture-0001", false)
	must(e)
	must(svc.Command(ctx, a, 1, finance.Command{Action: "confirm", StatementID: newer.ID, Revision: 1, Fingerprint: newer.Fingerprint, Reason: "Apply a separate reviewed payment", Reviewed: true}))
	if e = svc.Command(ctx, a, 1, finance.Command{Action: "confirm", StatementID: stale.ID, Revision: 1, Fingerprint: stale.Fingerprint, Reason: "Must reject stale evidence", Reviewed: true}); e == nil {
		t.Fatal("Stale preview applied")
	}
	must(svc.Command(ctx, a, 1, finance.Command{Action: "cancel", StatementID: stale.ID, Revision: 1, Fingerprint: stale.Fingerprint, Reason: "Cancel stale preview"}))
	newer, e = svc.Statement(ctx, a, 1, newer.ID)
	must(e)
	must(svc.Command(ctx, a, 1, finance.Command{Action: "exclude", StatementID: newer.ID, Revision: newer.Revision, Fingerprint: newer.Fingerprint, Reason: "Keep only verified fixture statement"}))
	if _, e = svc.Page(ctx, models.StaffProfile{Role: "vendor"}, 1, finance.Query{}); !errors.Is(e, services.ErrForbidden) {
		t.Fatal("Vendor accessed finance", e)
	}
	if _, e = svc.Statement(ctx, a, 2, draft.ID); !errors.Is(e, services.ErrNotFound) {
		t.Fatal("Cross campaign draft read", e)
	}
	if _, e = svc.Page(ctx, a, 1, finance.Query{Fingerprint: report.Fingerprint}); !errors.Is(e, services.ErrConflict) {
		t.Fatal("Stale reconciliation page accepted", e)
	}
	now, e := svc.Page(ctx, a, 1, finance.Query{})
	must(e)
	csvBytes, e := svc.CSV(ctx, a, 1, finance.Query{}, now.Fingerprint)
	must(e)
	records, e := csv.NewReader(bytes.NewReader(csvBytes)).ReadAll()
	must(e)
	if len(records) != 32 {
		t.Fatal("CSV did not export full matching cohort", len(records))
	}
	var eventsBefore, eventsAfter int
	must(db.QueryRow(`SELECT count(*) FROM record_audit.events`).Scan(&eventsBefore))
	_, e = svc.Page(ctx, a, 1, finance.Query{Key: key})
	must(e)
	must(db.QueryRow(`SELECT count(*) FROM record_audit.events`).Scan(&eventsAfter))
	if eventsBefore != eventsAfter {
		t.Fatal("Finance read mutated records")
	}
	var attributed bool
	must(db.QueryRow(`SELECT bool_and(actor_id=$1) FROM record_audit.events WHERE relation IN('financial.statement_batches','financial.reviews')`, a.ID).Scan(&attributed))
	if !attributed {
		t.Fatal("Financial user actions unattributed")
	}
	verifyQuickBooks(t, db, a, svc)
	t.Log("Financial verified: complete real archive preservation, source replay/rollback, explicit sibling ambiguity, exact count isolation, orphan/cycle/retained evidence, dedup/precision/currencies, canonical statement bytes, preview/confirm atomicity and replay, stale guards, reversible exclusion, user attribution, CSV, access and no read mutations")
}
func financialFixtureFile(t *testing.T, rows map[string][]map[string]any) string {
	t.Helper()
	columns := map[string][]migration.Column{}
	for _, table := range migration.FinancialTables {
		names := map[string]bool{"id": true}
		for _, row := range rows[table] {
			for key := range row {
				names[key] = true
			}
		}
		for key := range names {
			columns[table] = append(columns[table], migration.Column{Name: key, Type: "text"})
		}
		for _, row := range rows[table] {
			for key := range names {
				if _, ok := row[key]; !ok {
					row[key] = nil
				}
			}
		}
	}
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.Encode(migration.Header{Kind: "header", Version: 1, Source: "doa_manager_financial", CapturedAt: time.Now().UTC().Add(time.Minute), Columns: columns})
	for _, table := range migration.FinancialTables {
		for _, row := range rows[table] {
			enc.Encode(map[string]any{"kind": "row", "table": table, "data": row})
		}
		enc.Encode(map[string]any{"kind": "table_end", "table": table, "count": len(rows[table])})
	}
	enc.Encode(map[string]any{"kind": "complete"})
	path := filepath.Join(t.TempDir(), "financial.ndjson")
	if e := os.WriteFile(path, b.Bytes(), 0600); e != nil {
		t.Fatal(e)
	}
	return path
}
