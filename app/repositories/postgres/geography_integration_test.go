package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"gohst/app/models"
	"gohst/app/recordaudit"
	"gohst/app/services"
	"os"
	"strings"
	"testing"
)

func TestGeography(t *testing.T) {
	dsn := os.Getenv("DOA_GEOGRAPHY_TEST_DSN")
	if dsn == "" {
		t.Skip("run scripts/verify_geography.py")
	}
	db, e := sql.Open("postgres", dsn)
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	var name string
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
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
	must(db.QueryRow(`INSERT INTO geodata.snapshots(digest,source,captured_at,metadata,counts)VALUES(repeat('d',64),'doa_map_data',clock_timestamp(),'{}','{}')RETURNING id`).Scan(&snap))
	record := func(table, key string, data any, wkt string) {
		t.Helper()
		raw, e := json.Marshal(data)
		must(e)
		if wkt == "" {
			exec(`INSERT INTO geodata.records(snapshot_id,source_table,source_key,data)VALUES($1,$2,$3,$4)`, snap, table, key, raw)
		} else {
			exec(`INSERT INTO geodata.records(snapshot_id,source_table,source_key,data,shape,shape_sha256,shape_order)SELECT $1,'geo_area',$2,jsonb_set($3::jsonb,'{display_json}',ST_AsGeoJSON(g)::jsonb),g,encode(sha256(ST_AsBinary(g,'NDR')),'hex'),1 FROM(SELECT ST_GeomFromText($4,4326)g)x`, snap, key, raw, wkt)
		}
	}
	record("geo_dataset", "1", map[string]any{"id": 1, "dataset_key": strings.Repeat("d", 64), "status": "ready"}, "")
	shapes := []struct{ code, wkt string }{
		{"00101", "POLYGON((-75 40,-74.9 40,-74.9 40.1,-75 40.1,-75 40),(-74.97 40.03,-74.97 40.07,-74.93 40.07,-74.93 40.03,-74.97 40.03))"},
		{"00102", "POLYGON((-74.9 40,-74.8 40,-74.8 40.1,-74.9 40.1,-74.9 40))"},
		{"00103", "POLYGON((-74.89 40.11,-74.88 40.11,-74.88 40.12,-74.89 40.12,-74.89 40.11))"},
		{"00104", "POLYGON((-73 40,-72.9 40,-72.9 40.1,-73 40.1,-73 40))"},
		{"00105", "MULTIPOLYGON(((-75.2 40,-75.1 40,-75.1 40.1,-75.2 40.1,-75.2 40)),((-75.3 40.2,-75.2 40.2,-75.2 40.3,-75.3 40.3,-75.3 40.2)))"},
		{"00106", "POLYGON((-75 40,-74.9 40.1,-74.9 40,-75 40.1,-75 40))"},
	}
	for i, s := range shapes {
		record("geo_area", s.code, map[string]any{"id": i + 1, "dataset_id": 1, "kind": "zip", "code": s.code, "name": "ZIP " + s.code, "display_json": json.RawMessage(`null`)}, s.wkt)
	}
	record("geo_import_issue", "00106", map[string]any{"dataset_id": 1, "kind": "zip", "code": "00106", "message": "Invalid fixture polygon"}, "")
	record("zipcode_demo_data", "1", map[string]any{"id": 1, "zip": 101, "totalPopTotalpopulation": 1000}, "")
	record("zip_coord", "1", map[string]any{"id": 1, "ZIP": "00101", "PONAME": "Fixture", "geometry": "private full legacy geometry"}, "")
	record("company", "1", map[string]any{"id": 1, "zip": "00101", "privateKey": "must never enter API"}, "")
	exec(`INSERT INTO geodata.records(snapshot_id,source_table,source_key,data,shape,shape_sha256,shape_order)SELECT $1,'geo_area','county-'||i,jsonb_build_object('id',1000+i,'dataset_id',1,'kind','county','code',i::text,'name','County '||i,'display_json',ST_AsGeoJSON(g)::jsonb),g,encode(sha256(ST_AsBinary(g,'NDR')),'hex'),1 FROM generate_series(1,205)i CROSS JOIN LATERAL(SELECT ST_MakeEnvelope(-75,40,-74.9,40.1,4326)g)x`, snap)
	record("geo_area", "market", map[string]any{"id": 999, "dataset_id": 1, "kind": "market", "code": "TEST", "name": "Fixture market", "display_json": json.RawMessage(`{"type":"Polygon","coordinates":[[[-75,40],[-74.9,40],[-74.9,40.1],[-75,40.1],[-75,40]]]}`)}, "POLYGON((-75 40,-74.9 40,-74.9 40.1,-75 40.1,-75 40))")
	record("geo_membership", "1", map[string]any{"dataset_id": 1, "market_code": "TEST", "area_kind": "county", "area_code": "1"}, "")
	exec(`INSERT INTO geodata.publication(id,snapshot_id,dataset_id,source_publication)VALUES(true,$1,1,'{}')ON CONFLICT(id)DO UPDATE SET snapshot_id=excluded.snapshot_id,dataset_id=excluded.dataset_id,revision=geodata.publication.revision+1`, snap)

	// Dateline islands must match two independent viewport envelopes, rather
	// than a collection bounding box that spans the entire world.
	record("geo_area", "dateline", map[string]any{"id": 777, "dataset_id": 1, "kind": "zip", "code": "00107", "name": "Dateline islands", "display_json": json.RawMessage(`null`)}, "MULTIPOLYGON(((179.8 40,180 40,180 40.1,179.8 40.1,179.8 40)),((-180 40,-179.8 40,-179.8 40.1,-180 40.1,-180 40)))")
	svc := services.NewGeographyService(NewGeography(db))
	status, e := svc.Status(ctx, a, 1)
	must(e)
	if status.SnapshotID != snap || len(status.Versions) != 1 || status.Versions[0].Counts["zip"] != 7 {
		t.Fatalf("status %+v", status)
	}
	base := models.GeographyQuery{SnapshotID: snap, DatasetID: 1, Kind: "zip", Mode: "shapes", Codes: []string{"00101"}, BorderMiles: 2}
	get := func(q models.GeographyQuery) models.GeographyResult {
		t.Helper()
		d, e := svc.Query(ctx, a, 1, q)
		must(e)
		return d
	}
	d := get(base)
	if d.Shown != 1 || !strings.Contains(string(d.Features[0].Geometry), "-74.97") {
		t.Fatal("lost polygon hole", d)
	}
	q := base
	q.Mode = "neighbors"
	q.Bounds = &models.GeographyBounds{West: 0, South: 0, East: 1, North: 1}
	d = get(q)
	if len(d.Features) != 2 || d.Features[0].Properties.Code != "00102" || *d.Features[0].Properties.DistanceMiles != 0 {
		t.Fatalf("neighbors must follow polygons independently of viewport %+v", d)
	}
	q.BorderMiles = 0
	d = get(q)
	if d.Shown != 1 {
		t.Fatalf("touching polygons must match at zero miles %+v", d)
	}
	q = base
	q.Mode = "union"
	q.Codes = []string{"00101", "00102", "00105"}
	d = get(q)
	if d.Shown != 1 || !strings.Contains(string(d.Features[0].Geometry), "MultiPolygon") {
		t.Fatal("combined areas lost islands", d)
	}
	for _, point := range []struct {
		lat, lon float64
		expected string
		codes    int
	}{{40.02, -74.98, "inside", 1}, {40.05, -75, "inside", 1}, {40.05, -74.95, "outside", 0}, {40.02, -75.001, "outside", 0}} {
		q = base
		q.Mode = "classify"
		q.BorderMiles = 0
		q.Latitude = &point.lat
		q.Longitude = &point.lon
		d = get(q)
		if d.Classification.Class != point.expected || len(d.Classification.InsideCodes) != point.codes {
			t.Fatalf("containment/hole/edge %+v: %+v", point, d.Classification)
		}
	}
	lat, lon := 40.02, -75.001
	q = base
	q.Mode = "classify"
	q.Latitude = &lat
	q.Longitude = &lon
	q.BorderMiles = 1
	d = get(q)
	if d.Classification.Class != "border" || d.Classification.DistanceMiles <= 0 {
		t.Fatal("geodetic border distance", d)
	}
	q = base
	q.Codes = []string{"00101", "99999"}
	d = get(q)
	if d.Shown != 0 || len(d.Missing) != 1 {
		t.Fatal("partial target must not look complete", d)
	}
	q = base
	q.Codes = []string{"00106"}
	d = get(q)
	if len(d.Missing) != 1 {
		t.Fatal("invalid geometry silently used", d)
	}
	q = base
	q.Codes = nil
	q.Kind = "county"
	q.Bounds = &models.GeographyBounds{West: -75.01, South: 39.99, East: -74.8, North: 40.2}
	d = get(q)
	if d.Shown != 200 || d.Matched != 205 || d.NextOffset == nil || *d.NextOffset != 200 {
		t.Fatal("bounded viewport pagination", d)
	}
	q.Offset = 200
	d = get(q)
	if d.Shown != 5 || d.Limited {
		t.Fatal("last page", d)
	}
	q = base
	q.Kind = "market"
	q.Codes = []string{"TEST"}
	q.Mode = "memberships"
	d = get(q)
	if len(d.Memberships) != 1 || d.Memberships[0].AreaKind != "county" {
		t.Fatal("membership provenance", d)
	}
	q = base
	q.Mode = "facts"
	d = get(q)
	if len(d.Facts) != 2 {
		t.Fatal("leading zero demographic lookup", d)
	}
	raw, _ := json.Marshal(d)
	if strings.Contains(string(raw), "privateKey") || strings.Contains(string(raw), "geometry") || strings.Contains(string(raw), "company") {
		t.Fatal("private source data exposed")
	}

	q = base
	q.Mode = "catalog"
	q.Kind = "market"
	q.Codes = nil
	d = get(q)
	if len(d.Areas) != 1 || d.Areas[0].Code != "TEST" {
		t.Fatal("bounded market catalog", d)
	}
	q = base
	q.Codes = nil
	q.Bounds = &models.GeographyBounds{West: 170, East: -170, South: 39, North: 41}
	d = get(q)
	if d.Matched != 1 || d.Features[0].Properties.Code != "00107" {
		t.Fatal("antimeridian viewport", d)
	}
	q = base
	q.Mode = "issues"
	d = get(q)
	if len(d.Issues) != 1 {
		t.Fatal("source issues missing", d)
	}
	if _, e = svc.Query(ctx, models.StaffProfile{ID: a.ID, Role: "vendor"}, 1, base); !errors.Is(e, services.ErrForbidden) {
		t.Fatal("vendor access", e)
	}
	stale := a
	stale.AuthVersion++
	if _, e = svc.Query(ctx, stale, 1, base); !errors.Is(e, services.ErrForbidden) {
		t.Fatal("stale access", e)
	}
	if _, e = svc.Query(ctx, a, 999999, base); !errors.Is(e, services.ErrNotFound) {
		t.Fatal("unknown campaign", e)
	}
	exec(`ANALYZE geodata.records`)

	batch := models.GeographyBatch{SnapshotID: snap, DatasetID: 1, Codes: []string{"00101"}, BorderMiles: 0, Points: []models.GeographyPoint{{ID: 3, Latitude: 40.02, Longitude: -74.98}, {ID: 1, Latitude: 40.05, Longitude: -74.95}, {ID: 2, Latitude: 40.02, Longitude: -73}}}
	matches, e := svc.Classify(ctx, a, 1, batch)
	must(e)
	if len(matches.Points) != 3 || matches.Points[0].ID != 3 || matches.Points[0].Class != "inside" || matches.Points[1].Class != "outside" || matches.Points[2].DistanceMiles != nil {
		t.Fatal("bounded batch/hole/outside/order", matches)
	}
	batch.BorderMiles = 2
	matches, e = svc.Classify(ctx, a, 1, batch)
	must(e)
	if matches.Points[1].Class != "border" || len(matches.Points[1].BorderCodes) != 1 {
		t.Fatal("batch border", matches)
	}
	batch.Codes = append(batch.Codes, "99999")
	matches, e = svc.Classify(ctx, a, 1, batch)
	must(e)
	if len(matches.Missing) != 1 || len(matches.Points) != 0 {
		t.Fatal("partial batch region", matches)
	}
	q = base
	q.Kind = "county"
	q.Codes = nil
	q.Bounds = &models.GeographyBounds{West: -76, South: 39, East: -74, North: 41}
	q.Offset = 10000
	d = get(q)
	if d.Matched != 205 || d.Shown != 0 {
		t.Fatal("empty page lost totals", d)
	}
	q = base
	q.Mode = "facts"
	q.Offset = 10000
	d = get(q)
	if d.Matched != 2 || d.Shown != 0 {
		t.Fatal("empty fact page totals", d)
	}
	q = base
	q.Mode = "issues"
	q.Offset = 10000
	d = get(q)
	if d.Matched != 1 || d.Shown != 0 {
		t.Fatal("empty issue page totals", d)
	}
	q = base
	q.Mode = "memberships"
	q.Kind = "market"
	q.Codes = []string{"TEST"}
	q.Offset = 10000
	d = get(q)
	if d.Matched != 1 || d.Shown != 0 {
		t.Fatal("empty membership page totals", d)
	}
	// Source evidence cannot be edited after import.
	if _, e = db.Exec(`UPDATE geodata.records SET data='{}' WHERE snapshot_id=$1 AND source_table='company'`, snap); e == nil {
		t.Fatal("source mutation allowed")
	}
}
