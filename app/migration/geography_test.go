package migration

import (
	"bytes"
	"compress/gzip"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"
)

func geographyTestWKB(order binary.ByteOrder) []byte {
	var b bytes.Buffer
	flag := byte(0)
	if order == binary.LittleEndian {
		flag = 1
	}
	b.WriteByte(flag)
	binary.Write(&b, order, uint32(3))
	binary.Write(&b, order, uint32(1))
	binary.Write(&b, order, uint32(5))
	for _, p := range [][2]float64{{-75, 40}, {-74.9, 40}, {-74.9, 40.1}, {-75, 40.1}, {-75, 40}} {
		binary.Write(&b, order, p)
	}
	return b.Bytes()
}
func TestGeometryEWKBPreservesBothByteOrders(t *testing.T) {
	for _, order := range []binary.ByteOrder{binary.BigEndian, binary.LittleEndian} {
		source := geographyTestWKB(order)
		encoded, e := geometryEWKB(source, 4326)
		if e != nil {
			t.Fatal(e)
		}
		result, _ := hex.DecodeString(encoded)
		if order.Uint32(result[5:9]) != 4326 || order.Uint32(result[1:5]) != 0x20000003 || !bytes.Equal(result[9:], source[5:]) {
			t.Fatal("geometry coordinates/order changed")
		}
	}
	for _, source := range [][]byte{nil, {1, 3, 0, 0, 0}, {2, 3, 0, 0, 0, 0, 0, 0, 0}, {1, 1, 0, 0, 0, 0, 0, 0, 0}} {
		if _, e := geometryEWKB(source, 4326); e == nil {
			t.Fatal("invalid boundary accepted")
		}
	}
}
func TestGeographyImport(t *testing.T) {
	dsn := os.Getenv("DOA_GEOGRAPHY_TEST_DSN")
	if dsn == "" {
		t.Skip("run scripts/verify_geography.py")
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
	makeArchive := func(captured time.Time, legacy bool, alter string) string {
		t.Helper()
		cols := map[string][]geographyColumn{}
		data := map[string][]map[string]any{}
		for _, table := range []string{"company", "competitorBillboard", "geo_area", "geo_dataset", "geo_import_issue", "geo_membership", "geo_publication", "zip_coord", "zip_coord_backup", "zipcode_demo_data", "zipcode_ethnicity_data", "zipcode_hhi_data"} {
			data[table] = nil
			cols[table] = []geographyColumn{{Name: "id", Primary: json.RawMessage(`true`)}}
		}
		data["geo_area"] = []map[string]any{{"id": 1, "dataset_id": 1, "kind": "zip", "code": "00501", "shape": map[string]any{"srid": 4326, "wkb": base64.StdEncoding.EncodeToString(geographyTestWKB(binary.LittleEndian))}, "display_json": map[string]any{"type": "Polygon", "coordinates": [][2]float64{{-75, 40}}}}}
		data["geo_dataset"] = []map[string]any{{"id": 1, "dataset_key": strings.Repeat("a", 64), "status": "ready", "source_json": map[string]any{"source": "fixture"}}}
		data["geo_publication"] = []map[string]any{{"id": 1, "dataset_id": 1, "published_at": "2026-09-23 15:10:13"}}
		data["zip_coord"] = []map[string]any{{"id": 1, "ZIP": "00501", "geometry": "Retain even rejected legacy geometry"}}
		for table, rows := range data {
			if len(rows) > 0 {
				cols[table] = nil
				for column := range rows[0] {
					primary := json.RawMessage(`false`)
					if column == "id" {
						primary = json.RawMessage(`true`)
					}
					if legacy {
						if column == "id" {
							primary = json.RawMessage(`1`)
						} else {
							primary = json.RawMessage(`0`)
						}
					}
					cols[table] = append(cols[table], geographyColumn{Name: column, Primary: primary})
				}
			}
		}
		counts := map[string]int64{}
		tables := []string{}
		for table, rows := range data {
			counts[table] = int64(len(rows))
			tables = append(tables, table)
		}
		sort.Strings(tables)
		header := geographyHeader{Kind: "header", Version: 1, Source: "doa_map_data", CapturedAt: captured, Columns: cols, Counts: counts}
		if legacy {
			header.Counts = nil
		}
		if alter == "count" {
			header.Counts["geo_area"] = 2
		}
		file, e := os.CreateTemp(t.TempDir(), "geography-*.gz")
		must(e)
		output := gzip.NewWriter(file)
		enc := json.NewEncoder(output)
		must(enc.Encode(header))
		for _, table := range tables {
			for _, row := range data[table] {
				if alter == "srid" && table == "geo_area" {
					row["shape"].(map[string]any)["srid"] = 3857
				}
				key := map[string]any{"id": row["id"]}
				if alter == "key" && table == "geo_area" {
					key["id"] = 2
				}
				must(enc.Encode(map[string]any{"kind": "row", "table": table, "key": key, "data": row}))
			}
			must(enc.Encode(map[string]any{"kind": "table_end", "table": table, "count": counts[table]}))
		}
		if alter != "truncated" {
			must(enc.Encode(map[string]any{"kind": "complete"}))
		}
		must(output.Close())
		must(file.Close())
		return file.Name()
	}
	ctx := context.Background()
	capture := time.Now().UTC()
	file := makeArchive(capture, false, "")
	result, e := ImportGeography(ctx, db, file)
	must(e)
	if result.Existing || len(result.Counts) != 12 || result.Counts["geo_area"] != 1 {
		t.Fatal("complete inventory not imported", result)
	}
	again, e := ImportGeography(ctx, db, file)
	must(e)
	if !again.Existing || again.SnapshotID != result.SnapshotID || len(again.Counts) != 12 {
		t.Fatal("idempotent replay", again)
	}
	var geo, legacy string
	must(db.QueryRow(`SELECT ST_AsText(shape)FROM geodata.records WHERE snapshot_id=$1 AND source_table='geo_area'`, result.SnapshotID).Scan(&geo))
	if !strings.Contains(geo, "-75 40") {
		t.Fatal("axis order", geo)
	}
	must(db.QueryRow(`SELECT data->>'geometry' FROM geodata.records WHERE snapshot_id=$1 AND source_table='zip_coord'`, result.SnapshotID).Scan(&legacy))
	if !strings.Contains(legacy, "rejected") {
		t.Fatal("raw source geometry lost")
	}
	for _, alter := range []string{"count", "srid", "key", "truncated"} {
		_, e = ImportGeography(ctx, db, makeArchive(capture.Add(time.Minute), false, alter))
		if e == nil {
			t.Fatalf("invalid %s archive imported", alter)
		}
	}
	old := makeArchive(capture.Add(-time.Hour), false, "")
	if _, e = ImportGeography(ctx, db, old); e == nil {
		t.Fatal("older capture replaced publication")
	}
	legacyResult, e := ImportGeography(ctx, db, makeArchive(capture.Add(time.Minute), true, ""))
	must(e)
	if len(legacyResult.Counts) != 12 {
		t.Fatal("legacy numeric primary flags/footer counts", legacyResult)
	}
	var snapshots int
	must(db.QueryRow(`SELECT count(*) FROM geodata.snapshots`).Scan(&snapshots))
	if snapshots != 2 {
		t.Fatal("failed imports left records", snapshots)
	}
	if _, e = db.Exec(`UPDATE geodata.snapshots SET counts='{}' WHERE id=$1`, result.SnapshotID); e == nil {
		t.Fatal("snapshot provenance mutable")
	}
	if _, e = ImportGeography(ctx, db, filepath.Join(t.TempDir(), "missing.gz")); !errors.Is(e, os.ErrNotExist) {
		t.Fatal("missing archive", e)
	}
}
