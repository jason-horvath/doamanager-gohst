package postgres

import (
	"context"
	"database/sql"
	"errors"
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

func TestCampaignFormats(t *testing.T) {
	dsn := os.Getenv("DOA_FORMATS_TEST_DSN")
	if dsn == "" {
		t.Skip("run scripts/verify_campaign_formats.py")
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
	exec := func(q string, v ...any) { t.Helper(); _, e := db.Exec(q, v...); must(e) }
	exec(`INSERT INTO roles(name)VALUES('admin')ON CONFLICT DO NOTHING`)
	a := models.StaffProfile{Role: "admin"}
	must(db.QueryRow(`INSERT INTO users(firstname,lastname,email,password_hash,role_id)VALUES('Format','Tester','formats@example.invalid','unused',(SELECT id FROM roles WHERE name='admin'))RETURNING id,auth_version`).Scan(&a.ID, &a.AuthVersion))
	ctx := recordaudit.WithAccount(context.Background(), a)
	repo := NewCampaigns(db)
	svc := services.NewCampaignService(repo)
	var snap int64
	must(db.QueryRow(`INSERT INTO legacy.snapshots(digest,source,captured_at,metadata)VALUES(repeat('f',64),'doa_manager',clock_timestamp(),'{"version":5}')RETURNING id`).Scan(&snap))
	exec(`INSERT INTO legacy.current_snapshot VALUES(true,$1)`, snap)
	exec(`INSERT INTO crm.companies(id,legacy_id,name,type_id,email,phone,business_status,legacy_row_status,is_deleted)VALUES(1,1,'Format vendor',3,'','',1,1,false)`)
	exec(`INSERT INTO legacy.records(snapshot_id,source_table,source_id,data)VALUES($1,'proposal',1,'{}'),($1,'company',1,'{"discountAgency":0}'),($1,'lu_advertisingtype',1,'{"content":"Digital bulletin","isDigital":1,"rowStatus":1}'),($1,'lu_advertisingtype',2,'{"content":"Static bulletin","isDigital":0,"rowStatus":1}'),($1,'lu_advertisingtype',9,'{"content":"Retired format","rowStatus":0}')`, snap)
	exec(`INSERT INTO readmodel.campaigns(snapshot_id,id,name,title,row_status,stage_id,start_raw,end_raw,due_raw,client_due_raw,created_raw,budget,brief)VALUES($1,1,'Format campaign','Format campaign',1,1,'','','','','','','{}')`, snap)
	exec(`INSERT INTO campaign.briefs(campaign_id,source_snapshot_id,source_content,content)VALUES(1,$1,'{}','{}')`, snap)
	exec(`INSERT INTO readmodel.rfp_campaign_rules VALUES($1,1,'',ARRAY[1]::bigint[],false)`, snap)
	exec(`INSERT INTO readmodel.rfp_ad_types VALUES($1,1,1,1),($1,2,1,1),($1,3,1,9),($1,4,1,99)`, snap)
	exec(`INSERT INTO readmodel.inventory(snapshot_id,id,company_id,unit_number,status,row_status)SELECT $1,i,1,'FMT-'||i,1,1 FROM generate_series(1,4)i`, snap)
	exec(`INSERT INTO readmodel.rfp_inventory_rules SELECT $1,i,1,CASE WHEN i<=2 THEN 1 ELSE 2 END,1,0,'',i<=2,'{}'::jsonb FROM generate_series(1,4)i`, snap)
	exec(`INSERT INTO readmodel.campaign_media(snapshot_id,id,campaign_id,unit_id,status,row_status)VALUES($1,1,1,1,1,1)`, snap)
	exec(`INSERT INTO rfp.requests(campaign_id,company_id,source_snapshot_id,state,native)VALUES(1,1,$1,'working',true)`, snap)
	exec(`INSERT INTO rfp.draft_lines(request_id,unit_id,data,source_snapshot_id)SELECT id,1,'{"available":1}',source_snapshot_id FROM rfp.requests WHERE campaign_id=1`)
	exec(`INSERT INTO crm.contacts(id,company_id,source_company_id,first_name,last_name,title,email,office_phone,mobile_phone,home_phone,fax_phone,business_status,legacy_row_status,is_deleted)VALUES(10,1,1,'Custom','Recipient','','custom@example.invalid','','','','',1,1,false)`)
	exec(`INSERT INTO rfp.campaign_contacts(campaign_id,contact_id,availability,production,contracts,pop)VALUES(1,10,true,false,true,false)`)
	exec(`INSERT INTO rfp.request_recipients(request_id,company_id,contact_id,email,name)SELECT id,1,10,'custom@example.invalid','Custom Recipient' FROM rfp.requests WHERE campaign_id=1`)
	if _, e := svc.Formats(ctx, a, 999); !errors.Is(e, services.ErrNotFound) {
		t.Fatal("missing proposal", e)
	}
	read := func() models.CampaignFormats { t.Helper(); v, e := svc.Formats(ctx, a, 1); must(e); return v }
	preview := func(d models.CampaignFormats, ids []int64) (models.CampaignFormatCommand, models.CampaignFormats) {
		t.Helper()
		c := models.CampaignFormatCommand{Action: "preview", Revision: d.Revision, Proof: d.Proof, IDs: ids, Reason: "Review media preferences"}
		v, e := svc.ChangeFormats(ctx, a, 1, c)
		must(e)
		if v.PreviewToken == "" {
			t.Fatal("missing review token")
		}
		c.Action = "save"
		c.PreviewToken = v.PreviewToken
		return c, v
	}
	start := time.Now()
	initial := read()
	t.Logf("format read %s", time.Since(start))
	if initial.Revision != 0 || !initial.Editable || !slices.Equal(initial.IDs, []int64{1, 9, 99}) || initial.Impact.Boards != 2 {
		t.Fatal("source preservation", initial)
	}
	c, p := preview(initial, []int64{2})
	if p.Impact.Added != 2 || p.Impact.Removed != 2 || p.Impact.DraftAnswers != 1 || p.Impact.AffectedRequests != 1 || p.Impact.OutsideSelected != 1 {
		t.Fatal("independent expected impact", p.Impact)
	}
	var n int
	must(db.QueryRow(`SELECT count(*)FROM campaign.format_preferences`).Scan(&n))
	if n != 0 {
		t.Fatal("preview wrote preferences")
	}
	bad := c
	bad.PreviewToken = ""
	if _, e = svc.ChangeFormats(ctx, a, 1, bad); e == nil {
		t.Fatal("save without review")
	}
	saved, e := svc.ChangeFormats(ctx, a, 1, c)
	must(e)
	if !saved.Saved || !saved.Changed || saved.Revision != 1 || saved.Impact.Boards != 2 || !slices.Equal(saved.IDs, []int64{2}) || saved.HistoryTotal != 1 || saved.History[0].ActorID != a.ID {
		t.Fatal("saved state/history", saved)
	}
	must(db.QueryRow(`SELECT count(*)FROM rfp.eligible_units($1,1,NULL,true) e WHERE e.unit_id IN(3,4)`, snap).Scan(&n))
	if n != 2 {
		t.Fatal("downstream eligibility not current", n)
	}
	tx, e := db.Begin()
	must(e)
	_, brief, _, e := campaignRFPState(ctx, tx, 1)
	must(e)
	must(tx.Rollback())
	if brief.Formats != "Static bulletin" {
		t.Fatal("RFP display stale", brief.Formats)
	}
	must(db.QueryRow(coverageCTE+`SELECT coalesce(sum(boards),0) FROM summary`+coverageVendorWhere, coverageArgs(1, models.RFPCoverageFilter{State: "all"})...).Scan(&n))
	if n != 2 {
		t.Fatal("coverage ignored current requested formats", n)
	}

	if _, e = svc.ChangeFormats(ctx, a, 1, c); !errors.Is(e, services.ErrConflict) {
		t.Fatal("stale revision", e)
	}
	c, _ = preview(read(), []int64{2, 2})
	noop, e := svc.ChangeFormats(ctx, a, 1, c)
	must(e)
	if noop.Changed || noop.Revision != 1 || noop.HistoryTotal != 1 {
		t.Fatal("no-op manufactured history")
	}
	var broadened models.CampaignFormats
	c, broadened = preview(read(), []int64{})
	if broadened.Impact.AffectedRequests != 1 {
		t.Fatal("broader scope request impact", broadened.Impact)
	}
	all, e := svc.ChangeFormats(ctx, a, 1, c)
	must(e)
	if all.Impact.Boards != 4 || len(all.IDs) != 0 {
		t.Fatal("any format semantics", all)
	}
	c, _ = preview(read(), []int64{1})
	exec(`UPDATE readmodel.inventory SET row_status=0 WHERE id=1`)
	if _, e = svc.ChangeFormats(ctx, a, 1, c); e == nil {
		t.Fatal("changed eligibility accepted old preview")
	}
	exec(`UPDATE readmodel.inventory SET row_status=1 WHERE id=1`)
	d := read()
	invalid := models.CampaignFormatCommand{Action: "preview", Revision: d.Revision, Proof: d.Proof, IDs: []int64{9}, Reason: "Attempt inactive selection"}
	if _, e = svc.ChangeFormats(ctx, a, 1, invalid); e == nil {
		t.Fatal("new inactive format accepted")
	}
	invalid.IDs = []int64{99}
	if _, e = svc.ChangeFormats(ctx, a, 1, invalid); e == nil {
		t.Fatal("new unknown format accepted")
	}
	c, _ = preview(read(), []int64{1})
	exec(`UPDATE legacy.records SET data=jsonb_set(data,'{content}','"Renamed digital format"') WHERE source_table='lu_advertisingtype'AND source_id=1`)
	if _, e = svc.ChangeFormats(ctx, a, 1, c); !errors.Is(e, services.ErrConflict) {
		t.Fatal("catalog drift", e)
	}
	c, _ = preview(read(), []int64{1})
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); _, e := svc.ChangeFormats(ctx, a, 1, c); errs <- e }()
	}
	wg.Wait()
	close(errs)
	ok, conflicts := 0, 0
	for e := range errs {
		if e == nil {
			ok++
		} else if errors.Is(e, services.ErrConflict) {
			conflicts++
		} else {
			t.Fatal(e)
		}
	}
	if ok != 1 || conflicts != 1 {
		t.Fatal("concurrent edits", ok, conflicts)
	}
	must(db.QueryRow(`SELECT count(*) FROM rfp.campaign_contacts WHERE campaign_id=1 AND contact_id=10 AND availability AND contracts AND NOT production AND NOT pop`).Scan(&n))
	if n != 1 {
		t.Fatal("custom contacts changed")
	}
	must(db.QueryRow(`SELECT count(*) FROM rfp.request_recipients WHERE contact_id=10 AND email='custom@example.invalid'`).Scan(&n))
	if n != 1 {
		t.Fatal("recipient envelope changed")
	}
	must(db.QueryRow(`SELECT count(*)FROM rfp.delivery_outbox`).Scan(&n))
	if n != 0 {
		t.Fatal("unexpected mail queued")
	}
	must(db.QueryRow(`SELECT count(*)FROM readmodel.rfp_ad_types`).Scan(&n))
	if n != 4 {
		t.Fatal("source associations changed")
	}
	must(db.QueryRow(`SELECT count(*) FROM rfp.draft_lines`).Scan(&n))
	if n != 1 {
		t.Fatal("draft removed")
	}
	must(db.QueryRow(`SELECT count(*) FROM readmodel.campaign_media WHERE status=1 AND row_status=1`).Scan(&n))
	if n != 1 {
		t.Fatal("selected media removed")
	}
	must(db.QueryRow(`SELECT count(*)FROM record_audit.events WHERE relation='campaign.format_preferences'AND actor_id=$1`, a.ID).Scan(&n))
	if n != 3 {
		t.Fatal("audit attribution", n)
	}
	if _, e = db.Exec(`DELETE FROM campaign.format_events`); e == nil {
		t.Fatal("mutable history")
	}
	vendor := a
	vendor.Role = "vendor"
	if _, e = svc.Formats(ctx, vendor, 1); !errors.Is(e, services.ErrForbidden) {
		t.Fatal("vendor access", e)
	}
	stale := a
	stale.AuthVersion++
	if _, e = svc.Formats(ctx, stale, 1); e == nil {
		t.Fatal("stale auth")
	}
	exec(`UPDATE users SET active=false WHERE id=$1`, a.ID)
	if _, e = svc.Formats(ctx, a, 1); e == nil {
		t.Fatal("disabled account")
	}
	exec(`UPDATE users SET active=true WHERE id=$1`, a.ID)
	exec(`UPDATE readmodel.campaigns SET row_status=0`)
	d = read()
	if d.Editable {
		t.Fatal("archived editor enabled")
	}
	c = models.CampaignFormatCommand{Action: "preview", Revision: d.Revision, Proof: d.Proof, Reason: "Archived attempt"}
	if _, e = svc.ChangeFormats(ctx, a, 1, c); !errors.Is(e, services.ErrDeleted) {
		t.Fatal("archived mutation", e)
	}
	exec(`UPDATE readmodel.campaigns SET row_status=1`)
	exec(`UPDATE legacy.snapshots SET metadata='{}'`)
	if read().Editable {
		t.Fatal("incomplete source editor")
	}
	exec(`UPDATE legacy.snapshots SET metadata='{"version":5}'`)
}
