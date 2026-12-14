package migration

import (
	"bufio"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/lib/pq"
)

var GridTables = []string{"grid_wizard_run", "grid_wizard_mapping_template", "grid_wizard_mapping_field", "grid_wizard_value_alias", "lu_advertisingtypeparent", "geopath_demo_category", "billboard_tab_data", "proposal_tab", "lu_spreadsheet_order", "proposal_spreadsheet", "proposalCustomFields", "location"}

func GridExportSQL(columns map[string][]Column, now time.Time) (string, error) {
	if len(columns) != len(GridTables) {
		return "", errors.New("complete image history required")
	}
	for _, table := range GridTables {
		seen := map[string]bool{}
		for _, c := range columns[table] {
			if seen[c.Name] {
				return "", errors.New("duplicate source column")
			}
			seen[c.Name] = true
		}
		if !seen["id"] {
			return "", fmt.Errorf("missing source identity in %s", table)
		}
	}
	return exportSQL(columns, now, 1, "doa_manager_grid", GridTables)
}

// ImportGrid preserves every grid-source and polymorphic ownership row in a separate
// immutable stream. It never switches the active campaign/RFP source snapshot.
func ImportGrid(ctx context.Context, db *sql.DB, path string) (ImportResult, error) {
	result := ImportResult{Counts: map[string]int64{}}
	file, err := os.Open(path)
	if err != nil {
		return result, err
	}
	defer file.Close()
	digest := sha256.New()
	if _, err = io.Copy(digest, file); err != nil {
		return result, err
	}
	checksum := hex.EncodeToString(digest.Sum(nil))
	if _, err = file.Seek(0, 0); err != nil {
		return result, err
	}
	tx, err := beginImportTx(ctx, db, nil)
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(617230470)"); err != nil {
		return result, err
	}
	err = tx.QueryRowContext(ctx, "SELECT id FROM grid_source.snapshots WHERE digest=$1", checksum).Scan(&result.SnapshotID)
	if err == nil {
		result.Existing = true
		return result, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return result, err
	}
	verified := sha256.New()
	scanner := bufio.NewScanner(io.TeeReader(file, verified))
	scanner.Buffer(make([]byte, 65536), 16*1024*1024)
	if !scanner.Scan() {
		return result, errors.New("grid-source snapshot header missing")
	}
	var header Header
	if err = json.Unmarshal(scanner.Bytes(), &header); err != nil || header.Kind != "header" || header.Version != 1 || header.Source != "doa_manager_grid" || header.CapturedAt.IsZero() {
		return result, errors.New("unsupported grid-source snapshot")
	}
	if _, err = GridExportSQL(header.Columns, header.CapturedAt); err != nil {
		return result, err
	}
	var previous time.Time
	err = tx.QueryRowContext(ctx, `SELECT s.captured_at FROM grid_source.snapshots s JOIN grid_source.import i ON i.snapshot_id=s.id`).Scan(&previous)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return result, err
	}
	if err == nil && header.CapturedAt.Before(previous) {
		return result, errors.New("older grid-sources cannot replace the active note stream")
	}
	metadata := string(scanner.Bytes())
	if err = tx.QueryRowContext(ctx, `INSERT INTO grid_source.snapshots(digest,captured_at,metadata,counts) VALUES($1,$2,$3,'{}') RETURNING id`, checksum, header.CapturedAt, metadata).Scan(&result.SnapshotID); err != nil {
		return result, err
	}
	statement, err := tx.PrepareContext(ctx, pq.CopyInSchema("grid_source", "source", "snapshot_id", "source_table", "source_id", "data"))
	if err != nil {
		return result, err
	}
	defer statement.Close()
	index := 0
	complete := false
	for scanner.Scan() {
		if complete {
			return result, errors.New("data after grid-source completion")
		}
		var row record
		if json.Unmarshal(scanner.Bytes(), &row) != nil {
			return result, errors.New("invalid grid-source record")
		}
		switch row.Kind {
		case "row":
			if index >= len(GridTables) || row.Table != GridTables[index] {
				return result, errors.New("grid-source tables out of order")
			}
			var values map[string]json.RawMessage
			if json.Unmarshal(row.Data, &values) != nil || values == nil {
				return result, errors.New("invalid grid-source data")
			}
			if len(values) != len(header.Columns[row.Table]) {
				return result, errors.New("grid-source column inventory mismatch")
			}
			for _, c := range header.Columns[row.Table] {
				if _, ok := values[c.Name]; !ok {
					return result, errors.New("grid-source column missing")
				}
			}
			var sourceID int64
			if json.Unmarshal(values["id"], &sourceID) != nil || sourceID <= 0 {
				return result, errors.New("invalid grid-source source id")
			}
			if _, err = statement.ExecContext(ctx, result.SnapshotID, row.Table, sourceID, string(row.Data)); err != nil {
				return result, err
			}
			result.Counts[row.Table]++
		case "table_end":
			if index >= len(GridTables) || row.Table != GridTables[index] || row.Count != result.Counts[row.Table] {
				return result, errors.New("grid-source count mismatch")
			}
			result.Counts[row.Table] = row.Count
			index++
		case "complete":
			if index != len(GridTables) {
				return result, errors.New("incomplete grid-source inventory")
			}
			complete = true
		default:
			return result, errors.New("unknown grid-source record")
		}
	}
	if err = scanner.Err(); err != nil {
		return result, err
	}
	if !complete {
		return result, errors.New("truncated grid-source snapshot")
	}
	if hex.EncodeToString(verified.Sum(nil)) != checksum {
		return result, errors.New("grid-source snapshot changed during import")
	}
	if _, err = statement.ExecContext(ctx); err != nil {
		return result, err
	}
	if err = statement.Close(); err != nil {
		return result, err
	}
	counts, _ := json.Marshal(result.Counts)
	if _, err = tx.ExecContext(ctx, "UPDATE grid_source.snapshots SET counts=$1 WHERE id=$2", string(counts), result.SnapshotID); err != nil {
		return result, err
	}
	if _, err = tx.ExecContext(ctx, "SELECT grid_source.seed($1)", result.SnapshotID); err != nil {
		return result, err
	}
	if _, err = tx.ExecContext(ctx, "ANALYZE grid_source.source;ANALYZE grid_source.import"); err != nil {
		return result, err
	}
	return result, tx.Commit()
}
