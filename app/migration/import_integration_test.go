package migration_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"gohst/app/migration"
	"gohst/app/models"
	"gohst/app/repositories/postgres"
	"gohst/app/services"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	_ "github.com/lib/pq"
)

// This opt-in test requires a dedicated disposable database whose name starts
// with doamanager_slice_test_. It never reads or modifies the developer's data.
func TestSnapshotImportReconciliationAndDirectory(t *testing.T) {
	dsn := os.Getenv("DOA_TEST_DATABASE_DSN")
	if dsn == "" {
		t.Skip("set DOA_TEST_DATABASE_DSN to a disposable test database")
	}
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	var name string
	if err = db.QueryRowContext(ctx, "SELECT current_database()").Scan(&name); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(name, "doamanager_slice_test_") {
		t.Fatal("refusing non-test database")
	}

	for _, filename := range []string{"2025_02_24_125000_create_roles.sql", "2025_02_24_130000_create_users.sql"} {
		ddl, err := os.ReadFile("../../database/migrations/" + filename)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = db.ExecContext(ctx, string(ddl)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = db.ExecContext(ctx, "INSERT INTO roles(name) VALUES('admin'); INSERT INTO users(firstname,lastname,email,password_hash,role_id) VALUES('Fixture','Admin','fixture@example.invalid','unused-test-hash',1)"); err != nil {
		t.Fatal(err)
	}
	schema, err := os.ReadFile("../../database/migrations/2026_11_16_140000_legacy_read_snapshot.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.ExecContext(ctx, string(schema)); err != nil {
		t.Fatal(err)
	}

	projection, err := os.ReadFile("../../database/migrations/2026_11_16_150000_indexed_directory.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.ExecContext(ctx, string(projection)); err != nil {
		t.Fatal(err)
	}
	campaignSchema, err := os.ReadFile("../../database/migrations/2026_11_16_160000_campaign_workspace.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.ExecContext(ctx, string(campaignSchema)); err != nil {
		t.Fatal(err)
	}
	crmSchema, err := os.ReadFile("../../database/migrations/2026_11_16_170000_canonical_crm.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.ExecContext(ctx, string(crmSchema)); err != nil {
		t.Fatal(err)
	}

	for _, filename := range []string{"2026_11_16_180000_crm_billing_responsibilities.sql", "2026_11_16_190000_campaign_briefs.sql", "2026_11_16_200000_campaign_market_context.sql", "2026_11_16_210000_activity_feed.sql", "2026_11_17_120000_vendor_access.sql", "2026_11_17_140000_rfp_workflow.sql", "2026_11_17_150000_restore_rfp_drafts.sql", "2026_11_17_160000_rfp_quote_integrity.sql", "2026_11_17_170000_rfp_import_statistics.sql", "2026_11_17_180000_rfp_vendor_eligibility.sql", "2026_12_06_120000_campaign_notes.sql", "2026_12_07_120000_campaign_contacts.sql", "2026_12_07_140000_campaign_flights.sql", "2026_12_07_150000_flight_integrity.sql", "2026_12_08_120000_campaign_contracts.sql", "2026_12_08_130000_contract_document_artifacts.sql", "2026_12_08_140000_immutable_contract_evidence.sql", "2026_12_08_150000_contract_party_ownership.sql", "2026_12_08_160000_contract_resolved_relationships.sql", "2026_12_08_170000_contract_document_formats.sql", "2026_12_08_180000_contract_original_text_bytes.sql", "2026_12_08_190000_campaign_documents.sql", "2026_12_08_200000_document_link_versions.sql", "2026_12_09_120000_vendor_response_notes.sql", "2026_12_09_140000_rfp_coverage_index.sql", "2026_12_11_120000_campaign_pdf_jobs.sql", "2026_12_11_130000_campaign_pdf_integrity.sql", "2026_12_11_140000_campaign_media.sql", "2026_12_11_150000_media_lookup_indexes.sql", "2026_12_11_160000_inventory_image_repair.sql", "2026_12_11_170000_image_repair_previews.sql", "2026_12_11_180000_image_source_history.sql", "2026_12_11_190000_grid_wizard.sql", "2026_12_11_200000_grid_source_projections.sql", "2026_12_11_210000_grid_indexed_identity.sql", "2026_12_11_220000_grid_availability_projection.sql", "2026_12_11_230000_grid_record_projection.sql", "2026_12_11_240000_grid_integrity.sql", "2026_12_11_250000_campaign_grid_fields.sql", "2026_12_11_260000_grid_date_formats.sql", "2026_12_11_270000_grid_zero_dates.sql", "2026_12_11_280000_grid_artifact_guard.sql", "2026_12_11_290000_grid_location_index.sql", "2026_12_11_300000_grid_blank_text.sql", "2026_12_11_310000_grid_run_summaries.sql", "2026_12_12_010000_campaign_downloads.sql", "2026_12_12_020000_download_receipts.sql", "2026_12_12_030000_production.sql", "2026_12_12_040000_production_order_scope.sql", "2026_12_12_050000_record_accountability.sql", "2026_12_12_060000_tracking_imports.sql", "2026_12_12_070000_tracking_lifecycle.sql", "2026_12_12_080000_rfp_empty_market_scope.sql", "2026_12_12_090000_tracking_coverage.sql", "2026_12_12_100000_tracking_coverage_keys.sql", "2026_12_12_110000_tracking_campaign_context.sql", "2026_12_12_120000_document_library.sql", "2026_12_12_130000_document_import_accountability.sql", "2026_12_12_140000_document_library_ordering.sql", "2026_12_12_150000_document_history_index.sql", "2026_12_12_160000_document_owner_provenance.sql", "2026_12_12_170000_document_owner_identities.sql"} {
		ddl, err := os.ReadFile("../../database/migrations/" + filename)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = db.ExecContext(ctx, string(ddl)); err != nil {
			t.Fatal(err)
		}
	}
	file := fixtureSnapshot(t)
	result, err := migration.Import(ctx, db, file)
	if err != nil {
		t.Fatal(err)
	}
	if result.Existing || result.Counts["contacts"] != 3 || result.Counts["billboard"] != 3 {
		t.Fatalf("bad reconciliation: %+v", result)
	}
	var fixtureRecords int64
	for _, count := range result.Counts {
		fixtureRecords += count
	}
	repeated, err := migration.Import(ctx, db, file)
	if err != nil || !repeated.Existing || repeated.SnapshotID != result.SnapshotID {
		t.Fatalf("rerun was not idempotent: %+v %v", repeated, err)
	}
	directory := services.NewDirectoryService(postgres.NewDirectory(db))
	actor := models.StaffProfile{ID: 1, Role: "admin"}
	stats, err := directory.Stats(ctx, actor)
	if err != nil || stats.Companies != 2 || stats.Vendors != 1 || stats.Contacts != 2 || stats.Inventory != 1 {
		t.Fatalf("bad stats: %+v %v", stats, err)
	}
	companies, err := directory.Companies(ctx, actor, models.DirectoryFilter{Query: "Alpha"})
	if err != nil || companies.Total != 1 || companies.Items[0].State != "NY" {
		t.Fatalf("bad companies: %+v %v", companies, err)
	}
	contacts, err := directory.Contacts(ctx, actor, models.DirectoryFilter{Status: "all"})
	if err != nil || contacts.Total != 2 {
		t.Fatal("duplicate-email contacts were merged", err)
	}
	safe, _ := json.Marshal(contacts)
	if strings.Contains(string(safe), "private-password") || strings.Contains(string(safe), "privateKey") {
		t.Fatal("raw source credential exposed")
	}
	inventory, err := directory.Inventory(ctx, actor, models.DirectoryFilter{})
	if err != nil || inventory.Total != 1 || inventory.Items[0].ID != 4 {
		t.Fatalf("first page skipped first inventory: %+v %v", inventory, err)
	}
	unit, err := directory.Unit(ctx, actor, 4)
	if err != nil || unit.Market != "New York" || unit.CBSA != "Metro" || unit.Latitude == nil || *unit.Latitude != "42.1234567" {
		t.Fatalf("lookup alias or decimal changed: %+v %v", unit, err)
	}
	filtered, err := directory.Inventory(ctx, actor, models.DirectoryFilter{Query: "%"})
	if err != nil || filtered.Total != 0 {
		t.Fatal("literal search became SQL wildcard", err)
	}
	all, err := directory.Inventory(ctx, actor, models.DirectoryFilter{Status: "all"})
	if err != nil || all.Total != 2 {
		t.Fatal("inactive history dropped", err)
	}

	deletedInventory, err := directory.Inventory(ctx, actor, models.DirectoryFilter{Status: "all", RecordState: "deleted"})
	if err != nil || deletedInventory.Total != 1 || deletedInventory.Items[0].ID != 11 || deletedInventory.Items[0].Status != 1 {
		t.Fatal("rowStatus was conflated with business inactivity", err)
	}
	inactiveInventory, err := directory.Inventory(ctx, actor, models.DirectoryFilter{Status: "inactive"})
	if err != nil || inactiveInventory.Total != 1 || inactiveInventory.Items[0].ID != 9 {
		t.Fatal("inactive filter included deleted records", err)
	}
	campaigns := services.NewCampaignService(postgres.NewCampaigns(db))
	index, err := campaigns.List(ctx, actor, models.CampaignFilter{})
	if err != nil || index.Total != 1 || index.Items[0].StageName != "Won" || index.Items[0].JobStageName != "Completed" {
		t.Fatalf("campaign business states conflated with deletion: %+v %v", index, err)
	}
	deleted, err := campaigns.List(ctx, actor, models.CampaignFilter{RecordState: "deleted"})
	if err != nil || deleted.Total != 1 || deleted.Items[0].StageID != 4 {
		t.Fatal("deleted campaign business status lost", err)
	}
	workspace, err := campaigns.Workspace(ctx, actor, 101, models.CampaignSectionQuery{})
	if err != nil || workspace.Campaign.OwnerName != "Legacy Owner" || workspace.Campaign.ProductName != "Fixture product" || !workspace.Campaign.DateIssue() || workspace.Campaign.StartRaw != "0000-00-00" || workspace.Counts.Selected != 3 || workspace.Counts.Removed != 1 || workspace.Counts.Deleted != 1 {
		t.Fatalf("campaign workspace mismatch: %+v %v", workspace, err)
	}
	markets, err := campaigns.Workspace(ctx, actor, 101, models.CampaignSectionQuery{Section: "markets"})
	if err != nil || !markets.MarketRequestsAvailable || markets.Markets.Total != 4 || markets.MarketCounts.Requested != 3 || markets.MarketCounts.UnassignedSelected != 1 {
		t.Fatalf("requested/selected market union lost records: %+v %v", markets, err)
	}
	seenMarkets := map[int64]models.CampaignMarket{}
	for _, m := range markets.Markets.Items {
		seenMarkets[m.ID] = m
	}
	if seenMarkets[1].Selected != 2 || seenMarkets[1].Boards != 1 || seenMarkets[2].Selected != 0 || !seenMarkets[2].Requested || seenMarkets[777].Name != "" || seenMarkets[0].MissingInventory != 1 {
		t.Fatal("duplicate/zero-board/missing market handling failed")
	}
	scope := int64(1)
	scoped, err := campaigns.Workspace(ctx, actor, 101, models.CampaignSectionQuery{Section: "media", MarketID: &scope})
	if err != nil || scoped.Media.Total != 2 || scoped.MarketScope.ID != 1 {
		t.Fatal("market scoped media did not retain duplicate entries", err)
	}
	scope = 2
	scoped, err = campaigns.Workspace(ctx, actor, 101, models.CampaignSectionQuery{Section: "media", MarketID: &scope})
	if err != nil || scoped.Media.Total != 0 || scoped.MarketScope.ID != 2 {
		t.Fatal("requested market without boards disappeared", err)
	}
	scope = 0
	scoped, err = campaigns.Workspace(ctx, actor, 101, models.CampaignSectionQuery{Section: "media", MarketID: &scope})
	if err != nil || scoped.Media.Total != 1 || scoped.Media.Items[0].UnitFound {
		t.Fatal("missing inventory market bucket lost", err)
	}
	if len(workspace.Context.Locations) != 2 || workspace.Context.Locations[0].RowStatus == nil || *workspace.Context.Locations[0].RowStatus != 0 || workspace.Context.Locations[1].Title != "" {
		t.Fatal("deleted/missing location list history lost")
	}
	rawWorkspace, _ := json.Marshal(workspace)
	if strings.Contains(string(rawWorkspace), "private-") || strings.Contains(string(rawWorkspace), "password") {
		t.Fatal("campaign API projection exposed source credentials")
	}
	media, err := campaigns.Workspace(ctx, actor, 101, models.CampaignSectionQuery{Section: "media"})
	if err != nil || media.Media.Total != 3 || media.Media.Items[0].VendorQuote == nil || *media.Media.Items[0].VendorQuote != "123.45" || *media.Media.Items[0].ClientRate != "200.10" || media.Media.Items[2].UnitFound {
		t.Fatalf("media precision, duplicates or orphan retention failed: %+v %v", media.Media, err)
	}
	removed, err := campaigns.Workspace(ctx, actor, 101, models.CampaignSectionQuery{Section: "media", State: "removed"})
	if err != nil || removed.Media.Total != 1 || removed.Media.Items[0].ID != 304 {
		t.Fatal("removed media scope changed", err)
	}
	flights, err := campaigns.Workspace(ctx, actor, 101, models.CampaignSectionQuery{Section: "flights", State: "all"})
	if err != nil || flights.Flights.Total != 2 || flights.Flights.Items[0].Periods == nil || *flights.Flights.Items[0].Periods != "0.5000" || !flights.Flights.Items[1].DateIssue() {
		t.Fatalf("flight precision or invalid date handling changed: %+v %v", flights.Flights, err)
	}
	exclusions, err := campaigns.Workspace(ctx, actor, 101, models.CampaignSectionQuery{Section: "exclusions"})
	if err != nil || exclusions.Exclusions.Total != 1 || exclusions.Exclusions.Items[0].UnitID != 9 {
		t.Fatal("exclusions missing", err)
	}

	crm := services.NewCRMService(postgres.NewCRM(db))
	oldProfile, err := directory.Company(ctx, actor, 1)
	if err != nil {
		t.Fatal(err)
	}
	phoneChange := "Fixture phone update"
	changedProfile, err := crm.UpdateCompany(ctx, actor, 1, models.CompanyChanges{Revision: oldProfile.Revision, Phone: &phoneChange})
	if err != nil || changedProfile.Email != "legacy invalid address" {
		t.Fatal("unrelated edit forced repair of old email", err)
	}
	for _, failure := range []string{"truncated", "count", "duplicate"} {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		lines := strings.Split(strings.TrimSpace(string(data)), "\n")
		switch failure {
		case "truncated":
			lines = lines[:len(lines)-1]
		case "count":
			for i, line := range lines {
				if strings.Contains(line, `"kind":"table_end"`) {
					var row map[string]any
					_ = json.Unmarshal([]byte(line), &row)
					row["count"] = 999
					raw, _ := json.Marshal(row)
					lines[i] = string(raw)
					break
				}
			}
		case "duplicate":
			for i, line := range lines {
				if strings.Contains(line, `"kind":"row"`) {
					lines = append(lines[:i+1], append([]string{line}, lines[i+1:]...)...)
					break
				}
			}
			for i, line := range lines {
				if strings.Contains(line, `"kind":"table_end"`) {
					var row map[string]any
					_ = json.Unmarshal([]byte(line), &row)
					row["count"] = row["count"].(float64) + 1
					raw, _ := json.Marshal(row)
					lines[i] = string(raw)
					break
				}
			}
		}
		bad := filepath.Join(t.TempDir(), failure+".ndjson")
		if err = os.WriteFile(bad, []byte(strings.Join(lines, "\n")+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err = migration.Import(ctx, db, bad); err == nil {
			t.Fatalf("accepted %s snapshot", failure)
		}
		var active, snapshots, records int64
		if err = db.QueryRowContext(ctx, "SELECT snapshot_id,(SELECT count(*) FROM legacy.snapshots),(SELECT count(*) FROM legacy.records) FROM legacy.current_snapshot").Scan(&active, &snapshots, &records); err != nil {
			t.Fatal(err)
		}
		if active != result.SnapshotID || snapshots != 1 || records != fixtureRecords {
			t.Fatalf("failed import leaked partial data: %s %d %d %d", failure, active, snapshots, records)
		}
	}
	newFile := fixtureSnapshot(t)
	type outcome struct {
		result migration.ImportResult
		err    error
	}
	finished := make(chan outcome, 2)
	for range 2 {
		go func() { result, err := migration.Import(ctx, db, newFile); finished <- outcome{result, err} }()
	}
	first, second := <-finished, <-finished
	if first.err != nil || second.err != nil || first.result.SnapshotID != second.result.SnapshotID || first.result.Existing == second.result.Existing {
		t.Fatalf("concurrent duplicate import was not serialized: %+v %+v", first, second)
	}
	var rawRows, projectedRows int
	if err = db.QueryRowContext(ctx, "SELECT (SELECT count(*) FROM legacy.records),(SELECT count(*) FROM readmodel.inventory)").Scan(&rawRows, &projectedRows); err != nil {
		t.Fatal(err)
	}

	preservedProfile, err := directory.Company(ctx, actor, 1)
	if err != nil || preservedProfile.Phone != phoneChange || preservedProfile.Revision != changedProfile.Revision {
		t.Fatal("refresh overwrote canonical profile", err)
	}
	if int64(rawRows) != fixtureRecords*2 || projectedRows != 6 {
		t.Fatal("snapshot history or typed projections missing")
	}
	t.Run("campaign_notes", func(t *testing.T) { verifyCampaignNotes(t, db, actor) })
	t.Run("campaign_contacts", func(t *testing.T) { verifyCampaignContacts(t, db, actor) })
}
func fixtureSnapshot(t *testing.T) string {
	t.Helper()
	data := map[string][]map[string]any{
		"company":            {{"id": 1, "companyName": "Alpha vendor", "email": "legacy invalid address", "companyTypeId": 3, "status": 1, "rowStatus": 1, "state": 1}, {"id": 2, "companyName": "Beta agency", "companyTypeId": 2, "status": 1, "rowStatus": 1, "state": 1}},
		"contacts":           {{"id": 1, "companyId": 1, "firstname": "One", "email": "shared@example.test", "status": 1, "rowStatus": 1, "password": "private-password"}, {"id": 2, "companyId": 2, "firstname": "Two", "email": "shared@example.test", "status": 1, "rowStatus": 1, "privateKey": "private-key"}},
		"billboard":          {{"id": 4, "companyId": 1, "unitNumber": "A-001", "status": 1, "rowStatus": 1, "typeId": 1, "state": 1, "marketId": 1, "cbsaId": 2, "latitude": json.Number("42.1234567")}, {"id": 9, "companyId": 999, "unitNumber": "B-002", "status": 2, "rowStatus": 1, "typeId": 1, "state": 1, "marketId": 1, "cbsaId": 2}},
		"plu_states":         {{"id": 1, "abbreviation": "NY"}},
		"lu_advertisingtype": {{"id": 1, "content": "Billboard"}},
		"lu_market":          {{"id": 1, "dmaShort": "New York"}, {"id": 2, "dmaShort": "Metro"}},
	}

	data["company"] = append(data["company"], map[string]any{"id": 3, "companyName": "Deleted agency", "companyTypeId": 2, "status": 1, "rowStatus": 0, "state": 1})
	data["contacts"] = append(data["contacts"], map[string]any{"id": 3, "companyId": 1, "firstname": "Deleted person", "email": "shared@example.test", "status": 1, "rowStatus": 0})
	data["billboard"] = append(data["billboard"], map[string]any{"id": 11, "companyId": 1, "unitNumber": "C-003", "status": 1, "rowStatus": 0, "typeId": 1, "state": 1, "marketId": 1, "cbsaId": 2})
	for _, table := range migration.Tables {
		if _, ok := data[table]; !ok {
			data[table] = []map[string]any{}
		}
	}

	data["proposal"] = []map[string]any{
		{"id": 101, "campaignName": "Alpha campaign", "agencyId": 2, "clientId": 1, "productId": 1, "userId": 55, "status": 2, "jobStatus": 2, "rowStatus": 1, "startDate": "0000-00-00", "endDate": "2026-03-10", "oohBudget": "12,000", "campaignObjective": "Fixture objective", "privateKey": "private-campaign-key"},
		{"id": 102, "campaignName": "Deleted campaign", "agencyId": 2, "clientId": 1, "status": 4, "rowStatus": 0, "startDate": "2026-04-01", "endDate": "2026-03-01"}}
	data["flight_date"] = []map[string]any{{"id": 201, "proposalId": 101, "startDate": "2026-03-01", "endDate": "2026-03-14", "periods": json.Number("0.5000"), "isBillable": 1, "rowStatus": 1}, {"id": 202, "proposalId": 101, "startDate": "2026-00-01", "endDate": "0000-00-00", "rowStatus": 0}, {"id": 203, "proposalId": 102, "startDate": "2026-01-01", "endDate": "2026-01-28", "rowStatus": 1}}
	data["proposal_billboard"] = []map[string]any{
		{"id": 301, "proposalId": 101, "billboardId": 4, "status": 1, "rowStatus": 1, "spots": 1, "vendorQuote": json.Number("123.45"), "clientRate": json.Number("200.10")},
		{"id": 302, "proposalId": 101, "billboardId": 4, "status": 1, "rowStatus": 1, "spots": 2},
		{"id": 303, "proposalId": 101, "billboardId": 999, "status": 1, "rowStatus": 1, "spots": 0},
		{"id": 304, "proposalId": 101, "billboardId": 4, "status": 2, "rowStatus": 1},
		{"id": 305, "proposalId": 101, "billboardId": 9, "status": 1, "rowStatus": 0},
		{"id": 306, "proposalId": 102, "billboardId": 9, "status": 1, "rowStatus": 1}}
	data["proposal_billboard_blacklist"] = []map[string]any{{"id": 401, "proposalId": 101, "billboardId": 9}}
	data["proposal_market"] = []map[string]any{{"id": 501, "proposalId": 101, "marketId": 1, "sortOrder": 0}, {"id": 502, "proposalId": 101, "marketId": 2, "sortOrder": 1}, {"id": 503, "proposalId": 101, "marketId": 777, "sortOrder": 2}}
	data["proposal_locations"] = []map[string]any{{"id": 601, "proposalId": 101, "locationListId": 701}, {"id": 602, "proposalId": 101, "locationListId": 999}}
	data["location_lists"] = []map[string]any{{"id": 701, "title": "Source locations", "rowStatus": 0}}
	data["lu_proposalstatus"] = []map[string]any{{"id": 2, "content": "Won", "rowStatus": 1}, {"id": 4, "content": "Cancelled", "rowStatus": 1}}
	data["lu_jobstatus"] = []map[string]any{{"id": 2, "content": "Completed", "rowStatus": 1}}
	data["products"] = []map[string]any{{"id": 1, "companyId": 1, "productName": "Fixture product"}}
	data["users"] = []map[string]any{{"user_id": 55, "firstname": "Legacy", "lastname": "Owner", "password": "private-owner-password", "emailPassword": "private-mail-secret"}}
	data["contacts"][0]["availabilityContact"] = 2
	data["contacts"][0]["prodContact"] = 2
	columns := map[string][]migration.Column{}
	for table, rows := range data {
		keys := map[string]bool{migration.SourceKey(table): true}
		for _, row := range rows {
			for key := range row {
				keys[key] = true
			}
		}
		ordered := []string{}
		for key := range keys {
			ordered = append(ordered, key)
		}
		sort.Strings(ordered)
		for _, key := range ordered {
			columns[table] = append(columns[table], migration.Column{Name: key, Type: "test"})
		}
	}
	file := filepath.Join(t.TempDir(), "snapshot.ndjson")
	out, err := os.OpenFile(file, os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	enc := json.NewEncoder(out)
	encode := func(value any) {
		t.Helper()
		if err := enc.Encode(value); err != nil {
			t.Fatal(err)
		}
	}
	encode(migration.Header{Kind: "header", Version: 5, Source: "doa_manager", CapturedAt: time.Now().UTC(), Columns: columns})
	for _, table := range migration.Tables {
		for _, row := range data[table] {
			encode(map[string]any{"kind": "row", "table": table, "data": row})
		}
		encode(map[string]any{"kind": "table_end", "table": table, "count": len(data[table])})
	}
	encode(map[string]any{"kind": "complete"})
	return file
}
