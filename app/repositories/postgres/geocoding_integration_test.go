package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"gohst/app/grid"
	"gohst/app/integrations/geocodio"
	"gohst/app/locations"
	"gohst/app/models"
	"gohst/app/recordaudit"
	"gohst/app/services"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type geoTestSettings struct {
	mu     sync.Mutex
	values map[string]string
}

func (s *geoTestSettings) Value(_ context.Context, key string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.values[key], nil
}
func (s *geoTestSettings) set(key, value string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.values[key] = value
}
func TestGeocoding(t *testing.T) {
	dsn := os.Getenv("DOA_GEOCODING_TEST_DSN")
	if dsn == "" {
		t.Skip("Run scripts/verify_geocoding.py")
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
		t.Fatal("Disposable database required")
	}
	a := models.StaffProfile{Role: "admin"}
	must(db.QueryRow(`SELECT id,auth_version FROM users WHERE email='map@example.invalid'`).Scan(&a.ID, &a.AuthVersion))
	ctx := recordaudit.WithAccount(context.Background(), a)
	local := NewLocations(db)
	repo := NewGeocoding(db)
	sequence := 0
	requestKey := func() string { sequence++; return fmt.Sprintf("geocoding-verification-%04d", sequence) }
	workspace := func(id int64) locations.Workspace {
		t.Helper()
		d, e := local.Workspace(ctx, a, 1, locations.Query{ListID: id, Page: 1, PointPage: 1, State: "all", PointState: "all"})
		must(e)
		return d
	}
	createList := func(title string) int64 {
		t.Helper()
		r, e := local.Command(ctx, a, 1, locations.Command{Action: "create", Scope: "client", Title: title, Reason: "Prepare coordinate acceptance fixture", RequestKey: requestKey()})
		must(e)
		return r.ListID
	}
	addPoint := func(list int64, number, address, city, country string) int64 {
		t.Helper()
		l := *workspace(list).Selected
		r, e := local.Command(ctx, a, 1, locations.Command{Action: "add_point", ListID: list, Proof: l.Proof, RequestKey: requestKey(), Reason: "Prepare coordinate acceptance point", Point: locations.Input{Name: "Coordinate " + number, Number: number, Address: address, City: city, Country: country, Kind: 2}})
		must(e)
		return r.PointID
	}
	var calls atomic.Int64
	entered := make(chan struct{}, 1)
	var block atomic.Bool
	fixture := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Header.Get("Authorization") != "Bearer fixture-private-geocoding-key" || r.URL.Query().Has("api_key") {
			t.Error("Provider credential contract")
		}
		var input map[string]locations.GeoAddress
		if json.NewDecoder(r.Body).Decode(&input) != nil {
			t.Error("Structured inputs missing")
		}
		if block.Load() {
			select {
			case entered <- struct{}{}:
			default:
			}
			<-r.Context().Done()
			return
		}
		results := map[string]any{}
		for key, address := range input {
			matches := []any{}
			if !strings.Contains(address.Street, "NoMatch") {
				quality, kind := 1.0, "rooftop"
				if strings.Contains(address.Street, "Approx") {
					quality = .6
					kind = "street_center"
				}
				matches = append(matches, map[string]any{"formatted_address": address.Label(), "location": map[string]any{"lat": 40.001, "lng": -75}, "accuracy": quality, "accuracy_type": kind, "source": "Offline municipal fixture", "address_components": map[string]any{"country": address.Country}})
			}
			results[key] = map[string]any{"response": map[string]any{"results": matches}}
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"results": results})
	}))
	defer fixture.Close()
	settings := &geoTestSettings{values: map[string]string{"geocodio_api_key": "fixture-private-geocoding-key", "geocoding_daily_limit": "1000"}}
	provider := &geocodio.Client{Settings: settings, BaseURL: fixture.URL}
	svc := services.NewGeocodingService(repo, provider)
	load := func(id int64) locations.GeoJob {
		t.Helper()
		d, e := svc.Job(ctx, a, 1, id, 1, "all")
		must(e)
		return d
	}
	command := func(j locations.GeoJob, action string) locations.GeoCommand {
		return locations.GeoCommand{Action: action, JobID: j.ID, ListID: j.ListID, Proof: j.List.Proof, Revision: j.Revision, RequestKey: requestKey(), Reason: "Verify reviewed coordinate workflow"}
	}
	prepare := func(list int64) locations.GeoJob {
		t.Helper()
		r, e := svc.Command(ctx, a, 1, locations.GeoCommand{Action: "prepare", ListID: list, Proof: workspace(list).Selected.Proof, Mode: "missing", Country: "US", Reason: "Review missing coordinate scope", RequestKey: requestKey()})
		must(e)
		return load(r.GeocodingJobID)
	}
	start := func(j locations.GeoJob) locations.GeoJob {
		t.Helper()
		_, e := svc.Command(ctx, a, 1, command(j, "start"))
		must(e)
		return load(j.ID)
	}
	choice := func(v locations.GeoItem) locations.GeoChoice {
		i := 0
		return locations.GeoChoice{ItemID: v.ID, Revision: v.Revision, PointProof: v.CurrentProof, GeocodeID: v.GeocodeID, Candidate: &i}
	}
	list := createList("Coordinate enrichment detailed acceptance")
	one := addPoint(list, "G001", "11 Main Street", "Town", "US")
	two := addPoint(list, "G002", "11 Main Street", "Town", "US")
	_ = addPoint(list, "G003", "Approx Street", "Town", "US")
	_ = addPoint(list, "G004", "NoMatch Street", "Town", "US")
	_ = addPoint(list, "G005", "", "", "US")
	_ = addPoint(list, "G006", "12 Other Street", "London", "GB")
	j := prepare(list)
	if j.Total != 6 || j.Eligible != 4 || j.Queries != 3 || j.Skipped != 2 || calls.Load() != 0 {
		t.Fatal("Draft classification/deduplication or purity failed", j.Total, j.Eligible, j.Queries, j.Skipped, calls.Load())
	}
	raw, _ := json.Marshal(j)
	if strings.Contains(string(raw), "fixture-private") || strings.Contains(string(raw), "config_fingerprint") {
		t.Fatal("Secret configuration exposed")
	}
	j = start(j)
	must(svc.ProcessOnce(ctx))
	j = load(j.ID)
	if j.State != "review" || j.Matched != 2 || j.NoMatch != 1 || calls.Load() != 1 {
		t.Fatal("Retained batch result counts", j.State, j.Matched, j.NoMatch, calls.Load())
	}
	if workspace(list).Points[0].Latitude != nil {
		t.Fatal("Lookup implicitly applied coordinates")
	}
	var first, second, approx locations.GeoItem
	for _, v := range j.Items {
		if v.PointID == one {
			first = v
		}
		if v.PointID == two {
			second = v
		}
		if len(v.Candidates) > 0 && v.Candidates[0].Partial {
			approx = v
		}
	}
	if first.GeocodeID == 0 || first.GeocodeID != second.GeocodeID {
		t.Fatal("Repeated addresses did not share immutable result")
	}
	apply := command(j, "apply")
	apply.Choices = []locations.GeoChoice{choice(first)}
	withoutChoice := apply
	withoutChoice.Choices = []locations.GeoChoice{choice(first)}
	withoutChoice.Choices[0].Candidate = nil
	if _, e = svc.Command(ctx, a, 1, withoutChoice); e == nil {
		t.Fatal("Implicit first candidate accepted")
	}
	apply.RequestKey = requestKey()
	r, e := svc.Command(ctx, a, 1, apply)
	must(e)
	if r.Changed != 1 {
		t.Fatal(r)
	}
	_, e = svc.Command(ctx, a, 1, apply)
	must(e)
	d := workspace(list)
	if d.Points[0].GeocodeID == nil || d.Points[0].CoordinateOrigin != "geocodio" || d.Points[0].UpdatedBy == nil || *d.Points[0].UpdatedBy != a.ID {
		t.Fatal("Provider provenance or user attribution missing", d.Points[0])
	}
	// Renaming and sparse imports preserve unchanged coordinate provenance.
	retainedGeo := *d.Points[0].GeocodeID
	rename := locations.Command{Action: "edit_point", ListID: list, Proof: d.Selected.Proof, PointID: one, PointProof: d.Points[0].Proof, Point: locations.PointInput(d.Points[0]), RequestKey: requestKey(), Reason: "Rename without invalidating coordinates"}
	rename.Point.Name = "Renamed coordinate store"
	_, e = local.Command(ctx, a, 1, rename)
	must(e)
	d = workspace(list)
	if d.Points[0].GeocodeID == nil || *d.Points[0].GeocodeID != retainedGeo {
		t.Fatal("Name edit erased coordinate provenance")
	}
	sparse := grid.Book{Format: "csv", Sheets: []grid.Sheet{{Name: "Sparse", Headers: []string{"Name", "Number"}, Rows: [][]string{{"CSV renamed coordinate store", "G001"}}}}}
	draft, e := local.SaveUpload(ctx, a, 1, locations.Command{Action: "upload", ListID: list, Proof: d.Selected.Proof, RequestKey: requestKey(), Reason: "Sparse metadata update"}, models.FlightAsset{Name: "metadata.csv", Digest: strings.Repeat("a", 64), StorageKey: "fixture/private"}, sparse)
	must(e)
	imp, e := local.Import(ctx, a, 1, draft.ImportID, 1)
	must(e)
	_, e = local.Command(ctx, a, 1, locations.Command{Action: "review_import", ListID: list, Proof: d.Selected.Proof, RequestKey: requestKey(), Reason: "Review sparse metadata update", ImportID: imp.ID, Revision: imp.Revision, Mode: "update", Mapping: locations.GuessMapping(sparse.Sheets[0].Headers)})
	must(e)
	imp, e = local.Import(ctx, a, 1, imp.ID, 1)
	must(e)
	_, e = local.Command(ctx, a, 1, locations.Command{Action: "apply_import", ListID: list, Proof: workspace(list).Selected.Proof, RequestKey: requestKey(), Reason: "Apply sparse metadata only", ImportID: imp.ID, Revision: imp.Revision, Reviewed: true})
	must(e)
	d = workspace(list)
	if d.Points[0].GeocodeID == nil || *d.Points[0].GeocodeID != retainedGeo || d.Points[0].Latitude == nil || d.Points[0].Address != "11 Main Street" {
		t.Fatal("Sparse import erased coordinates or provenance", d.Points[0])
	}
	j = load(j.ID)
	for _, v := range j.Items {
		if v.PointID == two {
			second = v
		}
		if len(v.Candidates) > 0 && v.Candidates[0].Partial {
			approx = v
		}
	}
	apply = command(j, "apply")
	apply.Choices = []locations.GeoChoice{choice(second), choice(approx)}
	if _, e = svc.Command(ctx, a, 1, apply); e == nil {
		t.Fatal("Approximate result applied without confirmation")
	}
	apply.ApproximateAck = true
	r, e = svc.Command(ctx, a, 1, apply)
	must(e)
	if r.Changed != 2 {
		t.Fatal("Remaining point proofs invalidated by unrelated application", r)
	}
	// Manual edits clear provider provenance; a later lookup cannot overwrite an edited point.
	d = workspace(list)
	p := d.Points[0]
	manual := locations.Command{Action: "edit_point", ListID: list, Proof: d.Selected.Proof, PointID: p.ID, PointProof: p.Proof, Point: locations.PointInput(p), RequestKey: requestKey(), Reason: "Manual correction clears obsolete provider reference"}
	manual.Point.City = "Revised town"
	_, e = local.Command(ctx, a, 1, manual)
	must(e)
	d = workspace(list)
	if d.Points[0].GeocodeID != nil || d.Points[0].CoordinateOrigin != "manual" {
		t.Fatal("Manual edit retained misleading provider reference")
	}
	staleList := createList("Stale coordinate address acceptance")
	stalePoint := addPoint(staleList, "ST1", "11 Main Street", "Town", "US")
	staleJob := start(prepare(staleList))
	must(svc.ProcessOnce(ctx))
	staleJob = load(staleJob.ID)
	oldChoice := choice(staleJob.Items[0])
	d = workspace(staleList)
	p = d.Points[0]
	_, e = local.Command(ctx, a, 1, locations.Command{Action: "edit_point", ListID: staleList, Proof: d.Selected.Proof, PointID: stalePoint, PointProof: p.Proof, Point: locations.Input{Name: p.Name, Number: p.Number, Address: "Changed Street", City: p.City, Country: p.Country, Kind: p.Kind}, RequestKey: requestKey(), Reason: "Edit address after lookup"})
	must(e)
	staleJob = load(staleJob.ID)
	if !staleJob.Items[0].Stale {
		t.Fatal("Changed address not diagnosed")
	}
	staleApply := command(staleJob, "apply")
	staleApply.Choices = []locations.GeoChoice{oldChoice}
	if _, e = svc.Command(ctx, a, 1, staleApply); e == nil {
		t.Fatal("Stale provider coordinates overwrote an edited address")
	}
	filtered, e := svc.Job(ctx, a, 1, staleJob.ID, 1, "stale")
	must(e)
	if filtered.ItemTotal != 1 {
		t.Fatal("Stale filter failed")
	}
	// A failed database write rolls back every point and decision in the batch.
	atomicList := createList("Atomic coordinate application acceptance")
	addPoint(atomicList, "OK-FIRST", "11 Main Street", "Town", "US")
	addPoint(atomicList, "FAIL-SECOND", "11 Main Street", "Town", "US")
	atomicJob := start(prepare(atomicList))
	must(svc.ProcessOnce(ctx))
	atomicJob = load(atomicJob.ID)
	_, e = db.Exec(`CREATE FUNCTION locations.geocoding_test_failure()RETURNS trigger LANGUAGE plpgsql AS $$BEGIN IF NEW.number='FAIL-SECOND' THEN RAISE EXCEPTION 'Injected coordinate audit failure';END IF;RETURN NEW;END$$;CREATE TRIGGER geocoding_test_failure AFTER UPDATE ON locations.points FOR EACH ROW EXECUTE FUNCTION locations.geocoding_test_failure()`)
	must(e)
	atomicApply := command(atomicJob, "apply")
	for _, v := range atomicJob.Items {
		atomicApply.Choices = append(atomicApply.Choices, choice(v))
	}
	if _, e = svc.Command(ctx, a, 1, atomicApply); e == nil {
		t.Fatal("Injected failure ignored")
	}
	for _, v := range workspace(atomicList).Points {
		if v.Latitude != nil {
			t.Fatal("Partial coordinate application escaped rollback")
		}
	}
	if load(atomicJob.ID).Applied != 0 {
		t.Fatal("Failed apply finalized a decision")
	}
	_, e = db.Exec(`DROP TRIGGER geocoding_test_failure ON locations.points;DROP FUNCTION locations.geocoding_test_failure()`)
	must(e)
	// Daily reservations are bounded, then resume explicitly without repeating completed work.
	quotaList := createList("Quota coordinate acceptance")
	addPoint(quotaList, "Q1", "Quota A Street", "Town", "US")
	addPoint(quotaList, "Q2", "Quota B Street", "Town", "US")
	page, e := svc.Page(ctx, a, 1, quotaList, 0, 1)
	must(e)
	settings.set("geocoding_daily_limit", fmt.Sprint(page.UsedToday+1))
	quotaJob := start(prepare(quotaList))
	beforeCalls := calls.Load()
	must(svc.ProcessOnce(ctx))
	must(svc.ProcessOnce(ctx))
	quotaJob = load(quotaJob.ID)
	if quotaJob.State != "paused" || quotaJob.Processed != 1 || calls.Load() != beforeCalls+1 {
		t.Fatal("Daily quota was exceeded or hidden", quotaJob.State, quotaJob.Processed, calls.Load())
	}
	settings.set("geocoding_daily_limit", "1000")
	retry := command(quotaJob, "retry")
	if _, e = svc.Command(ctx, a, 1, retry); e == nil {
		t.Fatal("Retry lacked acknowledgement")
	}
	retry.RetryAck = true
	_, e = svc.Command(ctx, a, 1, retry)
	must(e)
	must(svc.ProcessOnce(ctx))
	if load(quotaJob.ID).Processed != 2 || calls.Load() != beforeCalls+2 {
		t.Fatal("Retry repeated completed results")
	}
	// Fenced leases reserve once across workers; interrupted requests become uncertain.
	crashList := createList("Crash coordinate acceptance")
	addPoint(crashList, "CR1", "Crash A Street", "Town", "US")
	crashJob := start(prepare(crashList))
	cfg, e := provider.Config(ctx)
	must(e)
	type claimResult struct {
		w locations.GeoWork
		e error
	}
	claimed := make(chan claimResult, 2)
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); w, e := repo.Claim(ctx, cfg); claimed <- claimResult{w, e} }()
	}
	wg.Wait()
	close(claimed)
	var old locations.GeoWork
	count := 0
	for c := range claimed {
		must(c.e)
		if c.w.Job.ID > 0 {
			count++
			old = c.w
		}
	}
	if count != 1 {
		t.Fatal("Concurrent worker double dispatch", count)
	}
	_, e = db.Exec(`UPDATE locations.geocoding_jobs SET lease_until=clock_timestamp()-interval '1 second' WHERE id=$1`, crashJob.ID)
	must(e)
	_, e = repo.Claim(ctx, cfg)
	must(e)
	crashJob = load(crashJob.ID)
	if crashJob.State != "paused" || crashJob.Uncertain != 1 {
		t.Fatal("Expired dispatch automatically retried", crashJob.State, crashJob.Uncertain)
	}
	if e = repo.Finish(ctx, old, []locations.GeoAnswer{{Key: old.Queries[0].Key, Status: "no_match"}}); e == nil {
		t.Fatal("Expired worker persisted unfenced output")
	}
	_, e = svc.Command(ctx, a, 1, command(crashJob, "cancel"))
	must(e)
	// Cancellation interrupts active HTTP and never applies or automatically repeats a result.
	cancelList := createList("Cancellation coordinate acceptance")
	addPoint(cancelList, "C1", "Cancellation Street", "Town", "US")
	cancelJob := start(prepare(cancelList))
	block.Store(true)
	finished := make(chan error, 1)
	go func() { finished <- svc.ProcessOnce(ctx) }()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("Lookup did not enter provider fixture")
	}
	_, e = svc.Command(ctx, a, 1, command(load(cancelJob.ID), "cancel"))
	must(e)
	select {
	case e = <-finished:
		must(e)
	case <-time.After(4 * time.Second):
		t.Fatal("Cancellation did not interrupt active HTTP")
	}
	block.Store(false)
	cancelJob = load(cancelJob.ID)
	if cancelJob.State != "cancelled" || workspace(cancelList).Points[0].Latitude != nil {
		t.Fatal("Cancelled lookup changed coordinates")
	}
	beforeCalls = calls.Load()
	must(svc.ProcessOnce(ctx))
	if calls.Load() != beforeCalls {
		t.Fatal("Cancelled request repeated")
	}
	// Changed provider configuration pauses dispatch without sending the old address batch.
	configList := createList("Changed configuration acceptance")
	addPoint(configList, "CFG1", "Configuration Street", "Town", "US")
	configJob := start(prepare(configList))
	settings.set("geocodio_api_key", "rotated-fixture-key")
	must(svc.ProcessOnce(ctx))
	if load(configJob.ID).State != "paused" || calls.Load() != beforeCalls {
		t.Fatal("Changed credential configuration dispatched")
	}
	settings.set("geocodio_api_key", "fixture-private-geocoding-key")
	// Archived campaigns stop dispatch and still allow cancellation of queued work.
	archivedList := createList("Archived campaign coordinate acceptance")
	addPoint(archivedList, "ARCH1", "Archived Campaign Street", "Town", "US")
	archivedJob := start(prepare(archivedList))
	beforeCalls = calls.Load()
	_, e = db.Exec(`UPDATE readmodel.campaigns SET row_status=0 WHERE id=1 AND snapshot_id=(SELECT snapshot_id FROM legacy.current_snapshot)`)
	must(e)
	must(svc.ProcessOnce(ctx))
	archivedJob = load(archivedJob.ID)
	if archivedJob.State != "paused" || calls.Load() != beforeCalls {
		t.Fatal("Archived campaign dispatched")
	}
	_, e = svc.Command(ctx, a, 1, command(archivedJob, "cancel"))
	must(e)
	_, e = db.Exec(`UPDATE readmodel.campaigns SET row_status=1 WHERE id=1 AND snapshot_id=(SELECT snapshot_id FROM legacy.current_snapshot)`)
	must(e)
	// Shared application is explicit and preserves independent client copies.
	sharedList := createList("Shared coordinate scope acceptance")
	sharedPoint := addPoint(sharedList, "SH1", "Shared Street", "Town", "US")
	sharedMeta := *workspace(sharedList).Selected
	_, e = local.Command(ctx, a, 1, locations.Command{Action: "edit", ListID: sharedList, Proof: sharedMeta.Proof, Scope: "shared", Title: "Shared coordinate scope acceptance", SharedAck: true, RequestKey: requestKey(), Reason: "Classify shared scope"})
	must(e)
	sharedJob := start(prepare(sharedList))
	must(svc.ProcessOnce(ctx))
	sharedJob = load(sharedJob.ID)
	sharedApply := command(sharedJob, "apply")
	sharedApply.Choices = []locations.GeoChoice{choice(sharedJob.Items[0])}
	if _, e = svc.Command(ctx, a, 1, sharedApply); e == nil {
		t.Fatal("Shared coordinates changed without acknowledgement")
	}
	sharedApply.SharedAck = true
	_, e = svc.Command(ctx, a, 1, sharedApply)
	must(e)
	sourceMeta := *workspace(sharedList).Selected
	copyResult, e := local.Command(ctx, a, 1, locations.Command{Action: "copy", ListID: sharedList, Proof: sourceMeta.Proof, RequestKey: requestKey(), Reason: "Copy reviewed shared coordinates for client"})
	must(e)
	copied := workspace(copyResult.ListID)
	if len(copied.Points) != 1 || copied.Points[0].GeocodeID == nil || copied.Points[0].ID == sharedPoint {
		t.Fatal("Client copy lost provider provenance or point identity")
	}
	// Lazy source promotion preserves unknown creation metadata and raw originals.
	_, e = db.Exec(`INSERT INTO rfp_coverage.source(snapshot_id,source_table,source_id,data)SELECT snapshot_id,'location',777889,jsonb_build_object('locationListId',1,'locationName','Legacy source coordinate point','locationNumber','LEG-GEO-1','address','Legacy Main Street','city','Town','country','US','latitude','','longitude','','rowStatus',1)FROM rfp_coverage.import`)
	must(e)
	var original string
	must(db.QueryRow(`SELECT data::text FROM rfp_coverage.source WHERE source_table='location' AND source_id=777889`).Scan(&original))
	legacyJob := start(prepare(1))
	must(svc.ProcessOnce(ctx))
	legacyJob = load(legacyJob.ID)
	var legacyItem locations.GeoItem
	for _, v := range legacyJob.Items {
		if v.PointID == 777889 {
			legacyItem = v
		}
	}
	legacyApply := command(legacyJob, "apply")
	legacyApply.Choices = []locations.GeoChoice{choice(legacyItem)}
	_, e = svc.Command(ctx, a, 1, legacyApply)
	must(e)
	legacyPoints := workspace(1).Points
	var promoted locations.Point
	for _, p := range legacyPoints {
		if p.ID == 777889 {
			promoted = p
		}
	}
	if promoted.CreatedAt != nil || promoted.CreatedBy != nil || promoted.UpdatedBy == nil || *promoted.UpdatedBy != a.ID {
		t.Fatal("Source lifecycle attribution changed", promoted.ID)
	}
	var sourceIntact bool
	must(db.QueryRow(`SELECT source_data=(SELECT data FROM rfp_coverage.source WHERE source_table='location' AND source_id=777889) FROM locations.points WHERE id=777889`).Scan(&sourceIntact))
	if !sourceIntact {
		t.Fatal("Source point was rewritten")
	}
	_ = original

	// Source capture drift blocks an otherwise valid retained result.
	driftList := createList("Source drift coordinate acceptance")
	addPoint(driftList, "D1", "Drift Street", "Town", "US")
	driftJob := start(prepare(driftList))
	must(svc.ProcessOnce(ctx))
	var previous, next int64
	must(db.QueryRow(`SELECT snapshot_id FROM rfp_coverage.import`).Scan(&previous))
	must(db.QueryRow(`INSERT INTO rfp_coverage.snapshots(digest,captured_at,metadata,counts)VALUES(repeat('f',64),clock_timestamp(),'{}','{}')RETURNING id`).Scan(&next))
	_, e = db.Exec(`UPDATE rfp_coverage.import SET snapshot_id=$1`, next)
	must(e)
	driftJob = load(driftJob.ID)
	driftApply := command(driftJob, "apply")
	driftApply.Choices = []locations.GeoChoice{choice(driftJob.Items[0])}
	if _, e = svc.Command(ctx, a, 1, driftApply); e == nil {
		t.Fatal("Changed source accepted old provider output")
	}
	_, e = db.Exec(`UPDATE rfp_coverage.import SET snapshot_id=$1`, previous)
	must(e)
	// Deactivated initiating accounts cannot authorize a queued dispatch.
	authList := createList("Revoked account coordinate acceptance")
	addPoint(authList, "A1", "Account Street", "Town", "US")
	authJob := start(prepare(authList))
	beforeCalls = calls.Load()
	_, e = db.Exec(`UPDATE users SET active=false WHERE id=$1`, a.ID)
	must(e)
	must(svc.ProcessOnce(ctx))
	var authState string
	must(db.QueryRow(`SELECT state FROM locations.geocoding_jobs WHERE id=$1`, authJob.ID).Scan(&authState))
	if authState != "paused" || calls.Load() != beforeCalls {
		t.Fatal("Revoked account dispatched provider request")
	}
	_, e = db.Exec(`UPDATE users SET active=true WHERE id=$1`, a.ID)
	must(e)
	must(db.QueryRow(`SELECT auth_version FROM users WHERE id=$1`, a.ID).Scan(&a.AuthVersion))
	ctx = recordaudit.WithAccount(context.Background(), a)
	// National missing-location drafts are set based and page only 50 full rows.
	national := createList("National coordinate draft performance")
	seedTx, e := beginTrackedTx(ctx, db, nil, a, "geocoding.national_fixture")
	must(e)
	_, e = seedTx.ExecContext(ctx, `INSERT INTO locations.points(list_id,name,number,address,city,country,kind,identity_key)SELECT $1,'National coordinate '||i,'NATIONAL-GEO-'||i,(i%1000)::text||' National Street','Town','US',2,'number:national-geo-'||i FROM generate_series(1,13000)i`, national)
	must(e)
	must(seedTx.Commit())
	beforeCalls = calls.Load()
	started := time.Now()
	nationalJob := prepare(national)
	prepareDuration := time.Since(started)
	if nationalJob.Total != 13000 || nationalJob.Queries != 1000 || len(nationalJob.Items) != 50 || calls.Load() != beforeCalls {
		t.Fatal("National scope incomplete, unbounded or dispatched automatically", nationalJob.Total, nationalJob.Queries, len(nationalJob.Items))
	}
	t.Logf("National draft: 13000 points /1000 deduplicated lookups /50-row review: %s", prepareDuration)
	var tracked int
	must(db.QueryRow(`SELECT count(*) FROM record_audit.events WHERE relation='locations.points' AND actor_id=$1 AND after_state->>'coordinate_origin'='geocodio'`, a.ID).Scan(&tracked))
	if tracked < 3 {
		t.Fatal("Per-point application history missing", tracked)
	}
	os.MkdirAll("../../../tmp/geocoding-qa", 0755)
	report := map[string]any{"draft_does_not_call_provider": true, "national_draft_points": 13000, "national_draft_distinct_queries": 1000, "national_draft_rows_returned": 50, "national_draft_ms": float64(prepareDuration.Microseconds()) / 1000, "repeated_addresses_share_queries": true, "explicit_candidate_application": true, "missing_candidate_rejected": true, "approximate_acknowledgement": true, "private_credentials_not_exposed": true, "manual_edits_clear_provenance": true, "name_edits_and_sparse_imports_retain_provenance": true, "shared_ack_and_client_copy": true, "source_promotion_creation_unknowns": true, "source_drift_rejected": true, "revoked_actor_pauses_dispatch": true, "stale_point_rejected": true, "atomic_audit_failure_rollback": true, "quota_then_explicit_resume": true, "concurrent_worker_exclusion": true, "crash_uncertainty_no_automatic_retry": true, "late_worker_fenced": true, "active_http_cancellation": true, "archived_campaign_pauses_and_can_cancel": true, "changed_configuration_pauses": true, "per_record_user_history": true, "provider_calls_fixture_only": calls.Load()}
	must(os.WriteFile("../../../tmp/geocoding-qa/database.json", locations.JSON(report), 0644))
	t.Log(report)
}
