package postgres

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"gohst/app/models"
	"gohst/app/services"
	"gohst/app/storage"
	"os"
	"strings"
	"sync"
	"testing"
)

func TestDocumentLibrary(t *testing.T) {
	dsn := os.Getenv("DOA_LIBRARY_TEST_DSN")
	if dsn == "" {
		t.Skip("run scripts/verify_document_library.py")
	}
	db, e := sql.Open("postgres", dsn)
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	var database string
	if e = db.QueryRow(`SELECT current_database()`).Scan(&database); e != nil || !strings.HasPrefix(database, "doamanager_slice_test_") {
		t.Fatal("disposable database required", e)
	}
	ctx := context.Background()
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	exec := func(q string, args ...any) { t.Helper(); _, e := db.Exec(q, args...); must(e) }
	exec(`INSERT INTO roles(name) VALUES('admin') ON CONFLICT DO NOTHING`)
	a := models.StaffProfile{Role: "admin"}
	must(db.QueryRow(`INSERT INTO users(firstname,lastname,email,password_hash,role_id) VALUES('Library','Tester','library-test@example.invalid','unused',(SELECT id FROM roles WHERE name='admin')) RETURNING id,auth_version`).Scan(&a.ID, &a.AuthVersion))
	var snap int64
	must(db.QueryRow(`INSERT INTO legacy.snapshots(digest,source,captured_at,metadata) VALUES(repeat('a',64),'doa_manager',clock_timestamp(),'{}') RETURNING id`).Scan(&snap))
	exec(`INSERT INTO legacy.current_snapshot VALUES(true,$1)`, snap)
	exec(`INSERT INTO crm.companies(id,name,type_id,email,phone,business_status,legacy_row_status,is_deleted) VALUES(1,'Fixture company',3,'','',1,1,false),(2,'Second company',3,'','',1,1,false)`)
	exec(`INSERT INTO readmodel.campaigns(snapshot_id,id,name,title,row_status,start_raw,end_raw,due_raw,client_due_raw,created_raw,budget,brief) VALUES($1,1,'Fixture campaign','Fixture campaign',1,'','','','','','','{}')`, snap)
	exec(`INSERT INTO campaign.briefs(campaign_id,source_snapshot_id,source_content,content) VALUES(1,$1,'{}','{}')`, snap)
	exec(`INSERT INTO readmodel.inventory(snapshot_id,id,company_id,unit_number,status,row_status) VALUES($1,1,1,'LIBRARY-001',1,1)`, snap)
	exec(`INSERT INTO legacy.records(snapshot_id,source_table,source_id,data) VALUES($1,'billboard',1,'{"unitNumber":"LIBRARY-001","rowStatus":1}')`, snap)
	files, e := storage.NewFlightLocal(t.TempDir(), nil)
	must(e)
	defer files.Close()
	svc := services.NewDocumentLibraryService(NewDocumentLibrary(db), &storage.DocumentLocal{FlightLocal: files})
	cmd := models.LibraryCommand{DocumentChange: models.DocumentChange{Title: "First file", CompanyID: 1, RequestKey: strings.Repeat("a", 32)}, Owner: "company", OwnerID: 1}
	upload := func(text string) []services.DocumentUpload {
		return []services.DocumentUpload{{Name: "evidence.txt", Title: "First file", Body: bytes.NewBufferString(text)}}
	}
	ids, e := svc.Change(ctx, a, 0, "create", cmd, upload("Original exact bytes"))
	must(e)
	id := ids[0]
	page, e := svc.Page(ctx, a, models.LibraryFilter{}, id)
	must(e)
	if len(page.Links) != 1 || page.Links[0].Type != 1 || page.Detail.Revision != 1 || !page.Detail.Available || len(page.Changes) != 1 {
		t.Fatal("create/detail incomplete", page, e)
	}
	var typed int64
	must(db.QueryRow(`SELECT company_id FROM documents.links WHERE document_id=$1`, id).Scan(&typed))
	if typed != 1 {
		t.Fatal("typed company association missing")
	}
	matches, e := svc.Owners(ctx, a, "company", "Fixture")
	must(e)
	if len(matches) != 1 || matches[0].Value != "1" {
		t.Fatal("owner lookup scope", matches)
	}
	original := page.Detail.File.ID
	repeat, e := svc.Change(ctx, a, 0, "create", cmd, upload("Original exact bytes"))
	must(e)
	if repeat[0] != id {
		t.Fatal("duplicate create replay")
	}
	if _, e = svc.Change(ctx, a, 0, "create", cmd, upload("Different bytes")); !errors.Is(e, services.ErrConflict) {
		t.Fatal("changed replay accepted", e)
	}
	for _, owner := range []string{"inventory", "campaign"} {
		cmd = models.LibraryCommand{DocumentChange: models.DocumentChange{Revision: page.Detail.Revision, RequestKey: strings.Repeat("b", 24) + owner}, Owner: owner, OwnerID: 1, Reason: "Attach to the reviewed entity"}
		_, e = svc.Change(ctx, a, id, "link", cmd, nil)
		must(e)
		page, e = svc.Page(ctx, a, models.LibraryFilter{}, id)
		must(e)
	}
	if len(page.Links) != 3 || !page.Detail.Shared {
		t.Fatal("owner ID collision merged distinct entity types")
	}
	for _, owner := range []string{"company", "campaign", "inventory"} {
		p, e := svc.Page(ctx, a, models.LibraryFilter{Owner: owner, OwnerID: 1}, 0)
		must(e)
		if p.Total != 1 {
			t.Fatal("owner scope", owner, p.Total)
		}
	}
	update := models.LibraryCommand{DocumentChange: models.DocumentChange{Revision: page.Detail.Revision, RequestKey: strings.Repeat("c", 32), Title: "Edited evidence", CompanyID: 1}, Reason: "Correct a reviewed document title"}
	if _, e = svc.Change(ctx, a, id, "update", update, nil); e == nil {
		t.Fatal("shared edit lacked acknowledgement")
	}
	update.SharedConsent = true
	_, e = svc.Change(ctx, a, id, "update", update, nil)
	must(e)
	if _, e = svc.Change(ctx, a, id, "update", models.LibraryCommand{DocumentChange: models.DocumentChange{Revision: 1, RequestKey: strings.Repeat("s", 32)}, Reason: "This is a stale submitted form"}, nil); !errors.Is(e, services.ErrConflict) {
		t.Fatal("stale edit accepted", e)
	}
	page, e = svc.Page(ctx, a, models.LibraryFilter{}, id)
	must(e)
	update.Revision = page.Detail.Revision
	update.RequestKey = strings.Repeat("d", 32)
	_, e = svc.Change(ctx, a, id, "update", update, nil)
	must(e)
	same, e := svc.Page(ctx, a, models.LibraryFilter{}, id)
	must(e)
	if same.Detail.Revision != page.Detail.Revision || same.ChangeTotal != page.ChangeTotal {
		t.Fatal("no-op generated history")
	}
	update.RequestKey = strings.Repeat("e", 32)
	_, e = svc.Change(ctx, a, id, "update", update, upload("New exact retained bytes"))
	must(e)
	page, e = svc.Page(ctx, a, models.LibraryFilter{}, id)
	must(e)
	if page.FileTotal != 2 || page.Detail.File.ID == original {
		t.Fatal("replacement overwrote prior version")
	}
	_, old, _, e := svc.File(ctx, a, id, original)
	must(e)
	b := new(bytes.Buffer)
	b.ReadFrom(old)
	old.Close()
	if b.String() != "Original exact bytes" {
		t.Fatal("old bytes changed")
	}
	raw, _ := json.Marshal(page)
	if bytes.Contains(raw, []byte("native/")) || bytes.Contains(raw, []byte("storage_key")) {
		t.Fatal("private path leaked")
	}
	// A failed second owner rolls the entire batch back, including all row histories.
	before, _ := svc.Page(ctx, a, models.LibraryFilter{}, 0)
	bad := cmd
	bad.RequestKey = strings.Repeat("f", 32)
	bad.Owner = "company"
	bad.OwnerID = 999999
	bad.Reason = "Upload with an invalid association"
	if _, e = svc.Change(ctx, a, 0, "create", bad, []services.DocumentUpload{{Name: "one.txt", Body: bytes.NewBufferString("one")}, {Name: "two.txt", Body: bytes.NewBufferString("two")}}); e == nil {
		t.Fatal("nonexistent owner accepted")
	}
	after, _ := svc.Page(ctx, a, models.LibraryFilter{}, 0)
	if before.Total != after.Total {
		t.Fatal("partial batch committed")
	}
	// Removing one association leaves all others and exact file versions intact.
	companyLink := int64(0)
	for _, l := range page.Links {
		if l.Type == 1 {
			companyLink = l.ID
		}
	}
	act := models.LibraryCommand{DocumentChange: models.DocumentChange{Revision: page.Detail.Revision, RequestKey: strings.Repeat("g", 32)}, LinkID: companyLink, Reason: "Remove this company connection"}
	_, e = svc.Change(ctx, a, id, "remove-link", act, nil)
	must(e)
	company, e := svc.Page(ctx, a, models.LibraryFilter{Owner: "company", OwnerID: 1}, 0)
	must(e)
	if company.Total != 0 {
		t.Fatal("association removal not scoped")
	}
	removed, e := svc.Page(ctx, a, models.LibraryFilter{Owner: "company", OwnerID: 1, State: "deleted"}, 0)
	must(e)
	if removed.Total != 1 {
		t.Fatal("removed history unavailable")
	}
	page, e = svc.Page(ctx, a, models.LibraryFilter{}, id)
	must(e)
	act.Revision = page.Detail.Revision
	act.RequestKey = strings.Repeat("h", 32)
	act.Confirm = true
	act.SharedConsent = true
	act.Reason = "Temporarily archive the whole document"
	_, e = svc.Change(ctx, a, id, "delete", act, nil)
	must(e)
	page, e = svc.Page(ctx, a, models.LibraryFilter{}, id)
	must(e)
	if !page.Detail.Deleted || !strings.Contains(string(page.Metadata), `"deleted_by":`) {
		t.Fatal("global soft deletion attribution missing")
	}
	act.Revision = page.Detail.Revision
	act.RequestKey = strings.Repeat("i", 32)
	act.Reason = "Restore the retained document"
	_, e = svc.Change(ctx, a, id, "restore", act, nil)
	must(e)
	company, e = svc.Page(ctx, a, models.LibraryFilter{Owner: "company", OwnerID: 1}, 0)
	must(e)
	if company.Total != 0 {
		t.Fatal("global restoration revived removed ownership")
	}
	page, e = svc.Page(ctx, a, models.LibraryFilter{}, id)
	must(e)
	act.Revision = page.Detail.Revision
	act.RequestKey = strings.Repeat("j", 32)
	_, e = svc.Change(ctx, a, id, "restore-link", act, nil)
	must(e)
	// Two concurrent stale revisions cannot both edit the same document.
	page, e = svc.Page(ctx, a, models.LibraryFilter{}, id)
	must(e)
	var wg sync.WaitGroup
	outcomes := make(chan error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			c := update
			c.Revision = page.Detail.Revision
			c.Title = fmt.Sprintf("Concurrent winner %d", i)
			c.RequestKey = fmt.Sprintf("concurrent-library-command-%08d", i)
			_, err := svc.Change(ctx, a, id, "update", c, nil)
			outcomes <- err
		}(i)
	}
	wg.Wait()
	close(outcomes)
	success, conflict := 0, 0
	for err := range outcomes {
		if err == nil {
			success++
		} else if errors.Is(err, services.ErrConflict) {
			conflict++
		} else {
			t.Fatal(err)
		}
	}
	if success != 1 || conflict != 1 {
		t.Fatal("concurrent overwrite", success, conflict)
	}
	for _, role := range []string{"vendor", "staff", ""} {
		if _, e = svc.Page(ctx, models.StaffProfile{ID: a.ID, AuthVersion: a.AuthVersion, Role: role}, models.LibraryFilter{}, id); !errors.Is(e, services.ErrForbidden) {
			t.Fatal("nonadmin read global library")
		}
	}
	for _, f := range []models.LibraryFilter{{Owner: "company", OwnerID: -1}, {Sort: "title;DROP"}, {Query: "\x00"}, {Owner: "unlinked", OwnerID: 1}} {
		if _, e = svc.Page(ctx, a, f, 0); !errors.Is(e, services.ErrInvalidFilter) {
			t.Fatal("invalid filter accepted", f, e)
		}
	}
	var count int
	must(db.QueryRow(`SELECT count(*) FROM record_audit.events WHERE relation IN('documents.records','documents.links','documents.files','documents.library_changes') AND actor_id=$1`, a.ID).Scan(&count))
	trail, te := services.NewAuditService(NewAudit(db)).List(ctx, a, models.AuditFilter{DocumentID: id})
	must(te)
	relations := map[string]bool{}
	for _, event := range trail.Events {
		relations[event.Relation] = true
	}
	for _, rel := range []string{"documents.records", "documents.links", "documents.files", "documents.library_changes"} {
		if !relations[rel] {
			t.Fatal("document history omitted related changes", rel)
		}
	}
	if count < 15 {
		t.Fatal("major entity edits not audited", count)
	}
	if _, e = db.Exec(`DELETE FROM documents.records WHERE id=$1`, id); e == nil {
		t.Fatal("physical deletion accepted")
	}
	// A later source cohort must not rewrite a retained native association's provenance.
	var nextSnapshot int64
	must(db.QueryRow(`INSERT INTO legacy.snapshots(digest,source,captured_at,metadata) VALUES(repeat('b',64),'doa_manager',clock_timestamp(),'{}') RETURNING id`).Scan(&nextSnapshot))
	exec(`UPDATE legacy.current_snapshot SET snapshot_id=$1`, nextSnapshot)
	exec(`DELETE FROM readmodel.inventory WHERE snapshot_id=$1 AND id=1`, snap)
	page, e = svc.Page(ctx, a, models.LibraryFilter{}, id)
	must(e)
	var inventoryLink int64
	for _, l := range page.Links {
		if l.Type == 3 {
			inventoryLink = l.ID
		}
	}
	_, e = svc.Change(ctx, a, id, "remove-link", models.LibraryCommand{DocumentChange: models.DocumentChange{Revision: page.Detail.Revision, RequestKey: "preserve-original-owner-snapshot-0001"}, LinkID: inventoryLink, Reason: "Remove an owner absent from the newer source cohort"}, nil)
	must(e)
	var captured int64
	must(db.QueryRow(`SELECT inventory_snapshot_id FROM documents.links WHERE id=$1`, inventoryLink).Scan(&captured))
	if captured != snap {
		t.Fatal("ownership source snapshot was rewritten")
	}
	exec(`INSERT INTO readmodel.inventory(snapshot_id,id,company_id,unit_number,status,row_status) VALUES($1,1,1,'LIBRARY-001',1,1)`, snap)
	exec(`UPDATE legacy.current_snapshot SET snapshot_id=$1`, snap)
	t.Log("Verified master catalog, typed polymorphic ownership, exact versions, atomic batch/replay, shared consent, no-op/stale/concurrent writes, scoped remove/restore, deletion metadata and sanitized audit")
}
