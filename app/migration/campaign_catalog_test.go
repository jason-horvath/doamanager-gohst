package migration

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCommercialCatalogImport(t *testing.T) {
	dsn := os.Getenv("DOA_COMMERCIAL_TEST_DSN")
	if dsn == "" {
		t.Skip("run scripts/verify_commercial.py")
	}
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	var database string
	must(db.QueryRow(`SELECT current_database()`).Scan(&database))
	if !strings.HasPrefix(database, "doamanager_slice_test_") {
		t.Fatal("disposable database required")
	}
	var initialCore int64
	must(db.QueryRow(`SELECT snapshot_id FROM legacy.current_snapshot`).Scan(&initialCore))
	columns := map[string][]Column{}
	for _, table := range CampaignCatalogTables {
		columns[table] = []Column{{Name: "id", Type: "int"}, {Name: "content", Type: "varchar(255)"}}
	}
	capture := time.Now().UTC().Add(time.Hour)
	archive := func(at time.Time, alter string, empty bool) string {
		t.Helper()
		var buffer bytes.Buffer
		enc := json.NewEncoder(&buffer)
		must(enc.Encode(Header{Kind: "header", Version: 1, Source: "doa_manager_campaign_catalog", CapturedAt: at, Columns: columns}))
		for _, table := range CampaignCatalogTables {
			count := int64(0)
			if !empty {
				data := json.RawMessage(`{"id":1,"content":"Opaque source value"}`)
				if alter == "missing-column" && table == "team" {
					data = json.RawMessage(`{"id":1}`)
				}
				must(enc.Encode(record{Kind: "row", Table: table, Data: data}))
				count = 1
			}
			if alter == "wrong-count" && table == "team" {
				count++
			}
			must(enc.Encode(record{Kind: "table_end", Table: table, Count: count}))
		}
		if alter != "truncated" {
			must(enc.Encode(record{Kind: "complete"}))
		}
		if alter == "trailing" {
			must(enc.Encode(record{Kind: "complete"}))
		}
		path := filepath.Join(t.TempDir(), "catalog.ndjson")
		must(os.WriteFile(path, buffer.Bytes(), 0600))
		return path
	}
	ctx := context.Background()
	path := archive(capture, "", false)
	imported, err := ImportCampaignCatalog(ctx, db, path)
	must(err)
	for _, table := range CampaignCatalogTables {
		if imported.Counts[table] != 1 {
			t.Fatal("incomplete catalog", imported.Counts)
		}
	}
	replay, err := ImportCampaignCatalog(ctx, db, path)
	must(err)
	if !replay.Existing || replay.SnapshotID != imported.SnapshotID {
		t.Fatal("non-idempotent import")
	}
	for _, alteration := range []string{"wrong-count", "missing-column", "truncated", "trailing"} {
		if _, err := ImportCampaignCatalog(ctx, db, archive(capture.Add(time.Minute), alteration, false)); err == nil {
			t.Fatal("malformed catalog accepted", alteration)
		}
	}
	var active, rows int64
	must(db.QueryRow(`SELECT snapshot_id FROM campaign_catalog.import`).Scan(&active))
	must(db.QueryRow(`SELECT count(*) FROM campaign_catalog.source WHERE snapshot_id=$1`, active).Scan(&rows))
	if active != imported.SnapshotID || rows != 3 {
		t.Fatal("failed import changed active catalog", active, rows)
	}
	if _, err := ImportCampaignCatalog(ctx, db, archive(capture.Add(-time.Minute), "", false)); err == nil {
		t.Fatal("older catalog replaced current")
	}
	empty, err := ImportCampaignCatalog(ctx, db, archive(capture.Add(2*time.Minute), "", true))
	must(err)
	if len(empty.Counts) != 3 {
		t.Fatal("empty tables lost")
	}
	for _, n := range empty.Counts {
		if n != 0 {
			t.Fatal("empty inventory fabricated")
		}
	}
	var core int64
	must(db.QueryRow(`SELECT snapshot_id FROM legacy.current_snapshot`).Scan(&core))
	if core != initialCore {
		t.Fatal("catalog import switched core snapshot")
	}
	t.Log("Verified complete/zero-row reference catalogs, retry, column/count/truncation/trailing-data rollback and independent source scope")
}
