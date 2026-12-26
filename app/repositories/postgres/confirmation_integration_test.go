package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"gohst/app/confirmation"
	"gohst/app/models"
	"gohst/app/services"
	"gohst/app/storage"
	"gohst/internal/utils"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestConfirmations(t *testing.T) {
	dsn := os.Getenv("DOA_CONFIRMATIONS_TEST_DSN")
	if dsn == "" {
		t.Skip("run scripts/verify_confirmations.py")
	}
	db, e := sql.Open("postgres", dsn)
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	db.SetMaxOpenConns(6)
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	var database string
	must(db.QueryRow(`SELECT current_database()`).Scan(&database))
	if !strings.HasPrefix(database, "doamanager_slice_test_") {
		t.Fatal("disposable database required")
	}
	exec := func(q string, args ...any) { t.Helper(); _, e := db.Exec(q, args...); must(e) }
	count := func(q string, args ...any) int64 {
		t.Helper()
		var n int64
		must(db.QueryRow(q, args...).Scan(&n))
		return n
	}
	exec(`INSERT INTO roles(name)VALUES('admin')ON CONFLICT DO NOTHING`)
	staff := models.StaffProfile{Role: "admin", FirstName: "Staff", LastName: "Tester"}
	must(db.QueryRow(`INSERT INTO users(firstname,lastname,email,password_hash,role_id)VALUES('Staff','Tester','holds-staff@example.invalid','unused',(SELECT id FROM roles WHERE name='admin'))RETURNING id,auth_version`).Scan(&staff.ID, &staff.AuthVersion))
	var snap int64
	must(db.QueryRow(`INSERT INTO legacy.snapshots(digest,source,captured_at,metadata)VALUES(repeat('a',64),'doa_manager',now(),'{"version":5}')RETURNING id`).Scan(&snap))
	exec(`INSERT INTO legacy.current_snapshot VALUES(true,$1)`, snap)
	source := func(table string, id int64, v any) {
		t.Helper()
		exec(`INSERT INTO legacy.records(snapshot_id,source_table,source_id,data)VALUES($1,$2,$3,$4)`, snap, table, id, confirmationJSON(v))
	}
	for _, co := range []struct {
		id   int64
		name string
	}{{1, "Vendor One"}, {2, "Vendor Two"}} {
		exec(`INSERT INTO crm.companies(id,legacy_id,name,type_id,email,phone,business_status,is_deleted)VALUES($1,$1,$2,3,'','',1,false)`, co.id, co.name)
		source("company", co.id, map[string]any{"id": co.id, "companyName": co.name, "companyTypeId": 3, "status": 1, "rowStatus": 1})
	}
	source("proposal", 1, map[string]any{"id": 1, "campaignName": "Hold and reconfirmation acceptance", "title": "", "status": 5, "jobStatus": 0, "rowStatus": 1, "version": 1, "startDate": "2030-01-01", "endDate": "2030-01-28", "dueDate": "2030-01-01 12:00:00", "clientDueDate": "2030-01-02 12:00:00", "dateCreated": "2026-01-01", "oohBudget": "10000", "billingTypeId": 1, "holdUntilDate": "2030-01-31", "privateKey": "hold-fixture-private-key", "clientRate": "DO-NOT-LEAK"})
	for _, typ := range []struct {
		id      int64
		digital int
	}{{1, 1}, {2, 0}} {
		source("lu_advertisingtype", typ.id, map[string]any{"id": typ.id, "content": map[bool]string{true: "Digital", false: "Static"}[typ.digital == 1], "isDigital": typ.digital, "rowStatus": 1})
	}
	source("lu_market", 1, map[string]any{"id": 1, "dmaShort": "Market One", "dma": "Market One", "rowStatus": 1})
	for id := int64(1); id <= 4; id++ {
		co := int64(1)
		typ := 1
		if id == 2 {
			typ = 2
		}
		if id == 3 {
			co = 2
		}
		source("billboard", id, map[string]any{"id": id, "companyId": co, "unitNumber": fmt.Sprintf("UNIT-%d", id), "locationName": "Fixture board", "typeId": typ, "marketId": 1, "rowStatus": 1, "status": 1, "adWidth": 1920, "adHeight": 1080, "bleedWidth": "120.00", "bleedHeight": "240.00", "shipToLocationId": 100, "privateKey": "hold-fixture-private-inventory"})
		source("proposal_billboard", id, map[string]any{"id": id, "proposalId": 1, "billboardId": id, "status": 1, "rowStatus": 1, "vendorQuote": "100", "clientRate": "250", "spots": 1})
	}
	exec(`SELECT legacy.build_directory($1)`, snap)
	exec(`SELECT legacy.build_campaigns($1)`, snap)
	exec(`SELECT campaign.seed_briefs($1)`, snap)
	exec(`INSERT INTO readmodel.rfp_inventory_rules(snapshot_id,unit_id,company_id,type_id,market_id,strength,is_digital,saved_rates)SELECT snapshot_id,id,company_id,CASE WHEN id=2 THEN 2 ELSE 1 END,1,'',id<>2,'{}'FROM readmodel.inventory`)
	exec(`INSERT INTO readmodel.rfp_availability(snapshot_id,id,campaign_id,unit_id,available,row_status,rate_type,entered_rate,four_week_rate,production,installation,spots,start_raw,end_raw,notes)SELECT snapshot_id,id,1,id,1,1,4,100,100,0,0,1,'2030-01-01','2030-01-28','Original quote'FROM readmodel.inventory`)
	for id := int64(1); id <= 4; id++ {
		source("availability", id, map[string]any{"id": id, "proposalId": 1, "billboardId": id, "available": 1, "askingPrice": "100.00", "rowStatus": 1, "isReconfirmed": 0})
	}
	exec(`INSERT INTO readmodel.rfp_campaign_rules VALUES($1,1,'50',ARRAY[1,2]::bigint[],false)`, snap)
	exec(`INSERT INTO flights.snapshots(digest,captured_at,metadata,counts)VALUES(repeat('b',64),now(),'{}','{}')`)
	exec(`INSERT INTO flights.import SELECT true,id FROM flights.snapshots`)
	exec(`INSERT INTO grid_source.snapshots(digest,captured_at,metadata,counts)VALUES(repeat('c',64),now(),'{}','{}')`)
	exec(`INSERT INTO grid_source.import SELECT true,id FROM grid_source.snapshots`)
	exec(`INSERT INTO grid_source.source SELECT id,'location',100,'{"id":100,"companyId":1,"locationTypeId":3,"locationName":"Vendor Warehouse","address":"1 Main St","city":"New York","state":1,"zip":"10001","rowStatus":1}' FROM grid_source.snapshots`)
	exec(`INSERT INTO flights.records(kind,id,campaign_id,flight_id,data)VALUES('flight',1,1,1,'{"id":1,"startDate":"2030-01-01","endDate":"2030-01-28","rowStatus":1}')`)
	for id := int64(1); id <= 4; id++ {
		onHold := 0
		if id == 4 {
			onHold = 1
		}
		data := map[string]any{"id": id + 10, "billboardId": id, "proposalId": 1, "flightDateId": 1, "startDate": "0000-00-00 00:00:00.000000", "endDate": "0000-00-00 00:00:00.000000", "rowStatus": 1, "onHold": onHold, "vendorPeriodCost": "90.00", "vendorSpots": "1", "clientPeriodCost": "250.00"}
		exec(`INSERT INTO flights.records(kind,id,legacy_id,campaign_id,flight_id,data)VALUES('assignment',$1,$1,1,1,$2)`, id+10, confirmationJSON(data))
		exec(`INSERT INTO flights.source SELECT id,'billboard_pop',$1,$2 FROM flights.snapshots`, id+10, confirmationJSON(data))
	}
	actors := []models.StaffProfile{}
	for i := 0; i < 3; i++ {
		co := int64(1)
		contact := int64(10 + i)
		if i == 2 {
			co = 2
		}
		email := fmt.Sprintf("holds-vendor-%d@example.invalid", i)
		password := "unused-test-password"
		if i == 0 && os.Getenv("DOA_BROWSER_VENDOR_PASSWORD") != "" {
			password = os.Getenv("DOA_BROWSER_VENDOR_PASSWORD")
		}
		hash, e := utils.HashPassword(password)
		must(e)
		actor := models.StaffProfile{Role: "vendor", FirstName: "Vendor", LastName: fmt.Sprint(i)}
		must(db.QueryRow(`INSERT INTO users(firstname,lastname,email,password_hash,role_id)VALUES('Vendor',$1,$2,$3,(SELECT id FROM roles WHERE name='vendor'))RETURNING id,auth_version`, fmt.Sprint(i), email, hash).Scan(&actor.ID, &actor.AuthVersion))
		actors = append(actors, actor)
		exec(`INSERT INTO crm.contacts(id,company_id,source_company_id,first_name,last_name,title,email,office_phone,mobile_phone,home_phone,fax_phone,business_status,is_deleted)VALUES($1,$2,$2,'Vendor',$3,'',$4,'','','','',1,false)`, contact, co, fmt.Sprint(i), email)
		exec(`INSERT INTO portal.memberships(company_id,account_id,login_email,state,created_by)VALUES($1,$2,$3,'active',$4)`, co, actor.ID, email, staff.ID)
		exec(`INSERT INTO portal.membership_contacts SELECT id,company_id,$2 FROM portal.memberships WHERE account_id=$1`, actor.ID, contact)
		exec(`INSERT INTO rfp.campaign_contacts(campaign_id,contact_id,availability,production,contracts,pop)VALUES(1,$1,true,true,false,true)`, contact)
	}
	ctx := context.Background()
	svc := services.NewConfirmationService(NewConfirmations(db))
	serial := 0
	workspace := func(a models.StaffProfile, v int64, k string) confirmation.Workspace {
		t.Helper()
		w, e := svc.Workspace(ctx, a, 1, confirmation.Query{CompanyID: v, Kind: k, Page: 1})
		must(e)
		return w
	}
	find := func(w confirmation.Workspace, id int64) confirmation.Row {
		t.Helper()
		for _, r := range w.Rows {
			if r.Question.TargetID == id {
				return r
			}
		}
		t.Fatalf("missing row %d", id)
		return confirmation.Row{}
	}
	command := func(a models.StaffProfile, v int64, k, action string, ids ...int64) confirmation.Command {
		t.Helper()
		w := workspace(a, v, k)
		serial++
		c := confirmation.Command{Action: action, Kind: k, Proof: w.Proof, RequestKey: fmt.Sprintf("confirmations-test-%06d", serial), Reason: "Detailed confirmation acceptance", ResponseDue: "2030-01-15T12:00", HoldUntil: "2030-01-31", Acknowledged: true, Certified: true, Contacts: []int64{10}}
		if v == 2 {
			c.Contacts = []int64{12}
		}
		for _, id := range ids {
			r := find(w, id)
			c.Targets = append(c.Targets, confirmation.Target{ID: id, Revision: r.Revision, Generation: r.Generation, Proof: r.Proof})
		}
		return c
	}
	preview := func(a models.StaffProfile, v int64, c confirmation.Command) confirmation.Command {
		t.Helper()
		c.Preview = true
		out, e := svc.Command(ctx, a, 1, v, c)
		must(e)
		if out.Review == nil || out.Review.Token == "" {
			t.Fatal("missing reviewed action")
		}
		c.Preview = false
		c.ReviewToken = out.Review.Token
		return c
	}
	save := func(a models.StaffProfile, v int64, c confirmation.Command) confirmation.Result {
		t.Helper()
		out, e := svc.Command(ctx, a, 1, v, c)
		must(e)
		if out.Result == nil {
			t.Fatal("missing result")
		}
		return *out.Result
	}
	initial := workspace(staff, 1, "hold")
	if initial.Counts.Total != 3 || find(initial, 14).State != "accepted" || len(initial.Addresses) != 1 || !initial.SourceReady || find(initial, 11).Question.Start != "2030-01-01" || find(initial, 11).Question.End != "2030-01-28" {
		t.Fatal("source hold scope", initial)
	}
	raw := confirmationJSON(workspace(actors[0], 1, "hold"))
	if strings.Contains(raw, "DO-NOT-LEAK") || strings.Contains(raw, "250.00") || strings.Contains(raw, "hold-fixture-private") {
		t.Fatal("vendor private-data leak")
	}
	if _, e = svc.Workspace(ctx, actors[0], 1, confirmation.Query{CompanyID: 2}); !errors.Is(e, services.ErrForbidden) {
		t.Fatal("cross-vendor access", e)
	}
	c := preview(staff, 1, command(staff, 1, "hold", "request", 11, 12))
	result := save(staff, 1, c)
	if save(staff, 1, c) != result {
		t.Fatal("retry changed result")
	}
	if count(`SELECT count(*)FROM confirmation.outbox WHERE state='prepared'`) != 1 || count(`SELECT count(*)FROM confirmation.targets`) != 2 {
		t.Fatal("request was not atomic")
	}
	_ = save(staff, 2, preview(staff, 2, command(staff, 2, "hold", "request", 13)))
	answerCommand := func(a models.StaffProfile, v int64, id int64, state string) confirmation.Command {
		t.Helper()
		c := command(a, v, "hold", "respond", id)
		r := find(workspace(a, v, "hold"), id)
		c.Answers = []confirmation.Answer{{TargetID: id, Revision: r.Revision, Generation: r.Generation, State: state, PixelWidth: 1920, PixelHeight: 1080, ShipToID: 100, BleedWidth: 120, BleedHeight: 240}}
		return c
	}
	answered11 := preview(actors[0], 1, answerCommand(actors[0], 1, 11, "accepted"))
	save(actors[0], 1, answered11)
	b := answerCommand(actors[1], 1, 12, "backup")
	b.Answers[0].BackupUntil = "2030-01-18"
	save(actors[1], 1, preview(actors[1], 1, b))
	other := answerCommand(actors[2], 2, 13, "declined")
	other.Answers[0].Reason = "Vendor cannot hold these dates"
	save(actors[2], 2, preview(actors[2], 2, other))
	w := workspace(staff, 1, "hold")
	if w.Counts.Accepted != 2 || w.Counts.Backup != 1 || find(w, 11).Stale {
		t.Fatal("response state / own response caused drift", w.Counts, find(w, 11))
	}
	if count(`SELECT (data->>'onHold')::int FROM flights.records WHERE kind='assignment'AND id=11`) != 1 {
		t.Fatal("flight state not connected")
	}
	old := find(workspace(actors[0], 1, "hold"), 11)
	reset := command(staff, 1, "hold", "reset", 11)
	reset.Acknowledged = false
	reset.Preview = true
	if _, e = svc.Command(ctx, staff, 1, 1, reset); e == nil {
		t.Fatal("unacknowledged reset")
	}
	reset.Acknowledged = true
	reset = preview(staff, 1, reset)
	save(staff, 1, reset)
	w = workspace(staff, 1, "hold")
	new11 := find(w, 11)
	if new11.State != "pending" || new11.Generation != old.Generation+1 || find(w, 12).State != "backup" || find(workspace(staff, 2, "hold"), 13).State != "declined" {
		t.Fatal("reset affected another response")
	}
	if count(`SELECT count(*)FROM confirmation.responses`) != 3 || count(`SELECT count(*)FROM confirmation.outbox WHERE state='cancelled'`) != 1 {
		t.Fatal("reset erased evidence or failed to cancel prepared notification")
	}
	if _, e = svc.Command(ctx, actors[0], 1, 1, answered11); e != nil {
		t.Fatal("exact retry should return original receipt", e)
	}
	stale := answered11
	stale.RequestKey = "stale-vendor-after-reset"
	if _, e = svc.Command(ctx, actors[0], 1, 1, stale); !errors.Is(e, services.ErrConflict) {
		t.Fatal("old vendor form answered new round", e)
	}
	filter, e := svc.Workspace(ctx, staff, 1, confirmation.Query{CompanyID: 1, Kind: "hold", RespondentID: 11})
	must(e)
	if len(filter.Rows) != 1 || filter.Rows[0].Question.TargetID != 12 {
		t.Fatal("respondent filter crosses responses", filter.Rows)
	}
	save(staff, 1, preview(staff, 1, command(staff, 1, "hold", "reset", 14)))
	if count(`SELECT (data->>'onHold')::int FROM flights.source WHERE source_table='billboard_pop'AND source_id=14`) != 1 {
		t.Fatal("historical source hold rewritten")
	}
	bad := answerCommand(actors[0], 1, 11, "accepted")
	bad.Answers[0].PixelHeight = 0
	bad.Preview = true
	if _, e = svc.Command(ctx, actors[0], 1, 1, bad); e == nil {
		t.Fatal("accepted digital hold without dimensions")
	}
	// Two independently reviewed answers for one generation cannot both commit.
	left := preview(actors[0], 1, answerCommand(actors[0], 1, 11, "accepted"))
	right := preview(actors[1], 1, answerCommand(actors[1], 1, 11, "accepted"))
	errs := make(chan error, 2)
	var group sync.WaitGroup
	for i, cmd := range []confirmation.Command{left, right} {
		group.Add(1)
		go func(a models.StaffProfile, cmd confirmation.Command) {
			defer group.Done()
			_, err := svc.Command(ctx, a, 1, 1, cmd)
			errs <- err
		}(actors[i], cmd)
	}
	group.Wait()
	close(errs)
	ok, conflicts := 0, 0
	for err := range errs {
		if err == nil {
			ok++
		} else if errors.Is(err, services.ErrConflict) {
			conflicts++
		} else {
			t.Fatal(err)
		}
	}
	if ok != 1 || conflicts != 1 {
		t.Fatal("concurrent answers", ok, conflicts)
	}
	// Reconfirmation is independent of the original RFP answers and hold responses.
	rec := command(staff, 1, "reconfirm", "request", 1)
	save(staff, 1, preview(staff, 1, rec))
	rw := workspace(actors[0], 1, "reconfirm")
	rr := find(rw, 1)
	respond := command(actors[0], 1, "reconfirm", "respond", 1)
	respond.Answers = []confirmation.Answer{{TargetID: 1, Revision: rr.Revision, Generation: rr.Generation, State: "declined", Reason: "Unavailable for the new dates"}}
	save(actors[0], 1, preview(actors[0], 1, respond))
	if find(workspace(staff, 1, "hold"), 11).State != "accepted" {
		t.Fatal("reconfirmation changed hold state")
	}
	var available int
	var rate string
	must(db.QueryRow(mediaQuotesCTE+`SELECT available,rate FROM quotes WHERE unit_id=1`, int64(1)).Scan(&available, &rate))
	if available != 2 || rate != "100" {
		t.Fatal("reconfirmation did not update current availability independently of price", available, rate)
	}
	save(staff, 1, preview(staff, 1, command(staff, 1, "reconfirm", "reset", 1)))
	must(db.QueryRow(mediaQuotesCTE+`SELECT available,rate FROM quotes WHERE unit_id=1`, int64(1)).Scan(&available, &rate))
	if available != 0 || count(`SELECT available FROM readmodel.rfp_availability WHERE unit_id=1`) != 1 {
		t.Fatal("new round reused an old confirmed answer or rewrote original RFP")
	}
	detail := command(actors[0], 1, "hold", "details", 11)
	state := find(workspace(actors[0], 1, "hold"), 11)
	answer := state.Answer
	answer.Revision = state.Revision
	answer.Generation = state.Generation
	detail.Answers = []confirmation.Answer{answer}
	beforeEvents := count(`SELECT count(*)FROM confirmation.events`)
	unchanged := save(actors[0], 1, preview(actors[0], 1, detail))
	if unchanged.Count != 0 || count(`SELECT count(*)FROM confirmation.events`) != beforeEvents {
		t.Fatal("unchanged details manufactured a response")
	}
	// Real private documents can satisfy the static alternative without overwriting
	// official inventory, and native document IDs exceed the old 32-bit limit.
	fileRoot := os.Getenv("CONTRACT_ASSET_ROOT")
	if fileRoot == "" {
		fileRoot = t.TempDir()
	}
	files, err := storage.NewFlightLocal(fileRoot, nil)
	must(err)
	defer files.Close()
	documents := services.NewDocumentService(NewDocuments(db), &storage.DocumentLocal{FlightLocal: files})
	document, err := documents.Change(ctx, actors[1], 1, 1, 0, "create", models.DocumentChange{RequestKey: "confirmation-spec-fixture", Title: "Vendor static specification"}, "vendor-spec.pdf", strings.NewReader("%PDF-1.4\n1 0 obj<</Type/Catalog>>endobj\n%%EOF\n"))
	must(err)
	if document.ID < 1000000000000 {
		t.Fatal("native document identity")
	}
	save(staff, 1, preview(staff, 1, command(staff, 1, "hold", "reset", 12)))
	static := answerCommand(actors[1], 1, 12, "backup")
	static.Answers[0].BackupUntil = "2030-01-19"
	static.Answers[0].BleedWidth = 0
	static.Answers[0].BleedHeight = 0
	static.Answers[0].SpecDocumentID = document.ID
	static.Answers[0].SpecFileID = 999999 // Must not trust a caller-supplied file identity.
	save(actors[1], 1, preview(actors[1], 1, static))
	staticRow := find(workspace(staff, 1, "hold"), 12)
	if staticRow.Answer.SpecFileID == 0 || staticRow.Answer.SpecFileID == 999999 || staticRow.Answer.ShipTo == nil || staticRow.Answer.ShipTo.Address != "1 Main St" {
		t.Fatal("file/address evidence was not frozen", staticRow.Answer)
	}
	if count(`SELECT count(*)FROM confirmation.responses WHERE spec_document_id=$1 AND spec_file_id IS NOT NULL`, document.ID) != 1 {
		t.Fatal("typed specification ownership missing")
	}
	if count(`SELECT count(*)FROM record_audit.event_campaigns e JOIN record_audit.events a ON a.id=e.event_id WHERE e.campaign_id=1 AND a.relation='confirmation.outbox'`) == 0 {
		t.Fatal("prepared notices missing campaign audit scope")
	}
	// Questions reject date/price changes between review and submission.
	drift := preview(staff, 1, command(staff, 1, "hold", "reset", 14))
	exec(`UPDATE flights.records SET data=data||'{"vendorPeriodCost":"95.00"}'WHERE kind='assignment'AND id=14`)
	if _, e = svc.Command(ctx, staff, 1, 1, drift); !errors.Is(e, services.ErrConflict) {
		t.Fatal("changed price accepted", e)
	}
	if _, e = db.Exec(`UPDATE confirmation.responses SET actor_label='changed'`); e == nil {
		t.Fatal("response evidence mutable")
	}
	if _, e = db.Exec(`DELETE FROM confirmation.events`); e == nil {
		t.Fatal("reset history deletable")
	}
	exec(`UPDATE portal.memberships SET state='revoked',revision=revision+1 WHERE account_id=$1`, actors[2].ID)
	if _, e = svc.Workspace(ctx, actors[2], 1, confirmation.Query{CompanyID: 2}); !errors.Is(e, services.ErrForbidden) {
		t.Fatal("revoked membership", e)
	}
	// A removed Media row must remain visible for withdrawing its outstanding task.
	// Restore only the fixture's planning selection afterwards for browser acceptance.
	seed, err := beginTrackedTx(ctx, db, nil, staff, "confirmation.test.retained")
	must(err)
	_, err = seed.ExecContext(ctx, `INSERT INTO campaign_media.entries(id,campaign_id,unit_id,source_snapshot_id,source_data,data,updated_by)SELECT source_id,1,1,snapshot_id,data,data||'{"status":0}',$1 FROM legacy.records WHERE source_table='proposal_billboard'AND source_id=1`, staff.ID)
	must(err)
	must(seed.Commit())
	removed := find(workspace(staff, 1, "reconfirm"), 1)
	if removed.Question.Available || removed.CanRespond {
		t.Fatal("removed media remained answerable")
	}
	save(staff, 1, preview(staff, 1, command(staff, 1, "reconfirm", "withdraw", 1)))
	if find(workspace(staff, 1, "reconfirm"), 1).State != "withdrawn" {
		t.Fatal("obsolete task could not be withdrawn")
	}
	seed, err = beginTrackedTx(ctx, db, nil, staff, "confirmation.test.restore")
	must(err)
	_, err = seed.ExecContext(ctx, `UPDATE campaign_media.entries SET data=data||'{"status":1}',revision=revision+1 WHERE id=1`)
	must(err)
	must(seed.Commit())
	// Inject a failure after request publication. Targets, flight flags, notices,
	// receipts and both histories must roll back as one business operation.
	rollback := preview(staff, 1, command(staff, 1, "hold", "reset", 12))
	baseline := find(workspace(staff, 1, "hold"), 12)
	beforeRequests := count(`SELECT count(*)FROM confirmation.requests`)
	beforeOutbox := count(`SELECT count(*)FROM confirmation.outbox WHERE state='prepared'`)
	beforeEvents = count(`SELECT count(*)FROM confirmation.events`)
	exec(`CREATE FUNCTION confirmation.fail_test_event()RETURNS trigger LANGUAGE plpgsql AS $$BEGIN RAISE EXCEPTION 'Injected confirmation history failure';END$$;CREATE TRIGGER confirmation_test_failure BEFORE INSERT ON confirmation.events FOR EACH ROW EXECUTE FUNCTION confirmation.fail_test_event()`)
	if _, e = svc.Command(ctx, staff, 1, 1, rollback); e == nil {
		t.Fatal("injected history failure was ignored")
	}
	exec(`DROP TRIGGER confirmation_test_failure ON confirmation.events;DROP FUNCTION confirmation.fail_test_event()`)
	afterRollback := find(workspace(staff, 1, "hold"), 12)
	if baseline.Proof != afterRollback.Proof || count(`SELECT count(*)FROM confirmation.requests`) != beforeRequests || count(`SELECT count(*)FROM confirmation.outbox WHERE state='prepared'`) != beforeOutbox || count(`SELECT count(*)FROM confirmation.events`) != beforeEvents || count(`SELECT count(*)FROM confirmation.receipts WHERE request_key=$1`, rollback.RequestKey) != 0 {
		t.Fatal("partial reset escaped transaction rollback")
	}
	if os.Getenv("DOA_CONFIRMATIONS_LARGE") == "1" {
		exec(`INSERT INTO flights.records(kind,id,campaign_id,flight_id,data)SELECT 'assignment',100+i,1,1,jsonb_build_object('id',100+i,'billboardId',1,'onHold',0,'vendorPeriodCost','90.00','vendorSpots','1','rowStatus',1)FROM generate_series(1,2500)i`)
		start := time.Now()
		page := workspace(staff, 1, "hold")
		if len(page.Rows) != 50 || !page.HasMore || page.Filtered != 2503 {
			t.Fatal("large page truncated count", len(page.Rows), page.Filtered)
		}
		t.Logf("2503 placement scope: bounded 50-row workspace in %s", time.Since(start))
	}
	t.Log("Verified scoped rounds, per-vendor/respondent reset, exact stale retry behavior, immutable history, partial and concurrent responses, digital/static specifications, source preservation, date/price drift and membership revocation")
}
