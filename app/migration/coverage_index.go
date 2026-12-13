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

// Coverage is a read index, not the full historical email archive. Queue rows
// are aggregated by campaign/vendor without reading message bodies or recipients.
var CoverageTables = []string{"rfp_queue_cohort", "location", "location_lists", "proposal_locations"}

func validateCoverageIndexColumns(columns map[string][]Column) error {
	if len(columns) != len(CoverageTables) {
		return errors.New("complete coverage index inventory required")
	}
	for _, table := range CoverageTables {
		seen := map[string]bool{}
		for _, c := range columns[table] {
			if seen[c.Name] {
				return errors.New("duplicate index column")
			}
			seen[c.Name] = true
		}
		required := map[string][]string{"rfp_queue_cohort": {"id", "proposalId", "companyId", "queueRows", "markedSentRows"}, "location": {"id", "locationListId", "rowStatus", "latitude", "longitude", "locationName", "address", "city", "zip"}, "location_lists": {"id", "rowStatus", "title"}, "proposal_locations": {"id", "proposalId", "locationListId"}}
		for _, key := range required[table] {
			if !seen[key] {
				return fmt.Errorf("missing index %s.%s", table, key)
			}
		}
		if !seen["id"] {
			return fmt.Errorf("missing index id in %s", table)
		}
	}
	return nil
}

// ImportCoverageIndex atomically retains the coverage cohort and complete
// location evidence in an independent immutable stream. It never switches the active campaign/RFP source snapshot.
func ImportCoverageIndex(ctx context.Context, db *sql.DB, path string) (ImportResult, error) {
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
	if _, err = tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(617230460)"); err != nil {
		return result, err
	}
	err = tx.QueryRowContext(ctx, "SELECT id FROM rfp_coverage.snapshots WHERE digest=$1", checksum).Scan(&result.SnapshotID)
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
		return result, errors.New("coverage index snapshot header missing")
	}
	var header Header
	if err = json.Unmarshal(scanner.Bytes(), &header); err != nil || header.Kind != "header" || header.Version != 1 || header.Source != "doa_manager_rfp_coverage" || header.CapturedAt.IsZero() {
		return result, errors.New("unsupported coverage index snapshot")
	}
	if err = validateCoverageIndexColumns(header.Columns); err != nil {
		return result, err
	}
	var previous time.Time
	err = tx.QueryRowContext(ctx, `SELECT s.captured_at FROM rfp_coverage.snapshots s JOIN rfp_coverage.import i ON i.snapshot_id=s.id`).Scan(&previous)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return result, err
	}
	if err == nil && header.CapturedAt.Before(previous) {
		return result, errors.New("older coverage index cannot replace the active coverage index")
	}
	metadata := string(scanner.Bytes())
	if err = tx.QueryRowContext(ctx, `INSERT INTO rfp_coverage.snapshots(digest,captured_at,metadata,counts) VALUES($1,$2,$3,'{}') RETURNING id`, checksum, header.CapturedAt, metadata).Scan(&result.SnapshotID); err != nil {
		return result, err
	}
	statement, err := tx.PrepareContext(ctx, pq.CopyInSchema("rfp_coverage", "source", "snapshot_id", "source_table", "source_id", "data"))
	if err != nil {
		return result, err
	}
	defer statement.Close()
	index := 0
	complete := false
	for scanner.Scan() {
		if complete {
			return result, errors.New("data after coverage index completion")
		}
		var row record
		if json.Unmarshal(scanner.Bytes(), &row) != nil {
			return result, errors.New("invalid coverage index record")
		}
		switch row.Kind {
		case "row":
			if index >= len(CoverageTables) || row.Table != CoverageTables[index] {
				return result, errors.New("coverage index tables out of order")
			}
			var values map[string]json.RawMessage
			if json.Unmarshal(row.Data, &values) != nil || values == nil {
				return result, errors.New("invalid coverage index data")
			}
			if len(values) != len(header.Columns[row.Table]) {
				return result, errors.New("coverage index column inventory mismatch")
			}
			for _, c := range header.Columns[row.Table] {
				if _, ok := values[c.Name]; !ok {
					return result, errors.New("coverage index column missing")
				}
			}
			var sourceID int64
			if json.Unmarshal(values["id"], &sourceID) != nil || sourceID <= 0 {
				return result, errors.New("invalid coverage index source id")
			}
			if _, err = statement.ExecContext(ctx, result.SnapshotID, row.Table, sourceID, string(row.Data)); err != nil {
				return result, err
			}
			result.Counts[row.Table]++
		case "table_end":
			if index >= len(CoverageTables) || row.Table != CoverageTables[index] || row.Count != result.Counts[row.Table] {
				return result, errors.New("coverage index count mismatch")
			}
			result.Counts[row.Table] = row.Count
			index++
		case "complete":
			if index != len(CoverageTables) {
				return result, errors.New("incomplete coverage index inventory")
			}
			complete = true
		default:
			return result, errors.New("unknown coverage index record")
		}
	}
	if err = scanner.Err(); err != nil {
		return result, err
	}
	if !complete {
		return result, errors.New("truncated coverage index snapshot")
	}
	if hex.EncodeToString(verified.Sum(nil)) != checksum {
		return result, errors.New("coverage index snapshot changed during import")
	}
	if _, err = statement.ExecContext(ctx); err != nil {
		return result, err
	}
	if err = statement.Close(); err != nil {
		return result, err
	}
	counts, _ := json.Marshal(result.Counts)
	if _, err = tx.ExecContext(ctx, "UPDATE rfp_coverage.snapshots SET counts=$1 WHERE id=$2", string(counts), result.SnapshotID); err != nil {
		return result, err
	}
	if _, err = tx.ExecContext(ctx, "SELECT rfp_coverage.seed($1)", result.SnapshotID); err != nil {
		return result, err
	}
	return result, tx.Commit()
}
