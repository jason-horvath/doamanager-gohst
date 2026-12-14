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
	"os"
	"strings"
	"testing"
	"time"
)

func verifyPlannerDiscovery(t *testing.T, db *sql.DB, a models.StaffProfile) {
	t.Helper()
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	exec := func(q string, args ...any) { t.Helper(); _, e := db.Exec(q, args...); must(e) }
	ctx := recordaudit.WithAccount(context.Background(), a)
	var flagJSON []byte
	must(db.QueryRow(`SELECT rfp.quote_forced_flags('[{"unit_id":1,"forced_production":true},{"unit_id":2,"forced_production":false},{"unit_id":3},{"ignored":4}]')`).Scan(&flagJSON))
	var flags map[string]bool
	must(json.Unmarshal(flagJSON, &flags))
	if len(flags) != 3 || !flags["1"] || flags["2"] || flags["3"] {
		t.Fatal("Native quote flag projection", flags)
	}
	if e := db.QueryRow(`SELECT rfp.quote_forced_flags('[{"unit_id":1},{"unit_id":1}]')`).Scan(&flagJSON); e == nil || !strings.Contains(e.Error(), "Duplicate billboard") {
		t.Fatal("Duplicate native flag evidence accepted", e)
	}
	var equivalent bool
	must(db.QueryRow(`WITH d AS MATERIALIZED(SELECT jsonb_agg(jsonb_build_object('unit_id',i,'forced_production',i%2=0)) body FROM generate_series(1,1000)i),f AS MATERIALIZED(SELECT rfp.quote_forced_flags(body) flags FROM d) SELECT bool_and(coalesce((SELECT x->>'forced_production' FROM jsonb_array_elements(d.body)x WHERE(x->>'unit_id')::bigint=i),'false')=coalesce(f.flags->>i::text,'false')) FROM d CROSS JOIN f CROSS JOIN generate_series(1,1000)i`).Scan(&equivalent))
	if !equivalent {
		t.Fatal("Native quote flag projection changed original semantics")
	}

	var snap int64
	must(db.QueryRow(`SELECT snapshot_id FROM legacy.current_snapshot`).Scan(&snap))
	source := func(table string, id int64, data any) {
		raw, e := json.Marshal(data)
		must(e)
		exec(`INSERT INTO legacy.records(snapshot_id,source_table,source_id,data)VALUES($1,$2,$3,$4)`, snap, table, id, string(raw))
	}
	exec(`INSERT INTO readmodel.campaigns(snapshot_id,id,name,title,row_status,stage_id,job_stage_id,agency_id,client_id,start_raw,end_raw,start_date,end_date,due_raw,client_due_raw,created_raw,budget,brief)VALUES($1,102,'Discovery Fixture','Discovery Fixture',1,2,1,2,3,'2027-01-01','2027-01-28','2027-01-01','2027-01-28','','','','10000','{}')`, snap)
	exec(`INSERT INTO campaign.briefs(campaign_id,source_snapshot_id,source_content,content)VALUES(102,$1,'{}','{}')`, snap)
	source("proposal", 102, map[string]any{"id": 102, "locationRadius1": 10})
	source("lu_market", 777, map[string]any{"id": 777, "dmaShort": "Discovery Market", "latitude": 40.05, "longitude": -75})
	exec(`WITH m AS(INSERT INTO readmodel.markets(snapshot_id,id,name,short_name)VALUES($1,777,'Discovery Market','Discovery Market')RETURNING id),cm AS(INSERT INTO readmodel.campaign_markets(snapshot_id,id,campaign_id,market_id,sort_order)VALUES($1,102,102,777,1)RETURNING id)INSERT INTO readmodel.rfp_ad_types(snapshot_id,source_row,campaign_id,type_id)VALUES($1,102,102,1)`, snap)
	exec(`INSERT INTO crm.companies(id,name,type_id,email,phone,business_status,legacy_row_status,is_deleted)VALUES(2399,'National Media Alias',3,'','',1,1,false),(903,'Outfront / Discovery Region',3,'','',1,1,false),(904,'Deleted Discovery Vendor',3,'','',1,0,true),(905,'Whole RFP Declined Vendor',3,'','',1,1,false)`)
	for i := int64(0); i <= 65; i++ {
		bid := 81000 + i
		vendor := int64(1)
		if i == 10 {
			vendor = 2399
		}
		if i == 11 {
			vendor = 903
		}
		if i == 17 {
			vendor = 904
		}
		row, status := 1, 1
		if i == 18 {
			row = 0
		}
		if i == 19 {
			status = 0
		}
		var lat any = 40.05 + float64(i)*.0001
		var lon any = -75
		if i == 8 {
			lat = nil
			lon = nil
		}
		market := int64(777)
		if i == 14 {
			market = 999
		}
		format := 1
		if i == 13 {
			format = 99
		}
		source("billboard", bid, map[string]any{"id": bid, "companyId": vendor, "marketId": market, "typeId": format, "status": status, "rowStatus": row, "unitNumber": fmt.Sprintf("DISC-%d", bid), "locationName": "Discovery inventory", "latitude": lat, "longitude": lon, "imageId": 30001, "tab18Plus": 20000 + i, "privateKey": "must-never-be-returned"})
		exec(`WITH b AS(INSERT INTO readmodel.inventory(snapshot_id,id,company_id,unit_number,name,market,media_type,status,row_status,latitude,longitude,city,state,postal_code)VALUES($1,$2,$3,'DISC-'||$2::bigint::text,'Discovery inventory','Discovery Market','Digital',$4,$5,$6,$7,'Discovery','PA','00101')RETURNING id),m AS(INSERT INTO readmodel.inventory_markets(snapshot_id,unit_id,market_id)VALUES($1,$2,$8)RETURNING unit_id)INSERT INTO readmodel.rfp_inventory_rules(snapshot_id,unit_id,type_id,strength,is_digital,saved_rates)VALUES($1,$2,$9,'',true,'{}')`, snap, bid, vendor, status, row, lat, lon, market, format)
	}
	quote := func(aid, bid int64, available, hidden int, rate, note, start, end string) {
		source("availability", aid, map[string]any{"id": aid, "proposalId": 102, "billboardId": bid, "available": available, "hidden": hidden, "askingPrice": rate, "rowStatus": 1, "notes": note, "startDate": start, "endDate": end})
		exec(`INSERT INTO readmodel.rfp_availability(snapshot_id,id,campaign_id,unit_id,row_status,available,four_week_rate,production,installation,spots,start_raw,end_raw,notes)VALUES($1,$2,102,$3,1,$4,$5,0,0,1,$6,$7,$8)`, snap, aid, bid, available, rate, start, end, note)
	}
	for i := int64(0); i <= 16; i++ {
		if i == 9 {
			continue
		}
		available, hidden := 1, 0
		rate, note, start, end := "100", "", "2027-01-01", "2027-01-28"
		switch i {
		case 2:
			hidden = 1
		case 3:
			note = "ai_generated"
		case 4, 15:
			available = 2
		case 5:
			rate = "0"
		case 6:
			start = "2027-02-01"
			end = "2027-02-28"
		case 7:
			available = 0
		}
		quote(800000+i, 81000+i, available, hidden, rate, note, start, end)
	}
	quote(900016, 81016, 2, 0, "0", "latest legacy decline", "", "")
	exec(`INSERT INTO rfp.requests(campaign_id,company_id,source_snapshot_id,state,native,created_by)VALUES(102,905,$1,'declined',true,$2)`, snap, a.ID)
	for i := int64(70); i <= 71; i++ {
		bid := 81000 + i
		source("billboard", bid, map[string]any{"id": bid, "companyId": 905, "marketId": 777, "typeId": 1, "status": 1, "rowStatus": 1, "unitNumber": fmt.Sprintf("DISC-%d", bid), "latitude": 40.052, "longitude": -75})
		exec(`WITH b AS(INSERT INTO readmodel.inventory(snapshot_id,id,company_id,unit_number,name,market,media_type,status,row_status,latitude,longitude,city,state,postal_code)VALUES($1,$2,905,'DISC-'||$2::bigint::text,'Whole request decline','Discovery Market','Static',1,1,40.052,-75,'Discovery','PA','00101')RETURNING id),m AS(INSERT INTO readmodel.inventory_markets(snapshot_id,unit_id,market_id)VALUES($1,$2,777)RETURNING unit_id)INSERT INTO readmodel.rfp_inventory_rules(snapshot_id,unit_id,type_id,strength,is_digital,saved_rates)VALUES($1,$2,1,'',false,'{}')`, snap, bid)
		if i == 71 {
			quote(900071, bid, 1, 0, "100", "historical available board quote", "", "")
		}
	}

	exec(`INSERT INTO readmodel.campaign_blacklist(snapshot_id,id,campaign_id,unit_id)VALUES($1,102,102,81012)`, snap)
	for _, bid := range []int64{81009, 81010, 81018} {
		eid := bid + 200000
		source("proposal_billboard", eid, map[string]any{"id": eid, "proposalId": 102, "billboardId": bid, "status": 2, "rowStatus": 1})
		exec(`INSERT INTO readmodel.campaign_media(snapshot_id,id,campaign_id,unit_id,status,row_status)VALUES($1,$2,102,$3,2,1)`, snap, eid, bid)
	}
	var contact, requestID int64
	must(db.QueryRow(`INSERT INTO crm.contacts(company_id,source_company_id,first_name,last_name,title,email,office_phone,mobile_phone,home_phone,fax_phone,business_status,legacy_row_status,is_deleted)VALUES(1,1,'Discovery','Vendor','','discovery@example.invalid','','','','',1,1,false)RETURNING id`).Scan(&contact))
	must(db.QueryRow(`INSERT INTO rfp.requests(campaign_id,company_id,source_snapshot_id,state,native,created_by)VALUES(102,1,$1,'submitted',true,$2)RETURNING id`, snap, a.ID).Scan(&requestID))
	native := func(revision int, available int) {
		var id int64
		lines := `[]`
		if revision == 1 {
			lines = `[{"unit_id":81015,"forced_production":true}]`
		}
		must(db.QueryRow(`INSERT INTO rfp.submissions(request_id,request_revision,actor_id,contact_id,outcome,note,decline_reason,lines,source_snapshot_id)VALUES($1,$2,$3,$4,'submitted','','',$6,$5)RETURNING id`, requestID, revision, a.ID, contact, snap, lines).Scan(&id))
		rateType, rate, spots := 1, 100, 1
		if available == 2 {
			rateType, rate, spots = 0, 0, 0
		}
		exec(`INSERT INTO rfp.submission_lines(submission_id,source_snapshot_id,unit_id,available,rate_type,entered_rate,four_week_rate,production,installation,spots,notes)VALUES($1,$2,81015,$3,$4,$5,$5,0,0,$6,'vendor note')`, id, snap, available, rateType, rate, spots)
	}
	native(1, 1)
	repo := NewPlanner(db)
	svc := services.NewPlannerService(repo, plannerTestRanker{}, services.NewGeographyService(NewGeography(db)))
	job, e := svc.Request(ctx, a, 102, planner.Request{RequestKey: "discovery-fixture-main-run", Criteria: planner.Criteria{Engine: "solver", Budget: "10000", Periods: "1", Units: 3, Strategy: "balanced", ZIPMode: "legacy", AnchorMode: "markets"}})
	must(e)
	must(svc.ProcessOne(ctx))
	job, e = svc.Job(ctx, a, 102, job.ID)
	must(e)
	if job.State != "ready" {
		t.Fatal(job.Error)
	}
	cards, e := svc.Cards(ctx, a, 102, job.ID, planner.CardQuery{})
	must(e)
	for _, b := range cards.Items {
		if b.Board.ID == 81015 && !b.Quote.ForcedProduction {
			t.Fatal("Forced-production flag lost in shared quote reader", b)
		}
		if b.Board.ID == 81002 || b.Board.ID == 81003 || b.Board.ID == 81010 || b.Board.ID == 81071 || b.ReferenceBrand != "" {
			t.Fatal("Hidden/draft/reference entered candidate capture", b)
		}
	}
	counts := func() string {
		var v string
		must(db.QueryRow(`SELECT jsonb_build_array((SELECT count(*) FROM campaign_media.entries),(SELECT count(*) FROM planner.reviews),(SELECT count(*) FROM planner.provider_calls),(SELECT count(*) FROM rfp.submission_lines),(SELECT count(*) FROM record_audit.events))::text`).Scan(&v))
		return v
	}
	before := counts()
	q := planner.DiscoveryQuery{Anchor: -1, RadiusMiles: 5}
	d, e := svc.Discovery(ctx, a, 102, job.ID, q)
	must(e)
	if len(d.Items) != 40 || d.ScopeTotal < 60 || d.ReferenceTotal != 2 {
		t.Fatalf("Discovery total/reference %d/%d rows=%d", d.ScopeTotal, d.ReferenceTotal, len(d.Items))
	}
	scopeCounts := 0
	for _, v := range d.StatusCounts {
		scopeCounts += v.Count
	}
	if scopeCounts != d.ScopeTotal {
		t.Fatal("Scope counts do not reconcile")
	}
	check := func(bid int64, want string) planner.DiscoveryRow {
		t.Helper()
		query := q
		query.Query = fmt.Sprintf("DISC-%d", bid)
		v, e := svc.Discovery(ctx, a, 102, job.ID, query)
		must(e)
		if len(v.Items) != 1 || v.Items[0].Board.ID != bid || v.Items[0].Status != want {
			t.Fatalf("Board %d want %s: %+v", bid, want, v.Items)
		}
		return v.Items[0]
	}
	for _, v := range []struct {
		id     int64
		status string
	}{{81002, "hidden"}, {81003, "generated"}, {81004, "declined"}, {81005, "invalid_price"}, {81006, "dates"}, {81007, "unanswered"}, {81008, "available"}, {81009, "missing"}, {81010, "available"}, {81015, "available"}, {81016, "declined"}, {81070, "vendor_declined"}, {81071, "vendor_declined"}} {
		check(v.id, v.status)
	}
	if !check(81012, "available").Blacklisted || check(81013, "available").FormatMatch || check(81014, "available").MarketMatch {
		t.Fatal("Basic scope/exclusion flags lost")
	}
	if v := check(81071, "vendor_declined"); v.ResponseStatus != "available" || v.Quote == nil || v.Quote.Rate != "100" {
		t.Fatal("Vendor-wide decline lost preserved board quote", v)
	}
	if check(81015, "available").Quote.Origin != "submission" {
		t.Fatal("Native precedence lost")
	}
	if check(81008, "available").DistanceMiles != nil {
		t.Fatal("Coordinates fabricated")
	}
	q.Page = 2
	q.Fingerprint = d.Fingerprint
	page, e := svc.Discovery(ctx, a, 102, job.ID, q)
	must(e)
	if page.Fingerprint != d.Fingerprint || page.Total != d.Total {
		t.Fatal("Unstable pagination")
	}
	seen := map[int64]bool{}
	for _, v := range d.Items {
		seen[v.Board.ID] = true
	}
	for _, v := range page.Items {
		if seen[v.Board.ID] {
			t.Fatal("Duplicated discovery page")
		}
	}
	q.Page = 1
	q.Fingerprint = ""
	q.Status = "declined"
	filtered, e := svc.Discovery(ctx, a, 102, job.ID, q)
	must(e)
	if filtered.ScopeTotal != d.ScopeTotal || filtered.Fingerprint != d.Fingerprint {
		t.Fatal("Detail filters changed complete scope")
	}
	q.Status = "all"
	raw, _ := json.Marshal(d)
	if strings.Contains(string(raw), "must-never-be-returned") || strings.Contains(string(raw), "privateKey") || strings.Contains(string(raw), "features") {
		t.Fatal("Raw/private data leaked")
	}
	for _, bid := range []int64{81010, 81009} {
		_, e = svc.DiscoveryNearby(ctx, a, 102, job.ID, planner.DiscoveryQuery{Anchor: -1, RadiusMiles: 5, Fingerprint: d.Fingerprint}, planner.NearbyQuery{BoardID: bid, RadiusMiles: 1, Limit: 10})
		must(e)
	}
	if _, e = svc.DiscoveryNearby(ctx, a, 102, job.ID, planner.DiscoveryQuery{Anchor: -1, RadiusMiles: 5, Fingerprint: d.Fingerprint}, planner.NearbyQuery{BoardID: 73000, RadiusMiles: 1, Limit: 10}); !errors.Is(e, services.ErrNotFound) {
		t.Fatal("Arbitrary discovery-nearby origin", e)
	}
	if _, e = svc.Discovery(ctx, a, 101, job.ID, q); !errors.Is(e, services.ErrNotFound) {
		t.Fatal("Cross-campaign", e)
	}
	if _, e = svc.Discovery(ctx, models.StaffProfile{ID: a.ID, Role: "vendor"}, 102, job.ID, q); !errors.Is(e, services.ErrForbidden) {
		t.Fatal("Vendor", e)
	}
	for _, v := range []float64{math.NaN(), math.Inf(1), 0, 151} {
		bad := q
		bad.RadiusMiles = v
		if _, e = svc.Discovery(ctx, a, 102, job.ID, bad); !errors.Is(e, services.ErrInvalidFilter) {
			t.Fatal("Unbounded radius", v, e)
		}
	}
	if counts() != before {
		t.Fatal("Read-only discovery changed business/audit/provider records")
	}
	// A newer native decline overrides imported Yes rows and invalidates old pages/Apply.
	native(2, 2)
	q.Fingerprint = d.Fingerprint
	if _, e = svc.Discovery(ctx, a, 102, job.ID, q); !errors.Is(e, services.ErrConflict) {
		t.Fatal("Changed current projection accepted old fingerprint", e)
	}
	q.Fingerprint = ""
	changed := check(81015, "declined")
	if !changed.CapturedQuoteChanged || !changed.CapturedEligible {
		t.Fatal("Frozen/current quote distinction", changed)
	}
	_, e = svc.Apply(ctx, a, 102, job.ID, planner.Command{RequestKey: "discovery-fixture-reject-changed-quote", Action: "synchronize", Fingerprint: job.Fingerprint, BoardIDs: []int64{81000}, Reason: "Reject a stale discovery plan"})
	if !errors.Is(e, services.ErrConflict) {
		t.Fatal("Changed quote accepted", e)
	}
	// Explicit scope limit is checked before detail/photo materialization; no silent truncation.
	started := time.Now()
	exec(`WITH b AS(INSERT INTO readmodel.inventory(snapshot_id,id,company_id,unit_number,name,market,media_type,status,row_status,latitude,longitude,city,state,postal_code)SELECT $1,9000000+i,1,'LIMIT-'||i,'Scope guard fixture','Discovery Market','Digital',1,1,40.05,-75,'Fixture','PA','00101' FROM generate_series(1,20001)i RETURNING id)INSERT INTO readmodel.inventory_markets(snapshot_id,unit_id,market_id)SELECT $1,id,777 FROM b`, snap)
	guardStart := time.Now()
	_, limitErr := svc.Discovery(ctx, a, 102, job.ID, q)
	guardDuration := time.Since(guardStart)
	if os.Getenv("DOA_PLANNER_EXPLAIN") == "1" {
		var plan []byte
		tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
		must(err)
		_, err = tx.ExecContext(ctx, `SET LOCAL jit=off; SET LOCAL statement_timeout='25s'`)
		must(err)
		err = tx.QueryRowContext(ctx, `EXPLAIN(ANALYZE,BUFFERS,FORMAT JSON) `+mediaQuotesCTE+plannerDiscoveryPool+` SELECT id FROM pool ORDER BY id`, 102, snap, `[{"latitude":40.05,"longitude":-75}]`, 5*1609.344, 0, 0, "{81000,81001,81015}").Scan(&plan)
		must(err)
		must(tx.Rollback())
		must(os.MkdirAll("../../../tmp/planner-discovery-qa", 0700))
		must(os.WriteFile("../../../tmp/planner-discovery-qa/scope-guard-plan-private.json", plan, 0600))
	}
	exec(`WITH m AS(DELETE FROM readmodel.inventory_markets WHERE snapshot_id=$1 AND unit_id>9000000 RETURNING unit_id)DELETE FROM readmodel.inventory WHERE snapshot_id=$1 AND id>9000000`, snap)
	var validation *services.ValidationError
	if !errors.As(limitErr, &validation) || !strings.Contains(validation.Fields["_form"], "20,000") {
		t.Fatal("Scope limit silently truncated", limitErr)
	}
	t.Logf("20,001-board scope guard query: %s; including fixture setup/cleanup: %s", guardDuration, time.Since(started))
	// Dateline and overlapping anchors use a deduplicated spatial set.
	var payload []byte
	must(db.QueryRow(`SELECT payload FROM planner.runs WHERE id=$1`, job.ID).Scan(&payload))
	var frozen planner.Snapshot
	must(json.Unmarshal(payload, &frozen))
	frozen.Anchors = []planner.Anchor{{ID: 1, Name: "Dateline", Latitude: 10, Longitude: 179.99, Kind: "location"}, {ID: 2, Name: "Same point", Latitude: 10, Longitude: 179.99, Kind: "location"}}
	clone := func(key string, s planner.Snapshot) planner.Run {
		s.Fingerprint = ""
		s.Fingerprint = planner.Hash(s)
		body, _ := json.Marshal(s)
		criteria, _ := json.Marshal(s.Criteria)
		var id int64
		must(db.QueryRow(`INSERT INTO planner.runs(campaign_id,actor_id,auth_version,request_key,request_hash,criteria,payload,fingerprint)VALUES(102,$1,$2,$3,repeat('d',64),$4,$5,$6)RETURNING id`, a.ID, a.AuthVersion, key, string(criteria), string(body), s.Fingerprint).Scan(&id))
		workErr := svc.ProcessOne(ctx)
		if s.QuotePolicyVersion > 0 {
			must(workErr)
		}
		v, e := svc.Job(ctx, a, 102, id)
		must(e)
		return v
	}
	geo := clone("discovery-fixture-dateline-run", frozen)
	if geo.State != "ready" {
		t.Fatal(geo.Error)
	}
	cross, e := svc.Discovery(ctx, a, 102, geo.ID, planner.DiscoveryQuery{Anchor: -1, RadiusMiles: 2, Query: "NEARBY-7200"})
	must(e)
	if len(cross.Items) != 2 || cross.Items[0].Board.ID == cross.Items[1].Board.ID {
		t.Fatal("Dateline/overlap set", cross.Items)
	}
	frozen.QuotePolicyVersion = 0
	old := clone("discovery-fixture-old-policy-run", frozen)
	if old.State != "failed" || !strings.Contains(old.Error, "fresh") {
		t.Fatal("Old capture bypassed quote flags", old)
	}
	if _, e = svc.Request(ctx, a, 102, planner.Request{RequestKey: "discovery-fixture-reject-old-policy-retry", RetryOf: old.ID}); e == nil {
		t.Fatal("Old immutable input could be retried without fresh quote flags")
	}

	must(svc.Cancel(ctx, a, 102, job.ID, true))
	if _, e = svc.Discovery(ctx, a, 102, job.ID, q); e != nil {
		t.Fatal("Archived current discovery rejected", e)
	}
	t.Log("Verified complete discovery statuses/native precedence, hidden/generated/Big3 planning exclusion, source scope flags, consistent pages, changed quote/Apply guard, scoped nearby, dateline deduplication, 20k scope guard, actor/archive access and no mutations")
}
