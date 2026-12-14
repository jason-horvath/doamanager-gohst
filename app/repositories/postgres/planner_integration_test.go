package postgres

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"gohst/app/integrationconfig"

	"gohst/app/models"
	"gohst/app/planner"
	"gohst/app/recordaudit"
	"gohst/app/services"
	"os"
	"strings"
	"testing"
)

type plannerTestRanker struct{}

func (plannerTestRanker) Configured() bool            { return true }
func (plannerTestRanker) Health(context.Context) bool { return true }
func (plannerTestRanker) Rank(_ context.Context, id int64, c []planner.RankCandidate) (planner.RankResponse, error) {
	r := planner.RankResponse{ProposalID: id, ModelKey: "fixture", ModelVersion: "fixture-trained", Ranked: []planner.Ranked{}}
	for i, b := range c {
		r.Ranked = append(r.Ranked, planner.Ranked{BillboardID: b.BillboardID, AvailabilityID: b.AvailabilityID, Score: float64(len(c) - i), DisplayScore: float64(len(c)-i) / float64(len(c)) * 100, Rank: i + 1, ModelUsed: "fixture-trained"})
	}
	return r, nil
}
func TestSignalPlanner(t *testing.T) {
	dsn := os.Getenv("DOA_PLANNER_TEST_DSN")
	if dsn == "" {
		t.Skip("run scripts/verify_planner.py")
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
		t.Fatal("disposable database required")
	}
	exec := func(q string, args ...any) { t.Helper(); _, e := db.Exec(q, args...); must(e) }
	var a models.StaffProfile
	a.Role = "admin"
	must(db.QueryRow(`SELECT id,auth_version FROM users WHERE email='map@example.invalid'`).Scan(&a.ID, &a.AuthVersion))
	ctx := recordaudit.WithAccount(context.Background(), a)
	var snap int64
	must(db.QueryRow(`SELECT snapshot_id FROM legacy.current_snapshot`).Scan(&snap))
	exec(`INSERT INTO planner.source_snapshots(digest,captured_at,metadata,record_count)VALUES(repeat('e',64),clock_timestamp(),'{}',0);INSERT INTO planner.source_import SELECT true,id FROM planner.source_snapshots ORDER BY id DESC LIMIT 1`)
	exec(`INSERT INTO readmodel.campaigns(snapshot_id,id,name,title,row_status,stage_id,job_stage_id,agency_id,client_id,start_raw,end_raw,start_date,end_date,due_raw,client_due_raw,created_raw,budget,brief)VALUES($1,101,'Signal Planner Fixture','Signal Planner Fixture',1,2,1,2,3,'2027-01-01','2027-01-28','2027-01-01','2027-01-28','','','','10000','{}')`, snap)
	exec(`INSERT INTO campaign.briefs(campaign_id,source_snapshot_id,source_content,content)VALUES(101,$1,'{}','{}')`, snap)
	source := func(table string, id int64, data any) {
		t.Helper()
		raw, e := json.Marshal(data)
		must(e)
		exec(`INSERT INTO legacy.records(snapshot_id,source_table,source_id,data)VALUES($1,$2,$3,$4)`, snap, table, id, string(raw))
	}
	source("proposal", 101, map[string]any{"id": 101, "maxClientProximity": "10", "locationRadius1": "10"})
	exec(`INSERT INTO readmodel.campaign_markets(snapshot_id,id,campaign_id,market_id,sort_order)VALUES($1,101,101,1,1)`, snap)
	for i := int64(1); i <= 55; i++ {
		bid := 10000 + i
		source("billboard", bid, map[string]any{"id": bid, "companyId": 1, "marketId": 1, "typeId": 1, "rowStatus": 1, "status": 1, "unitNumber": "SIGNAL-" + string(rune('A'+i-1)), "locationName": "Planner board", "latitude": 40 + float64(i)*.02, "longitude": -75, "width": "240", "height": "120", "adWidth": "1920", "adHeight": "1080", "impressions": 50000 + i*100, "zip": "00101", "imageId": 30000 + i})
		exec(`INSERT INTO readmodel.inventory(snapshot_id,id,company_id,unit_number,name,market,media_type,status,row_status,latitude,longitude,city,state,postal_code)VALUES($1,$2,1,'SIGNAL-'||$2::bigint::text,'Planner board','Map Market','Digital',1,1,$3,-75,'Fixture','PA','00101')`, snap, bid, 40+float64(i)*.02)
		exec(`INSERT INTO readmodel.inventory_markets(snapshot_id,unit_id,market_id)VALUES($1,$2,1)`, snap, bid)
		exec(`INSERT INTO readmodel.rfp_inventory_rules(snapshot_id,unit_id,type_id,strength,is_digital,saved_rates)VALUES($1,$2,1,'',true,'{}')`, snap, bid)
		exec(`INSERT INTO readmodel.rfp_availability(snapshot_id,id,campaign_id,unit_id,row_status,available,four_week_rate,production,installation,spots,start_raw,end_raw)VALUES($1,$2,101,$3,1,1,$4,0,0,1,'2027-01-01','2027-01-28')`, snap, 50000+i, bid, 100+i)
	}
	for _, v := range []struct {
		id, bid int64
		status  int
		rate    string
	}{{60001, 10001, 1, "101"}, {60002, 10002, 2, "102"}, {60003, 5, 1, "100"}, {60004, 10004, 1, "104"}} {
		source("proposal_billboard", v.id, map[string]any{"id": v.id, "proposalId": 101, "billboardId": v.bid, "status": v.status, "rowStatus": 1, "vendorQuote": v.rate, "production": "0", "install": "0", "spots": 1, "clientRate": "0", "agencyPay": "0"})
		exec(`INSERT INTO readmodel.campaign_media(snapshot_id,id,campaign_id,unit_id,status,row_status)VALUES($1,$2,101,$3,$4,1)`, snap, v.id, v.bid, v.status)
	}
	exec(`INSERT INTO flights.records(kind,id,campaign_id,data,is_deleted)VALUES('assignment',9100,101,'{"billboardId":10004}',false),('assignment',9101,2,'{"billboardId":10001}',false),('assignment',9102,2,'{"billboardId":10001}',false)`)
	exec(`INSERT INTO readmodel.campaign_media(snapshot_id,id,campaign_id,unit_id,status,row_status)VALUES($1,61001,2,10001,1,1)`, snap)
	repo := NewPlanner(db)
	geo := services.NewGeographyService(NewGeography(db))
	svc := services.NewPlannerService(repo, plannerTestRanker{}, geo)
	criteria := planner.Criteria{Engine: "signal", Budget: "1000.00", Periods: "1", Units: 3, Strategy: "balanced", ZIPMode: "prefer", AnchorMode: "auto", BorderMiles: 2}
	request := planner.Request{RequestKey: "planner-fixture-request-0001", Criteria: criteria}
	job, e := svc.Request(ctx, a, 101, request)
	must(e)
	same, e := svc.Request(ctx, a, 101, request)
	must(e)
	if same.ID != job.ID {
		t.Fatal("request replay created another run")
	}
	must(svc.ProcessOne(ctx))
	job, e = svc.Job(ctx, a, 101, job.ID)
	must(e)
	if job.State != "ready" || job.Summary.EligibleCount != 55 || len(job.Summary.Recommended) != 3 {
		t.Fatal(job.State, job.Error, job.Summary)
	}
	cards, e := svc.Cards(ctx, a, 101, job.ID, planner.CardQuery{Page: 1})
	must(e)
	if cards.Total != 55 || len(cards.Items) != 40 || cards.Items[0].PreviousAgency == nil || *cards.Items[0].PreviousAgency != 1 {
		t.Fatal("cards/history", cards.Total, cards.Items[0])
	}
	cards2, e := svc.Cards(ctx, a, 101, job.ID, planner.CardQuery{Page: 2})
	must(e)
	if len(cards2.Items) != 15 {
		t.Fatal("card pagination")
	}
	command := planner.Command{RequestKey: "planner-fixture-invalid-0001", Action: "remove_invalid", Fingerprint: job.Fingerprint, Reason: "Move invalid test selection"}
	receipt, e := svc.Apply(ctx, a, 101, job.ID, command)
	must(e)
	if receipt.Removed != 1 {
		t.Fatal(receipt)
	}
	replay, e := svc.Apply(ctx, a, 101, job.ID, command)
	must(e)
	if !replay.Replayed {
		t.Fatal("command replay")
	}
	request.RequestKey = "planner-fixture-request-0002"
	second, e := svc.Request(ctx, a, 101, request)
	must(e)
	must(svc.ProcessOne(ctx))
	second, e = svc.Job(ctx, a, 101, second.ID)
	must(e)
	if second.State != "ready" {
		t.Fatal(second.Error)
	}
	verifyPlannerReviews(t, db, svc, a, job, second)
	verifyPlannerCoverage(t, db, svc, a, job, second)
	command = planner.Command{RequestKey: "planner-fixture-sync-0001", Action: "synchronize", Fingerprint: second.Fingerprint, BoardIDs: []int64{10001, 10002, 10003}, Reason: "Reviewed exact replacement"}
	receipt, e = svc.Apply(ctx, a, 101, second.ID, command)
	must(e)
	if receipt.Added != 1 || receipt.Restored != 1 || receipt.Removed != 1 {
		t.Fatal("atomic synchronize", receipt)
	}
	var retained bool
	must(db.QueryRow(`SELECT NOT is_deleted FROM flights.records WHERE kind='assignment' AND id=9100`).Scan(&retained))
	if !retained {
		t.Fatal("selection changed issued/flight history")
	}
	sameReceipt, e := svc.Apply(ctx, a, 101, second.ID, command)
	must(e)
	if !sameReceipt.Replayed {
		t.Fatal("sync replay")
	}
	command.RequestKey = "planner-fixture-sync-stale"
	if _, e = svc.Apply(ctx, a, 101, second.ID, command); !errors.Is(e, services.ErrConflict) {
		t.Fatal("stale source accepted", e)
	}
	request.RequestKey = "planner-fixture-request-0003"
	third, e := svc.Request(ctx, a, 101, request)
	must(e)
	must(svc.ProcessOne(ctx))
	third, e = svc.Job(ctx, a, 101, third.ID)
	must(e)
	exec(`UPDATE readmodel.rfp_availability SET four_week_rate=four_week_rate+1 WHERE campaign_id=101 AND unit_id=10003`)
	command = planner.Command{RequestKey: "planner-fixture-quote-stale", Action: "add", Fingerprint: third.Fingerprint, BoardIDs: []int64{10005}, Reason: "Should conflict"}
	if _, e = svc.Apply(ctx, a, 101, third.ID, command); !errors.Is(e, services.ErrConflict) {
		t.Fatal("changed quote accepted", e)
	}
	request.RequestKey = "planner-fixture-request-cancel"
	queued, e := svc.Request(ctx, a, 101, request)
	must(e)
	must(svc.Cancel(ctx, a, 101, queued.ID, false))
	queued, e = svc.Job(ctx, a, 101, queued.ID)
	must(e)
	if queued.State != "cancelled" {
		t.Fatal("cancel")
	}
	retry, e := svc.Request(ctx, a, 101, planner.Request{RequestKey: "planner-fixture-retry-0001", RetryOf: queued.ID})
	must(e)
	if retry.Fingerprint != queued.Fingerprint || retry.RetryOf != queued.ID {
		t.Fatal("retry changed snapshot")
	}
	must(svc.ProcessOne(ctx))
	if _, e = svc.Job(ctx, models.StaffProfile{ID: a.ID, Role: "vendor"}, 101, job.ID); !errors.Is(e, services.ErrForbidden) {
		t.Fatal("vendor access")
	}
	if _, e = svc.Job(ctx, a, 1, job.ID); !errors.Is(e, services.ErrNotFound) {
		t.Fatal("cross-campaign run", e)
	}
	t.Log("Verified frozen requests, scoring, exact constraint selection, paged cards, distinct won history, atomic synchronize, invalid selection handling, stale quotes, replay, cancel, retry and retained flight records")
	verifyPlannerEngines(t, db, a)
	verifyPlannerNearby(t, db, a)
	verifyPlannerDiscovery(t, db, a)
	verifyPlannerExplorer(t, db, a)
	verifyPurchaseHistory(t, db, a)
	// Leave real-service browser runs to the disposable server; no main fixture writes.
}
func TestIntegrationSettings(t *testing.T) {
	dsn := os.Getenv("DOA_PLANNER_TEST_DSN")
	if dsn == "" {
		t.Skip("run scripts/verify_planner.py")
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
		t.Fatal("disposable database required")
	}
	a := models.StaffProfile{Role: "admin"}
	must(db.QueryRow(`SELECT id,auth_version FROM users WHERE email='map@example.invalid'`).Scan(&a.ID, &a.AuthVersion))
	ctx := recordaudit.WithAccount(context.Background(), a)
	vault, e := integrationconfig.LoadVault(base64.StdEncoding.EncodeToString(make([]byte, 32)), "", false)
	must(e)
	repo := NewIntegrationSettings(db)
	svc := services.NewIntegrationSettingsService(repo, vault, map[string]string{}, true)
	page, e := svc.Page(ctx, a)
	must(e)
	secret := "test-key-that-must-not-appear-in-api-or-audit"
	cmd := integrationconfig.Command{RequestKey: "settings-fixture-create-0001", Revision: page.Revision, Values: map[string]string{"signal_url": "http://127.0.0.1:8091", "signal_model": "board-ranker-v1"}, Secrets: map[string]string{"gemini_api_key": secret}}
	saved, e := svc.Save(ctx, a, cmd)
	must(e)
	if saved.Revision != 1 {
		t.Fatal(saved)
	}
	again, e := svc.Save(ctx, a, cmd)
	must(e)
	if !again.Replayed {
		t.Fatal("settings replay")
	}
	page, e = svc.Page(ctx, a)
	must(e)
	raw, _ := json.Marshal(page)
	if strings.Contains(string(raw), secret) {
		t.Fatal("secret leaked to browser DTO")
	}
	key, e := svc.Value(ctx, "gemini_api_key")
	must(e)
	if key != secret {
		t.Fatal("server-side decryption")
	}
	var leaks int
	must(db.QueryRow(`SELECT count(*)FROM record_audit.events WHERE before_state::text LIKE $1 OR after_state::text LIKE $1`, "%"+secret+"%").Scan(&leaks))
	if leaks != 0 {
		t.Fatal("secret in history")
	}
	var cipher []byte
	must(db.QueryRow(`SELECT secret_cipher FROM integration_settings.settings WHERE id`).Scan(&cipher))
	if strings.Contains(string(cipher), secret) {
		t.Fatal("plaintext credential in database")
	}
	cmd.RequestKey = "settings-fixture-stale-0001"
	if _, e = svc.Save(ctx, a, cmd); !errors.Is(e, services.ErrConflict) {
		t.Fatal("stale setting accepted", e)
	}
	cmd.Revision = 1
	cmd.RequestKey = "settings-fixture-blank-0001"
	cmd.Secrets = map[string]string{"gemini_api_key": ""}
	saved, e = svc.Save(ctx, a, cmd)
	must(e)
	if saved.Revision != 1 {
		t.Fatal("blank secret invented a change")
	}
	key, e = svc.Value(ctx, "gemini_api_key")
	must(e)
	if key != secret {
		t.Fatal("blank erased key")
	}
	override := services.NewIntegrationSettingsService(repo, vault, map[string]string{"DOA_SIGNAL_URL": "http://127.0.0.1:9999"}, false)
	value, e := override.Value(ctx, "signal_url")
	must(e)
	if value != "http://127.0.0.1:9999" {
		t.Fatal("override precedence")
	}
	cmd.RequestKey = "settings-fixture-clear-0001"
	cmd.Clear = []string{"gemini_api_key"}
	saved, e = svc.Save(ctx, a, cmd)
	must(e)
	key, e = svc.Value(ctx, "gemini_api_key")
	must(e)
	if key != "" || saved.Revision != 2 {
		t.Fatal("explicit clear")
	}
	if _, e = svc.Page(ctx, models.StaffProfile{ID: a.ID, Role: "vendor"}); !errors.Is(e, services.ErrForbidden) {
		t.Fatal("vendor settings access")
	}
}
