package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"gohst/app/grid"
	"gohst/app/locations"
	"gohst/app/models"
	"gohst/app/proximity"
	"gohst/app/recordaudit"
	"gohst/app/services"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestLocations(t *testing.T) {
	dsn := os.Getenv("DOA_LOCATIONS_TEST_DSN")
	if dsn == "" {
		t.Skip("Run scripts/verify_locations.py")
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
	r := NewLocations(db)
	serial := 0
	cmd := func(action string, l locations.List) locations.Command {
		serial++
		return locations.Command{Action: action, ListID: l.ID, Proof: l.Proof, RequestKey: fmt.Sprintf("locations-test-%04d", serial), Reason: "Verify campaign location management"}
	}
	workspace := func(id int64) locations.Workspace {
		t.Helper()
		d, e := r.Workspace(ctx, a, 1, locations.Query{Page: 1, PointPage: 1, State: "all", PointState: "all", ListID: id})
		must(e)
		return d
	}
	d := workspace(0)
	if len(d.Linked) < 2 {
		t.Fatal("Source links missing", d.Linked)
	}
	create := cmd("create", locations.List{})
	create.Title = "Locations integration client"
	create.Scope = "client"
	create.Category = "Stores"
	create.Link = true
	created, e := r.Command(ctx, a, 1, create)
	must(e)
	replay, e := r.Command(ctx, a, 1, create)
	must(e)
	if created.ListID != replay.ListID {
		t.Fatal("Replay created a second list")
	}
	bad := create
	bad.Title = "Changed payload"
	if _, e = r.Command(ctx, a, 1, bad); e == nil {
		t.Fatal("Request key reuse accepted")
	}
	l := *workspace(created.ListID).Selected
	if l.CreatedBy == nil || *l.CreatedBy != a.ID || l.CreatedAt == nil || l.Scope != "client" || l.ClientID == nil || *l.ClientID != 3 {
		t.Fatal("Native ownership/lifecycle", l)
	}
	add := cmd("add_point", l)
	add.Point = locations.Input{Name: "Zero meridian store", Number: "0001", Address: "1, Main Street", State: "", Country: "US", Latitude: "0.2", Longitude: "0", Kind: 2}
	point, e := r.Command(ctx, a, 1, add)
	must(e)
	if _, e = r.Command(ctx, a, 1, cmd("archive", l)); e == nil {
		t.Fatal("Stale list accepted")
	}
	d = workspace(l.ID)
	l = *d.Selected
	if len(d.Points) != 1 || d.Points[0].Longitude == nil || *d.Points[0].Longitude != 0 {
		t.Fatal("Valid zero axis lost", d.Points)
	}
	p := d.Points[0]
	duplicate := cmd("add_point", l)
	duplicate.Point = add.Point
	if _, e = r.Command(ctx, a, 1, duplicate); e == nil {
		t.Fatal("Duplicate identity silently accepted")
	}
	bypass := cmd("add_point", l)
	bypass.Point = add.Point
	bypass.PointID = p.ID
	if _, e = r.Command(ctx, a, 1, bypass); e == nil {
		t.Fatal("Point ID on create bypassed duplicate review")
	}
	edit := cmd("edit_point", l)
	edit.PointID = point.PointID
	edit.PointProof = p.Proof
	edit.Point = locations.PointInput(p)
	edit.Point.City = "Updated city"
	_, e = r.Command(ctx, a, 1, edit)
	must(e)
	l = *workspace(l.ID).Selected
	upload := cmd("upload", l)
	book := grid.Book{Format: "csv", Sheets: []grid.Sheet{{Name: "Points", Headers: []string{"Name", "Number", "Latitude", "Longitude"}, Rows: [][]string{{"Existing updated", "0001", "1", "0"}, {"New with leading zero", "0002", "2", "0"}, {"File duplicate", "0002", "2", "0"}}}}}
	file := models.FlightAsset{Name: "locations.csv", Digest: strings.Repeat("a", 64), StorageKey: "private/not-exposed", Size: 123}
	draft, e := r.SaveUpload(ctx, a, 1, upload, file, book)
	must(e)
	imp, e := r.Import(ctx, a, 1, draft.ImportID, 1)
	must(e)
	if imp.File.StorageKey != file.StorageKey {
		t.Fatal("Original upload key was lost")
	}
	raw, _ := json.Marshal(imp)
	if strings.Contains(string(raw), "not-exposed") {
		t.Fatal("Private key exposed")
	}
	review := cmd("review_import", l)
	review.ImportID = imp.ID
	review.Revision = imp.Revision
	review.Mapping = locations.GuessMapping(book.Sheets[0].Headers)
	review.Mode = "update"
	_, e = r.Command(ctx, a, 1, review)
	must(e)
	imp, e = r.Import(ctx, a, 1, imp.ID, 1)
	must(e)
	if imp.Add != 1 || imp.Update != 1 || imp.Skip != 1 || imp.Invalid != 0 {
		t.Fatal("Duplicate review counts", imp)
	}
	apply := cmd("apply_import", *workspace(l.ID).Selected)
	apply.ImportID = imp.ID
	apply.Revision = imp.Revision
	apply.Reviewed = true
	applied, e := r.Command(ctx, a, 1, apply)
	must(e)
	if applied.Changed != 2 {
		t.Fatal("Import changes", applied)
	}
	_, e = r.Command(ctx, a, 1, apply)
	must(e)
	d = workspace(l.ID)
	l = *d.Selected
	if len(d.Points) != 2 {
		t.Fatal("Atomic import not applied once", d.Points)
	}
	archive := cmd("archive_points", l)
	archive.Selection = []locations.SelectedPoint{{ID: d.Points[0].ID, Proof: d.Points[0].Proof}}
	_, e = r.Command(ctx, a, 1, archive)
	must(e)
	d = workspace(l.ID)
	if !d.Points[0].Deleted {
		t.Fatal("Point not archived")
	}
	restore := cmd("restore_points", *d.Selected)
	restore.Selection = []locations.SelectedPoint{{ID: d.Points[0].ID, Proof: d.Points[0].Proof}}
	_, e = r.Command(ctx, a, 1, restore)
	must(e)
	// Source promotion retains original creation uncertainty and immutable originals.
	source := workspace(1)
	sl := *source.Selected
	before := string(sl.Source)
	editList := cmd("edit", sl)
	editList.Title = "Reviewed source client list"
	editList.Scope = "client"
	_, e = r.Command(ctx, a, 1, editList)
	must(e)
	sl = *workspace(1).Selected
	if sl.CreatedBy != nil || sl.CreatedAt != nil || sl.UpdatedBy == nil || *sl.UpdatedBy != a.ID || string(sl.Source) != before {
		t.Fatal("Source lifecycle/provenance invented", sl)
	}
	shared := cmd("create", locations.List{})
	shared.Title = "Stadiums integration shared"
	shared.Scope = "shared"
	if _, e = r.Command(ctx, a, 1, shared); e == nil {
		t.Fatal("Shared confirmation omitted")
	}
	shared.SharedAck = true
	out, e := r.Command(ctx, a, 1, shared)
	must(e)
	sharedList := *workspace(out.ListID).Selected
	archiveShared := cmd("archive", sharedList)
	if _, e = r.Command(ctx, a, 1, archiveShared); e == nil {
		t.Fatal("Shared edit omitted confirmation")
	}
	copy := cmd("copy", sharedList)
	copy.Link = true
	out, e = r.Command(ctx, a, 1, copy)
	must(e)
	if workspace(out.ListID).Selected.Scope != "client" {
		t.Fatal("Client copy scope")
	}
	// Independent association tokens prevent stale relinking and permit orphan repair.
	l = *workspace(l.ID).Selected
	unlink := cmd("unlink", l)
	unlink.Role = "target"
	unlink.LinkProof = l.Associations["target"]
	_, e = r.Command(ctx, a, 1, unlink)
	must(e)
	staleLink := cmd("link", l)
	staleLink.Role = "target"
	staleLink.LinkProof = l.Associations["target"]
	if _, e = r.Command(ctx, a, 1, staleLink); e == nil {
		t.Fatal("Stale association proof accepted")
	}
	l = *workspace(l.ID).Selected
	relink := cmd("link", l)
	relink.Role = "target"
	relink.LinkProof = l.Associations["target"]
	_, e = r.Command(ctx, a, 1, relink)
	must(e)
	_, e = db.Exec(`INSERT INTO rfp_coverage.source(snapshot_id,source_table,source_id,data)SELECT snapshot_id,'proposal_locations',99888,'{"proposalId":1,"locationListId":99888}'::jsonb FROM rfp_coverage.import`)
	must(e)
	var orphan locations.List
	for _, v := range workspace(0).Linked {
		if v.ID == 99888 {
			orphan = v
		}
	}
	if orphan.ID == 0 {
		t.Fatal("Orphan association hidden")
	}
	unlink = cmd("unlink", orphan)
	unlink.Role = "target"
	unlink.LinkProof = orphan.Associations["target"]
	_, e = r.Command(ctx, a, 1, unlink)
	must(e)
	// Inject a database failure after draft review; no partial points or receipt may remain.
	l = *workspace(l.ID).Selected
	faultBook := grid.Book{Format: "csv", Sheets: []grid.Sheet{{Name: "Failure", Headers: []string{"Name", "Number"}, Rows: [][]string{{"First rollback row", "ROLLBACK-1"}, {"Failure rollback row", "ROLLBACK-2"}}}}}
	failUpload := cmd("upload", l)
	file.Digest = strings.Repeat("e", 64)
	faultDraft, e := r.SaveUpload(ctx, a, 1, failUpload, file, faultBook)
	must(e)
	fault, e := r.Import(ctx, a, 1, faultDraft.ImportID, 1)
	must(e)
	faultReview := cmd("review_import", l)
	faultReview.ImportID = fault.ID
	faultReview.Revision = fault.Revision
	faultReview.Mapping = locations.GuessMapping(faultBook.Sheets[0].Headers)
	faultReview.Mode = "skip"
	_, e = r.Command(ctx, a, 1, faultReview)
	must(e)
	fault, e = r.Import(ctx, a, 1, fault.ID, 1)
	must(e)
	_, e = db.Exec(`CREATE FUNCTION locations.qa_failure()RETURNS trigger LANGUAGE plpgsql AS $$BEGIN IF NEW.number='ROLLBACK-2' THEN RAISE EXCEPTION 'Injected location audit failure';END IF;RETURN NEW;END$$;CREATE TRIGGER qa_failure AFTER INSERT ON locations.points FOR EACH ROW EXECUTE FUNCTION locations.qa_failure()`)
	must(e)
	failApply := cmd("apply_import", *workspace(l.ID).Selected)
	failApply.ImportID = fault.ID
	failApply.Revision = fault.Revision
	failApply.Reviewed = true
	if _, e = r.Command(ctx, a, 1, failApply); e == nil {
		t.Fatal("Injected failure was ignored")
	}
	var partial int
	must(db.QueryRow(`SELECT count(*) FROM locations.points WHERE number LIKE 'ROLLBACK-%'`).Scan(&partial))
	if partial != 0 {
		t.Fatal("Failed import left partial rows")
	}
	fault, e = r.Import(ctx, a, 1, fault.ID, 1)
	must(e)
	if fault.State != "reviewed" {
		t.Fatal("Failed import finalized its draft")
	}
	_, e = db.Exec(`DROP TRIGGER qa_failure ON locations.points;DROP FUNCTION locations.qa_failure()`)
	must(e)
	// Concurrent retries remain one attributed creation, and shared archive affects live scope.
	concurrent := cmd("create", locations.List{})
	concurrent.Title = "Concurrent one creation"
	concurrent.Scope = "client"
	type outcome struct {
		result locations.Result
		err    error
	}
	outcomes := make(chan outcome, 2)
	var group sync.WaitGroup
	for i := 0; i < 2; i++ {
		group.Add(1)
		go func() { defer group.Done(); v, err := r.Command(ctx, a, 1, concurrent); outcomes <- outcome{v, err} }()
	}
	group.Wait()
	close(outcomes)
	var firstID int64
	for v := range outcomes {
		must(v.err)
		if firstID != 0 && firstID != v.result.ListID {
			t.Fatal("Concurrent retry duplicated creation")
		}
		firstID = v.result.ListID
	}
	sourceShared := *workspace(3).Selected
	sharedArchive := cmd("archive", sourceShared)
	sharedArchive.SharedAck = true
	_, e = r.Command(ctx, a, 1, sharedArchive)
	must(e)
	checkTx, e := db.BeginTx(ctx, nil)
	must(e)
	scopeBefore, e := targetScopeTx(ctx, checkTx, models.Campaign{ID: 1, ClientID: 3}, "coverage")
	must(e)
	for _, id := range scopeBefore.IDs {
		if id == 3 {
			t.Fatal("Archived shared list still used for targeting")
		}
	}
	must(checkTx.Rollback())
	sharedRestore := cmd("restore", *workspace(3).Selected)
	sharedRestore.SharedAck = true
	_, e = r.Command(ctx, a, 1, sharedRestore)
	must(e)
	// Automation provenance is independent of explicit reusable classification.
	_, e = db.Exec(`INSERT INTO rfp_coverage.source(snapshot_id,source_table,source_id,data)SELECT snapshot_id,'location_lists',88999,'{"title":"Automation classification","company_id":0,"createdByApi":1,"rowStatus":1}'::jsonb FROM rfp_coverage.import;INSERT INTO rfp_coverage.source(snapshot_id,source_table,source_id,data)SELECT snapshot_id,'proposal_locations',88999,'{"proposalId":1,"locationListId":88999}'::jsonb FROM rfp_coverage.import`)
	must(e)
	unclassified := *workspace(88999).Selected
	if unclassified.Scope != "unclassified" || !unclassified.Automation {
		t.Fatal("Automated unassigned list was silently published")
	}
	classify := cmd("edit", unclassified)
	classify.Scope = "shared"
	classify.Title = "Reusable stadiums"
	classify.Category = "Stadiums"
	classify.SharedAck = true
	_, e = r.Command(ctx, a, 1, classify)
	must(e)
	classified := workspace(88999).Selected
	if classified.Scope != "shared" || !classified.Automation {
		t.Fatal("Explicit classification lost provenance")
	}
	// Large import uses a single set-based insert; native geography uses its GiST.
	l = *workspace(l.ID).Selected
	large := grid.Book{Format: "csv", Sheets: []grid.Sheet{{Name: "National", Headers: []string{"Name", "Number", "Latitude", "Longitude"}}}}
	for i := 0; i < 13000; i++ {
		large.Sheets[0].Rows = append(large.Sheets[0].Rows, []string{fmt.Sprint("National ", i), fmt.Sprint("N", i), fmt.Sprint(25 + float64(i/200)*.6), fmt.Sprint(-125 + float64(i%200)*.3)})
	}
	up := cmd("upload", l)
	file.Digest = strings.Repeat("b", 64)
	draft, e = r.SaveUpload(ctx, a, 1, up, file, large)
	must(e)
	imp, e = r.Import(ctx, a, 1, draft.ImportID, 1)
	must(e)
	review = cmd("review_import", l)
	review.ImportID = imp.ID
	review.Revision = imp.Revision
	review.Mapping = locations.GuessMapping(large.Sheets[0].Headers)
	review.Mode = "skip"
	start := time.Now()
	_, e = r.Command(ctx, a, 1, review)
	must(e)
	imp, e = r.Import(ctx, a, 1, draft.ImportID, 1)
	must(e)
	if imp.Total != 13000 || len(imp.Rows) != 50 || imp.Invalid != 0 {
		t.Fatal("Large preview incomplete", imp.Total, imp.Invalid, len(imp.Rows))
	}
	apply = cmd("apply_import", *workspace(l.ID).Selected)
	apply.ImportID = imp.ID
	apply.Revision = imp.Revision
	apply.Reviewed = true
	_, e = r.Command(ctx, a, 1, apply)
	must(e)
	t.Logf("13000-row review and atomic apply: %s", time.Since(start))
	var count int
	must(db.QueryRow(`SELECT count(*) FROM locations.points WHERE list_id=$1`, l.ID).Scan(&count))
	if count != 13002 {
		t.Fatal("Large import incomplete", count)
	}
	_, e = db.Exec(`ANALYZE locations.points`)
	must(e)
	tx, e := db.BeginTx(ctx, nil)
	must(e)
	scope := proximity.Scope{IDs: []int64{l.ID}}
	must(tx.QueryRow(`SELECT snapshot_id FROM rfp_coverage.import`).Scan(&scope.Snapshot))
	points := []proximity.InputPoint{}
	for i := 0; i < 2500; i++ {
		points = append(points, proximity.InputPoint{ID: int64(i + 1), Latitude: 25 + float64(i/200)*.6, Longitude: -125 + float64(i%200)*.3})
	}
	start = time.Now()
	matches, e := lookupProximityTx(ctx, tx, "coverage", scope, points, 1, true)
	must(e)
	if len(matches) != 2500 {
		t.Fatal("Native targets unavailable downstream")
	}
	t.Logf("Native 2500 boards /13002 targets: %s", time.Since(start))
	must(tx.Rollback())
	var audits int
	must(db.QueryRow(`SELECT count(*) FROM record_audit.events WHERE relation LIKE 'locations.%' AND actor_id=$1 AND actor_kind='user'`, a.ID).Scan(&audits))
	if audits < 13000 {
		t.Fatal("Missing per-record actor history", audits)
	}
	raw, _ = json.Marshal(d)
	if strings.Contains(string(raw), "storage_key") {
		t.Fatal("Private storage exposed")
	}
	if _, e = r.Workspace(ctx, models.StaffProfile{ID: a.ID, Role: "vendor"}, 1, locations.Query{Page: 1, PointPage: 1}); e == nil {
		t.Fatal("Vendor account accepted")
	}
	var validation *services.ValidationError
	_ = validation
}
