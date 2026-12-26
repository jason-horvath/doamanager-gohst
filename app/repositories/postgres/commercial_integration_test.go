package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"gohst/app/commercial"
	"gohst/app/models"
	"gohst/app/recordaudit"
	"gohst/app/services"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestCommercial(t *testing.T) {
	dsn := os.Getenv("DOA_COMMERCIAL_TEST_DSN")
	if dsn == "" {
		t.Skip("run scripts/verify_commercial.py")
	}
	db, e := sql.Open("postgres", dsn)
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	var name string
	if e = db.QueryRow(`SELECT current_database()`).Scan(&name); e != nil || !strings.HasPrefix(name, "doamanager_slice_test_") {
		t.Fatal("guarded disposable database required", e)
	}
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	exec := func(q string, args ...any) {
		t.Helper()
		if len(args) > 0 && strings.Contains(q, ";") {
			for _, part := range strings.Split(q, ";") {
				if strings.TrimSpace(part) == "" {
					continue
				}
				v := args
				if !strings.Contains(part, "$") {
					v = nil
				}
				_, e := db.Exec(part, v...)
				must(e)
			}
			return
		}
		_, e := db.Exec(q, args...)
		must(e)
	}
	queryInt := func(q string, args ...any) int64 {
		t.Helper()
		var n int64
		must(db.QueryRow(q, args...).Scan(&n))
		return n
	}
	exec(`INSERT INTO roles(name)VALUES('admin')ON CONFLICT DO NOTHING`)
	a := models.StaffProfile{Role: "admin"}
	must(db.QueryRow(`INSERT INTO users(firstname,lastname,email,password_hash,role_id)VALUES('Proposal','Tester','commercial@example.invalid','unused',(SELECT id FROM roles WHERE name='admin'))RETURNING id,auth_version`).Scan(&a.ID, &a.AuthVersion))
	ctx := recordaudit.WithAccount(context.Background(), a)
	repo := NewCommercials(db)
	svc := services.NewCommercialService(repo)
	var snap int64
	must(db.QueryRow(`INSERT INTO legacy.snapshots(digest,source,captured_at,metadata)VALUES(repeat('a',64),'doa_manager',clock_timestamp(),'{"version":5}')RETURNING id`).Scan(&snap))
	exec(`INSERT INTO legacy.current_snapshot VALUES(true,$1)`, snap)
	for _, v := range []struct {
		id   int
		name string
		typ  int
	}{{1, "Fixture Vendor", 3}, {2, "Fixture Agency", 2}, {3, "Fixture Advertiser", 1}, {4, "Other Advertiser", 1}} {
		exec(`INSERT INTO crm.companies(id,legacy_id,name,type_id,email,phone,business_status,is_deleted)VALUES($1,$1,$2,$3,'','',1,false)`, v.id, v.name, v.typ)
		exec(`INSERT INTO legacy.records(snapshot_id,source_table,source_id,data)VALUES($1,'company',$2,jsonb_build_object('id',$2::bigint,'companyName',$3::text,'companyTypeId',$4::int,'rowStatus',1,'status',1,'discountAgency',0,'minimumDiscount',0))`, snap, v.id, v.name, v.typ)
	}
	source := func(table string, id int64, data any) {
		t.Helper()
		b, e := json.Marshal(data)
		must(e)
		exec(`INSERT INTO legacy.records(snapshot_id,source_table,source_id,data)VALUES($1,$2,$3,$4)`, snap, table, id, string(b))
	}
	header := map[string]any{"id": 1, "campaignName": "Detailed proposal fixture", "title": "Fixture title", "agencyId": 2, "clientId": 3, "productId": 1, "userId": 10, "csrId": 11, "contactId": 50, "plantId": 2, "teamId": 0, "status": 6, "jobStatus": 0, "rowStatus": 1, "version": 4, "startDate": "2027-01-01", "endDate": "2027-01-28", "dueDate": "2027-01-05 12:00:00", "clientDueDate": "2027-01-06 12:00:00", "dateCreated": "2026-01-01 10:00:00", "dateToOpen": "2026-01-02", "dateToContract": "0000-00-00 00:00:00", "billingTypeId": 1, "billingTime": 1, "cancellationId": 1, "coverageTypeId": 1, "strength": "50", "oohBudget": "2000.00", "crPercent": "135", "photoFee": "118.00", "locationRadius1": "10", "maxClientProximity": "10", "agencyApproval": 1, "hideFromVendors": 0, "specsRequested": 1, "popsRequested": 1, "agencyBillboardIdDisplayFormat": "both", "showKey": 1, "vendorOnMap": 1, "agencyCampaignId": "AG-SOURCE", "externalId": 778, "createdByApi": 1, "quickbooksInvoiceNumber": "INV-SOURCE", "quickbooksInvoiceUnitIdPreference": "VENDOR_UNIT_ID", "printerOrderId": 77, "privateKey": "fixture-private-proposal-key", "rfpSpecifics": "<p>Keep complete requirements</p>", "creativeContactName": "Creative Coordinator", "zipCodes": "10001", "counties": "New York"}
	source("proposal", 1, header)
	source("products", 1, map[string]any{"id": 1, "companyId": 3, "productName": "Existing product", "productCode": "OLD", "rowStatus": 1})
	source("users", 10, map[string]any{"user_id": 10, "firstname": "Sales", "lastname": "Lead", "permissionId": 1, "rowStatus": 1, "status": 1})
	source("users", 11, map[string]any{"user_id": 11, "firstname": "Service", "lastname": "Lead", "permissionId": 6, "rowStatus": 1, "status": 1})
	for _, v := range []struct {
		table string
		id    int64
		label string
	}{{"lu_proposalstatus", 1, "Open"}, {"lu_proposalstatus", 2, "Won"}, {"lu_proposalstatus", 3, "Lost"}, {"lu_proposalstatus", 4, "Cancelled"}, {"lu_proposalstatus", 5, "Hold"}, {"lu_proposalstatus", 6, "Working"}, {"lu_proposalstatus", 7, "Marketing"}, {"lu_jobstatus", 1, "Open"}, {"lu_jobstatus", 2, "Completed"}, {"lu_jobstatus", 3, "Cancelled"}, {"lu_billingTypes", 1, "Per Period"}, {"lu_billingTypes", 2, "Per Month"}, {"lu_billingTimes", 1, "Beginning of Flight"}, {"lu_billingTimes", 2, "End of Flight"}, {"lu_coveragetype", 1, "General Market"}, {"lu_coveragetype", 2, "Targeted"}, {"lu_cancellation_clause", 1, "30 days"}, {"lu_advertisingtype", 1, "Digital"}, {"lu_advertisingtype", 2, "Static"}} {
		source(v.table, v.id, map[string]any{"id": v.id, "content": v.label, "title": v.label, "rowStatus": 1, "isDigital": map[bool]int{true: 1, false: 0}[v.id == 1]})
	}
	source("lu_market", 1, map[string]any{"id": 1, "dmaShort": "Market One", "dma": "Market One", "rowStatus": 1})
	source("lu_market", 2, map[string]any{"id": 2, "dmaShort": "Market Two", "dma": "Market Two", "rowStatus": 1})
	for _, v := range []struct {
		id    int64
		co    int
		first string
	}{{50, 2, "Buyer"}, {60, 1, "Vendor"}} {
		exec(`INSERT INTO crm.contacts(id,company_id,source_company_id,first_name,last_name,title,email,office_phone,mobile_phone,home_phone,fax_phone,business_status,is_deleted)VALUES($1,$2,$2,$3,'Fixture','',$4,'','','','',1,false)`, v.id, v.co, v.first, fmt.Sprintf("person%d@example.invalid", v.id))
	}
	source("proposal_market", 1, map[string]any{"id": 1, "proposalId": 1, "marketId": 1, "sortOrder": 2, "agencyContractNumber": "OLD-CONTRACT"})
	source("proposal_market", 2, map[string]any{"id": 2, "proposalId": 1, "marketId": 2, "sortOrder": 1})
	source("proposal_market", 3, map[string]any{"id": 3, "proposalId": 1, "marketId": 1, "sortOrder": 9, "agencyContractNumber": "OLD-DUPLICATE"})
	exec(`SELECT legacy.build_campaigns($1);SELECT campaign.seed_briefs($1);SELECT legacy.build_campaign_context($1)`, snap)
	exec(`INSERT INTO readmodel.rfp_campaign_rules VALUES($1,1,'50',ARRAY[1]::bigint[],false);INSERT INTO readmodel.rfp_ad_types VALUES($1,1,1,1)`, snap)
	exec(`INSERT INTO flights.snapshots(digest,captured_at,metadata,counts)VALUES(repeat('b',64),clock_timestamp(),'{}','{}');INSERT INTO flights.import SELECT true,id FROM flights.snapshots`)
	exec(`INSERT INTO contracts.snapshots(digest,captured_at,metadata,counts)VALUES(repeat('b',64),clock_timestamp(),'{}','{}');INSERT INTO contracts.import SELECT true,id FROM contracts.snapshots`)
	exec(`INSERT INTO grid_source.snapshots(digest,captured_at,metadata,counts)VALUES(repeat('b',64),clock_timestamp(),'{}','{}');INSERT INTO grid_source.import SELECT true,id FROM grid_source.snapshots`)
	exec(`INSERT INTO grid_source.source SELECT id,'geopath_demo_category',10,'{"id":10,"title":"Adults 18+","rowStatus":1}' FROM grid_source.snapshots;INSERT INTO grid_source.source SELECT id,'proposal_tab',1,'{"id":1,"proposalId":1,"demoId":10,"values":"reach,frequency","sex":0}' FROM grid_source.snapshots`)
	exec(`INSERT INTO rfp_coverage.snapshots(digest,captured_at,metadata,counts)VALUES(repeat('b',64),clock_timestamp(),'{}','{}');INSERT INTO rfp_coverage.import SELECT true,id FROM rfp_coverage.snapshots`)
	exec(`INSERT INTO planner.source_snapshots(digest,captured_at,metadata,record_count)VALUES(repeat('b',64),clock_timestamp(),'{}',0);INSERT INTO planner.source_import SELECT true,id FROM planner.source_snapshots`)
	exec(`INSERT INTO campaign_catalog.snapshots(digest,captured_at,metadata,counts)VALUES(repeat('b',64),clock_timestamp(),'{}','{}');INSERT INTO campaign_catalog.import SELECT true,id FROM campaign_catalog.snapshots`)
	exec(`INSERT INTO campaign_catalog.source SELECT id,'lu_rfplostreasons',1,'{"id":1,"content":"Budget","rowStatus":1}'FROM campaign_catalog.snapshots;INSERT INTO campaign_catalog.source SELECT id,'team',1,'{"id":1,"teamName":"Qualified team","status":1,"rowStatus":1,"plantId":2}'FROM campaign_catalog.snapshots;INSERT INTO campaign_catalog.source SELECT id,'team_member',1,'{"id":1,"teamId":1,"userId":10}'FROM campaign_catalog.snapshots`)
	exec(`INSERT INTO grid.layouts(campaign_id,fields,updated_by)VALUES(1,'[{"key":"unitNumber","label":"Unit number","order":1}]',$1)`, a.ID)
	for _, v := range []struct {
		id     int
		scope  string
		client any
	}{{100, "client", 3}, {101, "shared", nil}} {
		exec(`INSERT INTO locations.lists(id,title,scope,client_id,category,source_data)VALUES($1,'Fixture library',$2,$3,'stores','{}')`, v.id, v.scope, v.client)
		exec(`INSERT INTO locations.campaign_links(campaign_id,list_id,role,reason)VALUES(1,$1,$2,'Fixture baseline')`, v.id, map[bool]string{true: "target", false: "exclude"}[v.id == 100])
	}
	for id := int64(1); id <= 3; id++ {
		source("billboard", id, map[string]any{"id": id, "companyId": 1, "unitNumber": fmt.Sprintf("B-%d", id), "marketId": 1, "typeId": 1, "rowStatus": 1, "status": 1, "latitude": "40", "longitude": "-75"})
		exec(`INSERT INTO readmodel.inventory(snapshot_id,id,company_id,unit_number,market,media_type,status,row_status,latitude,longitude)VALUES($1,$2,1,'B-'||$2::bigint::text,'Market One','Digital',1,1,40,-75)`, snap, id)
		exec(`INSERT INTO readmodel.rfp_inventory_rules VALUES($1,$2,1,1,1,0,'',true,'{}');INSERT INTO readmodel.inventory_markets VALUES($1,$2,1)`, snap, id)
		status, row := 1, 1
		if id == 2 {
			status = 2
		}
		if id == 3 {
			row = 0
		}
		source("proposal_billboard", id, map[string]any{"id": id, "proposalId": 1, "billboardId": id, "status": status, "rowStatus": row, "vendorQuote": "100.00", "clientRate": "150.00", "agencyCommission": "10", "agencyPay": "15", "doaProfit": "35", "spots": 1, "lineNumber": id, "insertionOrderId": 99, "privateKey": "fixture-private-media-key"})
		exec(`INSERT INTO readmodel.campaign_media(snapshot_id,id,campaign_id,unit_id,status,row_status,vendor_quote,client_rate,spots,line_number,insertion_order_id)VALUES($1,$2::bigint,1,$2::bigint,$3,$4,100,150,1,($2::bigint)::integer,99)`, snap, id, status, row)
	}
	source("proposal_billboard_details", 10, map[string]any{"id": 10, "proposalId": 1, "proposalBillboardId": 1, "billboardId": 1, "flightStart": "2027-01-01", "flightEnd": "2027-01-28", "vendorQuote": "100.00", "clientRate": "150.00"})
	source("proposal_billboard_details", 11, map[string]any{"id": 11, "proposalId": 1, "proposalBillboardId": 2, "billboardId": 2, "flightStart": "2027-01-01", "flightEnd": "2027-01-28"})
	exec(`INSERT INTO readmodel.campaign_blacklist VALUES($1,1,1,3)`, snap)
	exec(`INSERT INTO rfp.campaign_contacts(campaign_id,contact_id,availability,production,contracts,pop)VALUES(1,60,true,true,false,true)`)
	exec(`INSERT INTO flights.records(kind,id,campaign_id,data)VALUES('flight',1,1,'{"id":1,"proposalId":1,"startDate":"2027-01-01","endDate":"2027-02-28","periods":"2.1071","isBillable":1,"rowStatus":1}')`)
	seq := 0
	read := func(id int64) commercial.Workspace {
		t.Helper()
		v, e := svc.Workspace(ctx, a, id, 1)
		must(e)
		return v
	}
	command := func(id int64, action string, fields map[string]string) commercial.Command {
		t.Helper()
		d := read(id)
		seq++
		return commercial.Command{Action: action, Proof: d.Proof, Revision: d.Revision, RequestKey: fmt.Sprintf("commercial-test-%06d", seq), Reason: "Detailed proposal acceptance", Fields: fields, PeriodPolicy: "recalculate", Copy: commercial.DefaultCopy()}
	}
	preview := func(id int64, c commercial.Command) (commercial.Command, commercial.Workspace) {
		t.Helper()
		c.Preview = true
		v, e := svc.Command(ctx, a, id, c)
		must(e)
		if v.Workspace == nil || v.Workspace.PreviewToken == "" {
			t.Fatal("review missing")
		}
		c.Preview = false
		c.PreviewToken = v.Workspace.PreviewToken
		return c, *v.Workspace
	}
	save := func(id int64, c commercial.Command) commercial.Result {
		t.Helper()
		v, e := svc.Command(ctx, a, id, c)
		must(e)
		if v.Result == nil {
			t.Fatal("save missing")
		}
		return *v.Result
	}
	initial := read(1)
	if initial.Campaign.Version != 4 || initial.Revision != 0 || initial.Fields["oohBudget"] != "2000.00" || initial.Labels["contactId"] != "Buyer Fixture" {
		t.Fatal("initial source header", initial)
	}
	if _, e = svc.Workspace(ctx, a, 999, 1); !errors.Is(e, services.ErrNotFound) {
		t.Fatal("missing proposal", e)
	}
	options, e := svc.Options(ctx, a, 1, "client", "Fixture", 0)
	must(e)
	if len(options) != 1 || options[0].ID != 3 {
		t.Fatal("typed client search", options)
	}
	bad := command(1, "edit", map[string]string{"campaignName": ""})
	bad.NewProduct = &commercial.NewProduct{Name: "Orphan", Code: "ORPHAN"}
	bad.Preview = true
	if _, e = svc.Command(ctx, a, 1, bad); e == nil {
		t.Fatal("invalid proposal accepted")
	}
	if queryInt(`SELECT count(*)FROM crm.products`) != 0 {
		t.Fatal("validation created orphan product")
	}
	c, p := preview(1, command(1, "edit", map[string]string{"campaignName": "Reviewed detailed proposal", "oohBudget": "2500", "billingTypeId": "2", "photoFee": "125.50", "zipCodes": "10001 10002,10001", "creativeContactEmail": "creative@example.invalid"}))
	if p.Impact.RecalculatedFlights != 1 {
		t.Fatal("period review missing", p.Impact)
	}
	if queryInt(`SELECT count(*)FROM campaign.records`) != 0 {
		t.Fatal("preview mutated header")
	}
	r := save(1, c)
	if r.Version != 5 || r.Revision != 1 || !r.Changed {
		t.Fatal("versioned commercial save", r)
	}
	if replay := save(1, c); replay != r {
		t.Fatal("idempotent result", replay, r)
	}
	if queryInt(`SELECT ((data->>'periods')::numeric*10)::bigint FROM flights.records WHERE kind='flight'AND id=1`) != 20 {
		t.Fatal("billing periods not recalculated")
	}
	var originalName string
	must(db.QueryRow(`SELECT data->>'campaignName'FROM legacy.records WHERE source_table='proposal'`).Scan(&originalName))
	if originalName != "Detailed proposal fixture" {
		t.Fatal("source header overwritten")
	}
	if read(1).Fields["zipCodes"] != "10001,10002" {
		t.Fatal("ZIP canonicalization")
	}
	var fee string
	tx, e := db.Begin()
	must(e)
	settings, e := mediaSettings(ctx, tx, read(1).Campaign)
	must(e)
	fee = settings.PhotoFee
	must(tx.Rollback())
	if fee != "125.50" {
		t.Fatal("media settings stale", fee)
	}
	tx, e = db.Begin()
	must(e)
	billing, e := campaignBillingInputTx(ctx, tx, a, 1, 0)
	must(e)
	if billing.Source.BillingType != 2 {
		t.Fatal("billing reads source header")
	}
	must(tx.Rollback())
	c, _ = preview(1, command(1, "edit", map[string]string{"oohBudget": "2500.00"}))
	noop := save(1, c)
	if noop.Changed || noop.Version != 5 || noop.Revision != 1 {
		t.Fatal("no-op manufactured change", noop)
	}
	c, _ = preview(1, command(1, "edit", map[string]string{"dueDate": "", "clientDueDate": ""}))
	save(1, c)
	if read(1).Fields["dueDate"] != "" {
		t.Fatal("deadline clear fell back to source")
	}
	cleared := read(1)
	must(services.NewRFPService(NewRFPs(db)).Deadlines(ctx, a, 1, models.RFPDeadlines{
		Revision:  queryInt(`SELECT revision FROM rfp.campaign_settings WHERE campaign_id=1`),
		VendorDue: "2027-01-05T11:00", ClientDue: "2027-01-06T11:00",
	}))
	replaced := read(1)
	if commercial.Comparable("dueDate", replaced.Fields["dueDate"]) != commercial.Comparable("dueDate", "2027-01-05T11:00") || replaced.Proof == cleared.Proof || replaced.Campaign.Version <= cleared.Campaign.Version {
		t.Fatal("RFP deadline replacement did not invalidate commercial state", replaced.Fields["dueDate"])
	}
	c, _ = preview(1, command(1, "edit", map[string]string{"dueDate": "2027-01-05T12:00", "clientDueDate": "2027-01-06T12:00"}))
	save(1, c)
	c, _ = preview(1, command(1, "stage", map[string]string{"status": "5"}))
	save(1, c)
	if read(1).Fields["strength"] != "75" {
		t.Fatal("hold minimum strength")
	}
	c, _ = preview(1, command(1, "edit", map[string]string{"strength": "100"}))
	save(1, c)
	c, _ = preview(1, command(1, "stage", map[string]string{"status": "2", "jobStatus": "1"}))
	save(1, c)
	won := read(1)
	if won.Fields["dateToContract"] == "" || strings.HasPrefix(won.Fields["dateToContract"], "0000-") {
		t.Fatal("first won milestone")
	}
	exec(`INSERT INTO contracts.records(kind,id,legacy_id,campaign_id,party_id,phase,data)VALUES('vendor',99,99,1,1,'legacy','{"miInitials":"XX","contractNumber":"KEEP-ISSUED"}')`)
	bad = command(1, "stage", map[string]string{"status": "6"})
	bad.Preview = true
	if _, e = svc.Command(ctx, a, 1, bad); e == nil {
		t.Fatal("revert ignored issued evidence")
	}
	bad.AcknowledgeIssued = true
	c, p = preview(1, bad)
	if p.Impact.IssuedContracts != 1 {
		t.Fatal("legacy issued agreement not counted")
	}
	save(1, c)
	reverted := read(1)
	if reverted.Fields["jobStatus"] != "0" || reverted.Fields["dateToContract"] != won.Fields["dateToContract"] {
		t.Fatal("revert lost milestone or job state")
	}
	bad = command(1, "stage", map[string]string{"status": "3"})
	bad.Preview = true
	if _, e = svc.Command(ctx, a, 1, bad); e == nil {
		t.Fatal("lost reason missing")
	}
	bad.Fields["lostReason"] = "Client budget withdrawn"
	c, _ = preview(1, bad)
	save(1, c)
	c, _ = preview(1, command(1, "stage", map[string]string{"status": "5"}))
	save(1, c)
	if read(1).Fields["strength"] != "100" {
		t.Fatal("hold lowered higher strength")
	}
	bad = command(1, "edit", map[string]string{"clientId": "4", "productId": "0", "contactId": "0"})
	bad.Preview = true
	if _, e = svc.Command(ctx, a, 1, bad); e == nil {
		t.Fatal("client change retained private libraries")
	}
	c = command(1, "edit", map[string]string{"photoFee": "125.50"})
	c.NewProduct = &commercial.NewProduct{Name: "New transactional product", Code: "NEW"}
	c.NewBuyer = &commercial.NewBuyer{CompanyID: 3, First: "Atomic", Last: "Buyer", Email: "atomic@example.invalid"}
	c, _ = preview(1, c)
	save(1, c)
	if queryInt(`SELECT count(*)FROM crm.products WHERE code='NEW'`) != 1 || queryInt(`SELECT count(*)FROM crm.contacts WHERE email='atomic@example.invalid'`) != 1 {
		t.Fatal("inline references not atomic")
	}
	stale := command(1, "edit", map[string]string{"oohBudget": "2600"})
	stale, _ = preview(1, stale)
	current := read(1)
	_, e = services.NewCampaignService(NewCampaigns(db)).UpdateBrief(ctx, a, 1, models.CampaignBriefChanges{Revision: queryInt(`SELECT revision FROM campaign.briefs WHERE campaign_id=1`), Fields: map[string]string{"specialNotes": "Reviewed narrative"}})
	must(e)
	if _, e = svc.Command(ctx, a, 1, stale); !errors.Is(e, services.ErrConflict) {
		t.Fatal("brief edit did not invalidate commercial review", e)
	}
	if read(1).Campaign.Version <= current.Campaign.Version {
		t.Fatal("brief edit did not advance proposal version")
	}
	c = command(1, "duplicate", map[string]string{"campaignName": "Complete independent copy", "startDate": "2028-02-01", "endDate": "2028-02-28"})
	c, p = preview(1, c)
	if p.Impact.Counts.Media != 1 || p.Impact.Counts.Removed != 1 || p.Impact.Counts.Details != 2 || p.Impact.Counts.Layout != 1 {
		t.Fatal("copy preview scope", p.Impact)
	}
	copyResult := save(1, c)
	copyID := copyResult.CampaignID
	if copyID < 1000000000 || copyResult.Version != 1 || copyResult.Revision != 1 {
		t.Fatal("native copy identity", copyResult)
	}
	copyState := read(copyID)
	if copyState.Campaign.StageID != 1 || copyState.Fields["externalId"] != "0" || copyState.Fields["quickbooksInvoiceNumber"] != "" || copyState.Fields["agencyApproval"] != "0" || copyState.Fields["dateToContract"] != "" {
		t.Fatal("copy reused execution metadata", copyState.Fields)
	}
	if save(1, c).CampaignID != copyID {
		t.Fatal("retry duplicated twice")
	}
	collision := command(copyID, "edit", map[string]string{"campaignName": "Cross-campaign retry must fail"})
	collision.RequestKey = c.RequestKey
	collision, _ = preview(copyID, collision)
	if _, e = svc.Command(ctx, a, copyID, collision); !errors.Is(e, services.ErrConflict) {
		t.Fatal("request key reuse across campaigns did not conflict", e)
	}
	if queryInt(`SELECT count(*)FROM campaign_media.entries WHERE campaign_id=$1`, copyID) != 2 || queryInt(`SELECT count(*)FROM campaign.media_details WHERE campaign_id=$1`, copyID) != 2 {
		t.Fatal("copy missing rows")
	}
	if queryInt(`SELECT count(*)FROM campaign.media_details d JOIN campaign_media.entries m ON m.id=d.media_id AND m.campaign_id=d.campaign_id WHERE d.campaign_id=$1 AND(d.data->>'proposalBillboardId')::bigint=m.id AND d.data->>'flightStart'='2028-02-01'`, copyID) != 2 {
		t.Fatal("detail parent mapping/date rebasing")
	}
	if queryInt(`SELECT count(*)FROM campaign_media.entries WHERE campaign_id=$1 AND coalesce((data->>'insertionOrderId')::bigint,0)<>0`, copyID) != 0 {
		t.Fatal("copied contract identity")
	}
	for _, table := range []string{"rfp.requests", "flights.records", "contracts.records", "financial.issuance_documents", "production.orders"} {
		if queryInt(`SELECT count(*)FROM `+table+` WHERE campaign_id=$1`, copyID) != 0 {
			t.Fatal("execution records copied", table)
		}
	}
	if queryInt(`SELECT count(*)FROM rfp.delivery_outbox o JOIN rfp.requests r ON r.id=o.request_id WHERE r.campaign_id=$1`, copyID) != 0 {
		t.Fatal("copied RFP delivery")
	}
	workspace, e := services.NewCampaignService(NewCampaigns(db)).Workspace(ctx, a, copyID, models.CampaignSectionQuery{})
	must(e)
	if workspace.Campaign.DisplayName() != "Complete independent copy" || workspace.Context.BillingTypeID != 2 {
		t.Fatal("campaign child context stale", workspace.Context)
	}
	if queryInt(`SELECT count(*)FROM rfp.campaign_contacts WHERE campaign_id=$1 AND contact_id=60 AND availability AND production AND pop AND NOT contracts`, copyID) != 1 {
		t.Fatal("contact roles lost")
	}
	if queryInt(`SELECT count(*)FROM readmodel.effective_campaign_markets WHERE campaign_id=$1 AND agency_contract_number IS NOT NULL`, copyID) != 0 {
		t.Fatal("market contract number copied")
	}
	if queryInt(`SELECT count(*)FROM grid_source.proposal WHERE id=$1 AND campaignname='Complete independent copy'`, copyID) != 1 || queryInt(`SELECT count(*)FROM grid_source.proposal_tab WHERE proposalid=$1`, copyID) != 1 {
		t.Fatal("Grid adapters cannot see copy")
	}
	var nativeRows int64
	must(db.QueryRow(`SELECT count(*)FROM rfp.eligible_units($1,$2,NULL,true)`, snap, copyID).Scan(&nativeRows))
	if nativeRows != 2 {
		t.Fatal("RFP cannot see native copy", nativeRows)
	}
	tx, e = db.Begin()
	must(e)
	_, brief, _, e := campaignRFPState(ctx, tx, copyID)
	must(e)
	must(tx.Rollback())
	if brief.Name != "Complete independent copy" {
		t.Fatal("RFP header stale")
	}
	version, e := svc.Version(ctx, a, copyID, 1)
	must(e)
	if strings.Contains(string(version.Payload), "fixture-private") || version.Fields["campaignName"] != "Complete independent copy" {
		t.Fatal("version leaked credentials or wrong header")
	}
	frozen := string(version.Payload)
	c, _ = preview(copyID, command(copyID, "edit", map[string]string{"campaignName": "Later independent copy"}))
	save(copyID, c)
	v2, e := svc.Version(ctx, a, copyID, 1)
	must(e)
	if string(v2.Payload) != frozen {
		t.Fatal("historical version changed")
	}
	if _, e = db.Exec(`UPDATE campaign.versions SET reason='tampered'`); e == nil {
		t.Fatal("mutable versions")
	}
	source("proposal_billboard_details", 99, map[string]any{"id": 99, "proposalId": 1, "proposalBillboardId": 999, "billboardId": 1})
	bad = command(1, "duplicate", nil)
	bad.Preview = true
	if _, e = svc.Command(ctx, a, 1, bad); e == nil {
		t.Fatal("orphan detail copied silently")
	}
	bad.Copy.SkipOrphanDetails = true
	c, _ = preview(1, bad)
	save(1, c)
	c = command(1, "edit", map[string]string{"oohBudget": "2700"})
	c, _ = preview(1, c)
	exec(`UPDATE flights.records SET revision=revision+1,data=jsonb_set(data,'{periods}','"2"')WHERE campaign_id=1`)
	if _, e = svc.Command(ctx, a, 1, c); e == nil {
		t.Fatal("related graph drift accepted")
	}
	c = command(1, "edit", map[string]string{"oohBudget": "2800"})
	c, _ = preview(1, c)
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	second := c
	second.RequestKey = "concurrent-commercial-second"
	second.PreviewToken = ""
	second, _ = preview(1, second)
	for _, v := range []commercial.Command{c, second} {
		wg.Add(1)
		go func(v commercial.Command) { defer wg.Done(); _, e := svc.Command(ctx, a, 1, v); errs <- e }(v)
	}
	wg.Wait()
	close(errs)
	ok, conflict := 0, 0
	for e := range errs {
		if e == nil {
			ok++
		} else if errors.Is(e, services.ErrConflict) {
			conflict++
		} else {
			t.Fatal(e)
		}
	}
	if ok != 1 || conflict != 1 {
		t.Fatal("concurrent proposal writes", ok, conflict)
	}
	c = command(copyID, "archive", nil)
	c, _ = preview(copyID, c)
	save(copyID, c)
	if read(copyID).Campaign.RowStatus == 1 {
		t.Fatal("archive missing")
	}
	bad = command(copyID, "edit", map[string]string{"oohBudget": "10"})
	bad.Preview = true
	if _, e = svc.Command(ctx, a, copyID, bad); !errors.Is(e, services.ErrDeleted) {
		t.Fatal("archived edit", e)
	}
	c = command(copyID, "restore", nil)
	c, _ = preview(copyID, c)
	save(copyID, c)
	vendor := a
	vendor.Role = "vendor"
	if _, e = svc.Workspace(ctx, vendor, 1, 1); !errors.Is(e, services.ErrForbidden) {
		t.Fatal("vendor read", e)
	}
	staleActor := a
	staleActor.AuthVersion++
	if _, e = svc.Workspace(ctx, staleActor, 1, 1); e == nil {
		t.Fatal("stale auth")
	}
	exec(`UPDATE users SET active=false WHERE id=$1`, a.ID)
	if _, e = svc.Workspace(ctx, a, 1, 1); e == nil {
		t.Fatal("disabled actor")
	}
	exec(`UPDATE users SET active=true WHERE id=$1`, a.ID)
	if os.Getenv("DOA_COMMERCIAL_LARGE") == "1" {
		exec(`INSERT INTO locations.points(list_id,name,latitude,longitude)SELECT 100,'Target '||i,40+i::float8/100000,-75 FROM generate_series(1,13000)i`)
		exec(`INSERT INTO readmodel.campaign_media(snapshot_id,id,campaign_id,unit_id,status,row_status,vendor_quote,client_rate,spots,line_number)SELECT $1,10000+i,1,i,1,1,100,150,1,i FROM generate_series(1,2500)i`, snap)
		exec(`INSERT INTO legacy.records(snapshot_id,source_table,source_id,data)SELECT $1,'proposal_billboard',10000+i,jsonb_build_object('id',10000+i,'proposalId',1,'billboardId',i,'status',1,'rowStatus',1,'spots',1,'lineNumber',i,'vendorQuote','100.00','clientRate','150.00')FROM generate_series(1,2500)i`, snap)
		start := time.Now()
		c = command(1, "duplicate", map[string]string{"campaignName": "Scale copy"})
		c.Copy.SkipOrphanDetails = true
		c, p = preview(1, c)
		large := save(1, c)
		elapsed := time.Since(start)
		if p.Impact.Counts.Media != 2501 || queryInt(`SELECT count(*)FROM campaign_media.entries WHERE campaign_id=$1`, large.CampaignID) != 2502 {
			t.Fatal("large graph was truncated")
		}
		if elapsed > 20*time.Second {
			t.Fatal("large copy exceeded interactive budget", elapsed)
		}
		t.Logf("2502 media rows and 13000 linked targets copied/reviewed in %s; points reused, not duplicated", elapsed)
	}
	if queryInt(`SELECT count(*)FROM record_audit.events WHERE relation='campaign.records'AND actor_id=$1`, a.ID) == 0 {
		t.Fatal("missing user attribution")
	}
	if len(read(1).Versions) > 20 {
		t.Fatal("unbounded history")
	}
	if !slices.Contains(orderedMarkets(commercialGraph{Markets: []struct {
		ID        int64  `json:"id"`
		Order     int    `json:"order"`
		Reference string `json:"reference"`
	}{{ID: 1}, {ID: 1}}}), int64(1)) {
		t.Fatal("market canonical scope")
	}
}
