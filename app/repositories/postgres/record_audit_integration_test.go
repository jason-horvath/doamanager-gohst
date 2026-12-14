package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	_ "github.com/lib/pq"
	"gohst/app/models"
	"gohst/app/recordaudit"
	"gohst/app/services"
	"os"
	"strings"
	"testing"
	"time"
)

func TestRecordAccountability(t *testing.T) {
	dsn := os.Getenv("DOA_AUDIT_TEST_DSN")
	if dsn == "" {
		t.Skip("run scripts/verify_record_accountability.py")
	}
	db, e := sql.Open("postgres", dsn)
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	var name string
	if e = db.QueryRow(`SELECT current_database()`).Scan(&name); e != nil || !strings.HasPrefix(name, "doamanager_slice_test_") {
		t.Fatal("disposable database required", e)
	}
	ctx := context.Background()
	// A future table must either have a tracking policy or a reviewed, explicit exception.
	rawPolicy, e := os.ReadFile("../../../database/record-accountability-exceptions.json")
	if e != nil {
		t.Fatal(e)
	}
	var exemptions map[string][]string
	if e = json.Unmarshal(rawPolicy, &exemptions); e != nil {
		t.Fatal(e)
	}
	excluded := map[string]bool{}
	for _, names := range exemptions {
		for _, name := range names {
			excluded[name] = true
		}
	}
	tableRows, e := db.Query(`SELECT n.nspname||'.'||c.relname FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace WHERE c.relkind='r' AND n.nspname NOT LIKE 'pg_%' AND n.nspname<>'information_schema' AND NOT EXISTS(SELECT 1 FROM record_audit.policies p WHERE p.relation=n.nspname||'.'||c.relname)`)
	if e != nil {
		t.Fatal(e)
	}
	for tableRows.Next() {
		var rel string
		if e = tableRows.Scan(&rel); e != nil {
			t.Fatal(e)
		}
		if !excluded[rel] {
			t.Error("Unclassified application table", rel)
		}
	}
	if e = tableRows.Err(); e != nil {
		t.Fatal(e)
	}
	tableRows.Close()

	var missing int
	if e = db.QueryRow(`SELECT count(*) FROM record_audit.policies p WHERE cardinality(key_columns)=0 OR NOT EXISTS(SELECT 1 FROM pg_trigger t WHERE t.tgrelid=p.relation::regclass AND t.tgname='zz_record_audit_capture')`).Scan(&missing); e != nil || missing != 0 {
		t.Fatal("incomplete policy coverage", missing, e)
	}
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	exec := func(q string, args ...any) { t.Helper(); _, e := db.Exec(q, args...); must(e) }
	exec(`INSERT INTO roles(name) VALUES('admin') ON CONFLICT DO NOTHING`)
	var a models.StaffProfile
	a.Role = "admin"
	must(db.QueryRow(`INSERT INTO users(firstname,lastname,email,password_hash,role_id) VALUES('Audit','Tester','audit-test@example.invalid','test-secret-password-hash',(SELECT id FROM roles WHERE name='admin')) RETURNING id,auth_version`).Scan(&a.ID, &a.AuthVersion))
	reqctx, _ := recordaudit.NewRequest(ctx, "test-correlation")
	recordaudit.BindAuthenticated(reqctx, a)
	var note int64
	tx, e := beginTrackedTx(reqctx, db, nil, a, "audit.test.create")
	must(e)
	must(tx.QueryRow(`INSERT INTO campaign.notes(body) VALUES('First') RETURNING id`).Scan(&note))
	must(tx.Commit())
	key := fmt.Sprintf(`{"id":%d}`, note)
	events := func() int {
		t.Helper()
		var n int
		must(db.QueryRow(`SELECT count(*) FROM record_audit.events WHERE relation='campaign.notes' AND record_key=$1::jsonb`, key).Scan(&n))
		return n
	}
	var created, updated sql.NullTime
	var createdBy, updatedBy sql.NullInt64
	must(db.QueryRow(`SELECT created_at,created_by,updated_at,updated_by FROM campaign.notes WHERE id=$1`, note).Scan(&created, &createdBy, &updated, &updatedBy))
	if !created.Valid || createdBy.Int64 != a.ID || events() != 1 {
		t.Fatal("native creation metadata missing")
	}
	_, e = trackedExec(reqctx, db, a, "audit.test.noop", `UPDATE campaign.notes SET body=body WHERE id=$1`, note)
	must(e)
	if events() != 1 {
		t.Fatal("no-op invented history")
	}
	tx, e = beginTrackedTx(reqctx, db, nil, a, "audit.test.rollback")
	must(e)
	_, e = tx.Exec(`UPDATE campaign.notes SET body='discarded' WHERE id=$1`, note)
	must(e)
	must(tx.Rollback())
	if events() != 1 {
		t.Fatal("rolled back change kept history")
	}
	_, e = trackedExec(reqctx, db, a, "audit.test.update", `UPDATE campaign.notes SET body='Second',revision=revision+1 WHERE id=$1`, note)
	must(e)
	_, e = trackedExec(reqctx, db, a, "audit.test.delete", `UPDATE campaign.notes SET is_deleted=true WHERE id=$1`, note)
	must(e)
	var deleted sql.NullTime
	var by sql.NullInt64
	must(db.QueryRow(`SELECT deleted_at,deleted_by FROM campaign.notes WHERE id=$1`, note).Scan(&deleted, &by))
	if !deleted.Valid || by.Int64 != a.ID {
		t.Fatal("soft delete attribution missing")
	}
	_, e = trackedExec(reqctx, db, a, "audit.test.restore", `UPDATE campaign.notes SET is_deleted=false WHERE id=$1`, note)
	must(e)
	must(db.QueryRow(`SELECT deleted_at,deleted_by,updated_at,updated_by FROM campaign.notes WHERE id=$1`, note).Scan(&deleted, &by, &updated, &updatedBy))
	if deleted.Valid || by.Valid || !updated.Valid || updatedBy.Int64 != a.ID || events() != 4 {
		t.Fatal("restoration lifecycle/history incorrect")
	}
	if _, e = trackedExec(reqctx, db, a, "audit.test.harddelete", `DELETE FROM campaign.notes WHERE id=$1`, note); e == nil {
		t.Fatal("hard deletion accepted")
	}
	var actor int64
	var request, action string
	must(db.QueryRow(`SELECT actor_id,request_id,action FROM record_audit.events WHERE relation='campaign.notes' AND record_key=$1::jsonb ORDER BY id DESC LIMIT 1`, key).Scan(&actor, &request, &action))
	if actor != a.ID || request != "test-correlation" || action != "restore" {
		t.Fatal("actor/request/action lost")
	}
	// Pool context is transaction-local, even when exactly one connection is reused.
	exec(`UPDATE campaign.notes SET body='Direct unattributed write' WHERE id=$1`, note)
	var kind string
	var id sql.NullInt64
	must(db.QueryRow(`SELECT actor_kind,actor_id FROM record_audit.events WHERE relation='campaign.notes' AND record_key=$1::jsonb ORDER BY id DESC LIMIT 1`, key).Scan(&kind, &id))
	if kind != "unattributed" || id.Valid {
		t.Fatal("actor leaked through pool")
	}
	stale := a
	stale.AuthVersion++
	if tx, e = beginTrackedTx(ctx, db, nil, stale, "audit.test.stale"); !errors.Is(e, services.ErrForbidden) {
		if tx != nil {
			tx.Rollback()
		}
		t.Fatal("stale identity accepted", e)
	}
	other := a
	other.ID++
	if tx, e = beginTrackedTx(reqctx, db, nil, other, "audit.test.spoof"); !errors.Is(e, services.ErrForbidden) {
		if tx != nil {
			tx.Rollback()
		}
		t.Fatal("mismatched actor accepted", e)
	}
	// Complete keys and immutable unlink evidence for associations.
	var link int64
	tx, e = beginTrackedTx(reqctx, db, nil, a, "audit.test.link")
	must(e)
	must(tx.QueryRow(`INSERT INTO campaign.note_links(note_id,campaign_id) VALUES($1,123) RETURNING id`, note).Scan(&link))
	must(tx.Commit())
	_, e = trackedExec(reqctx, db, a, "audit.test.unlink", `DELETE FROM campaign.note_links WHERE id=$1`, link)
	must(e)
	must(db.QueryRow(`SELECT action FROM record_audit.events WHERE relation='campaign.note_links' AND record_key=jsonb_build_object('id',$1::bigint) ORDER BY id DESC LIMIT 1`, link).Scan(&action))
	campaignTrail, ce := services.NewAuditService(NewAudit(db)).List(ctx, a, models.AuditFilter{CampaignID: 123, Relation: "campaign.notes"})
	must(ce)
	if len(campaignTrail.Events) == 0 {
		t.Fatal("linked creation missing from campaign history")
	}
	if action != "unlink" {
		t.Fatal("unlink missing")
	}
	// Sensitive values never enter snapshots, including password-only changes.
	_, e = trackedExec(reqctx, db, a, "audit.test.password", `UPDATE users SET password_hash='second-private-hash' WHERE id=$1`, a.ID)
	must(e)
	var before, after string
	must(db.QueryRow(`SELECT before_state::text,after_state::text FROM record_audit.events WHERE relation='public.users' AND record_key=jsonb_build_object('id',$1::bigint) ORDER BY id DESC LIMIT 1`, a.ID).Scan(&before, &after))
	if strings.Contains(before, "test-secret-password-hash") || strings.Contains(after, "second-private-hash") || !strings.Contains(after, "[redacted]") {
		t.Fatal("credential disclosure")
	}
	for _, table := range []string{"record_audit.events", "record_audit.actions"} {
		if table == "record_audit.actions" {
			must(NewAudit(db).RecordAction(ctx, models.AuditAction{ActorID: &a.ID, ActorKind: "user", ActorLabel: "Tester", Action: "view", Method: "GET", Route: "GET /campaigns/{id}", Status: 200}))
		}
		if _, e = db.Exec(`UPDATE ` + table + ` SET action='tampered'`); e == nil {
			t.Fatal("audit evidence was editable")
		}
		if _, e = db.Exec(`DELETE FROM ` + table); e == nil {
			t.Fatal("audit evidence was removable")
		}
	}
	// Source imports retain unknown original creation; no fabricated import history.
	tx, e = beginTrackedTx(ctx, db, nil, nil, "audit.test.import")
	must(e)
	_, e = tx.Exec(`SELECT set_config('record_audit.actor_kind','import',true)`)
	must(e)
	var legacy int64
	must(tx.QueryRow(`INSERT INTO campaign.notes(legacy_id,body) VALUES(87654321,'Imported') RETURNING id`).Scan(&legacy))
	_, e = tx.Exec(`UPDATE campaign.notes SET request_key='source-seed-pointer' WHERE id=$1`, legacy)
	must(e)
	must(tx.Commit())
	must(db.QueryRow(`SELECT created_at,created_by FROM campaign.notes WHERE id=$1`, legacy).Scan(&created, &createdBy))
	if created.Valid || createdBy.Valid {
		t.Fatal("invented source author/date")
	}
	var n int
	must(db.QueryRow(`SELECT count(*) FROM record_audit.events WHERE relation='campaign.notes' AND record_key=jsonb_build_object('id',$1::bigint)`, legacy).Scan(&n))
	if n != 0 {
		t.Fatal("fabricated import events")
	}
	audit := services.NewAuditService(NewAudit(db))
	p, e := audit.List(ctx, a, models.AuditFilter{Relation: "campaign.notes", Key: json.RawMessage(fmt.Sprintf(`{"id":%d}`, legacy))})
	must(e)
	if !strings.Contains(string(p.Metadata), `"created_at": null`) {
		t.Fatal("unknown baseline metadata lost", string(p.Metadata))
	}
	if _, e = audit.List(ctx, models.StaffProfile{ID: a.ID, Role: "vendor"}, models.AuditFilter{}); !errors.Is(e, services.ErrForbidden) {
		t.Fatal("vendor read global history")
	}
	for _, f := range []models.AuditFilter{{Relation: "pg_catalog.pg_authid"}, {Relation: "campaign.notes", Key: json.RawMessage(`{"wrong":1}`)}, {Key: json.RawMessage(`{"id":1}`)}, {BeforeID: -1}} {
		if _, e = audit.List(ctx, a, f); !errors.Is(e, services.ErrInvalidFilter) {
			t.Fatal("unsafe filter accepted", f, e)
		}
	}
	p, e = audit.List(ctx, a, models.AuditFilter{Relation: "campaign.notes", Key: json.RawMessage(key), ActorID: a.ID, RequestID: "test-correlation"})
	must(e)
	if len(p.Events) != 4 {
		t.Fatal("record/actor/request filters", len(p.Events))
	}
	// Composite keys stay complete; lifecycle survives physical association unlink.
	var principal int64
	must(db.QueryRow(`INSERT INTO activity.principals(display_name) VALUES('Audit principal') RETURNING id`).Scan(&principal))
	exec(`INSERT INTO activity.preference_sets(principal_id) VALUES($1)`, principal)
	tx, e = beginTrackedTx(reqctx, db, nil, a, "audit.test.composite")
	must(e)
	_, e = tx.Exec(`INSERT INTO activity.preferences(principal_id,event_type,scope) VALUES($1,'production_updated','all')`, principal)
	must(e)
	must(tx.Commit())
	composite := json.RawMessage(fmt.Sprintf(`{"principal_id":%d,"event_type":"production_updated"}`, principal))
	p, e = audit.List(ctx, a, models.AuditFilter{Relation: "activity.preferences", Key: composite})
	must(e)
	if len(p.Events) != 1 || !strings.Contains(string(p.Metadata), `"created_by":`) {
		t.Fatal("composite record metadata lost")
	}
	_, e = trackedExec(reqctx, db, a, "audit.test.composite-unlink", `DELETE FROM activity.preferences WHERE principal_id=$1`, principal)
	must(e)
	p, e = audit.List(ctx, a, models.AuditFilter{Relation: "activity.preferences", Key: composite})
	must(e)
	if len(p.Events) != 2 || p.Events[0].Action != "unlink" || !strings.Contains(string(p.Metadata), `"is_deleted": true`) {
		t.Fatal("association unlink history missing")
	}
	// Background execution is named separately from the initiating account.
	var preview int64
	tx, e = beginTrackedTx(reqctx, db, nil, a, "audit.test.preview")
	must(e)
	must(tx.QueryRow(`INSERT INTO inventory.previews(campaign_id,unit_id,actor_id,auth_version,revision,request_key,fingerprint,action,options,input_key,input_digest) VALUES(123,1,$1,$2,1,'qa-preview','digest','edit','{}','private/file','digest') RETURNING id`, a.ID, a.AuthVersion).Scan(&preview))
	must(tx.Commit())
	image := NewImageRepair(db)
	job, e := image.ClaimPreview(ctx)
	must(e)
	if job.ID != preview {
		t.Fatal("wrong worker job")
	}
	must(db.QueryRow(`SELECT actor_kind,actor_id,requested_by FROM record_audit.events WHERE relation='inventory.previews' AND record_key=jsonb_build_object('id',$1::bigint) ORDER BY id DESC LIMIT 1`, preview).Scan(&kind, &id, &actor))
	if kind != "system" || id.Valid || actor != a.ID {
		t.Fatal("worker/initiator attribution lost")
	}
	var count int
	must(db.QueryRow(`SELECT count(*) FROM record_audit.events WHERE relation='inventory.previews'`).Scan(&count))
	_, e = trackedExec(ctx, db, job, "audit.test.heartbeat", `UPDATE inventory.previews SET lease_until=$2,updated_at=clock_timestamp(),attempts=attempts+1 WHERE id=$1`, preview, time.Now().Add(time.Minute))
	must(e)
	must(db.QueryRow(`SELECT count(*) FROM record_audit.events WHERE relation='inventory.previews'`).Scan(&n))
	if n != count {
		t.Fatal("heartbeat flooded history")
	}
	t.Log("Verified lifecycle, transactional attribution, soft-delete/restore, rollback, no-op, pool isolation, redaction, immutable history, imports, filters and worker identity")
}
