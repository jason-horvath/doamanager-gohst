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

var FlightTables = []string{"flight_date", "creative", "content_group", "creative_dimensions", "billboard_pop", "dynamic_content", "conflicting_ads", "lu_periodtypes", "lu_dynamicContentType", "lu_font", "lu_alignment", "lu_overflow", "data_connection"}

func FlightsExportSQL(columns map[string][]Column, now time.Time) (string, error) {
	if len(columns) != len(FlightTables) {
		return "", errors.New("incomplete flight source inventory")
	}
	for _, t := range FlightTables {
		found := false
		for _, c := range columns[t] {
			if c.Name == "id" {
				found = true
			}
		}
		if !found {
			return "", fmt.Errorf("missing %s.id", t)
		}
	}
	return exportSQL(columns, now, 1, "doa_manager_flights", FlightTables)
}

// ImportFlights preserves every flight, creative and assignment row in a separate
// immutable stream. It never switches the active campaign/RFP source snapshot.
func ImportFlights(ctx context.Context, db *sql.DB, path string) (ImportResult, error) {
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
	if _, err = tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(617230420)"); err != nil {
		return result, err
	}
	err = tx.QueryRowContext(ctx, "SELECT id FROM flights.snapshots WHERE digest=$1", checksum).Scan(&result.SnapshotID)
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
		return result, errors.New("flight snapshot header missing")
	}
	var header Header
	if err = json.Unmarshal(scanner.Bytes(), &header); err != nil || header.Kind != "header" || header.Version != 1 || header.Source != "doa_manager_flights" || header.CapturedAt.IsZero() {
		return result, errors.New("unsupported flight snapshot")
	}
	if _, err = FlightsExportSQL(header.Columns, header.CapturedAt); err != nil {
		return result, err
	}
	var previous time.Time
	err = tx.QueryRowContext(ctx, `SELECT s.captured_at FROM flights.snapshots s JOIN flights.import i ON i.snapshot_id=s.id`).Scan(&previous)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return result, err
	}
	if err == nil && header.CapturedAt.Before(previous) {
		return result, errors.New("older notes cannot replace the active flight stream")
	}
	metadata := string(scanner.Bytes())
	if err = tx.QueryRowContext(ctx, `INSERT INTO flights.snapshots(digest,captured_at,metadata,counts) VALUES($1,$2,$3,'{}') RETURNING id`, checksum, header.CapturedAt, metadata).Scan(&result.SnapshotID); err != nil {
		return result, err
	}
	statement, err := tx.PrepareContext(ctx, pq.CopyInSchema("flights", "source", "snapshot_id", "source_table", "source_id", "data"))
	if err != nil {
		return result, err
	}
	defer statement.Close()
	index := 0
	complete := false
	for scanner.Scan() {
		if complete {
			return result, errors.New("data after flight completion")
		}
		var row record
		if json.Unmarshal(scanner.Bytes(), &row) != nil {
			return result, errors.New("invalid flight record")
		}
		switch row.Kind {
		case "row":
			if index >= len(FlightTables) || row.Table != FlightTables[index] {
				return result, errors.New("flight tables out of order")
			}
			var values map[string]json.RawMessage
			if json.Unmarshal(row.Data, &values) != nil || values == nil {
				return result, errors.New("invalid flight data")
			}
			if len(values) != len(header.Columns[row.Table]) {
				return result, errors.New("flight row column inventory differs from header")
			}
			for _, column := range header.Columns[row.Table] {
				if _, ok := values[column.Name]; !ok {
					return result, errors.New("flight row column missing")
				}
			}
			var sourceID int64
			if json.Unmarshal(values["id"], &sourceID) != nil || sourceID <= 0 {
				return result, errors.New("invalid flight source id")
			}
			if _, err = statement.ExecContext(ctx, result.SnapshotID, row.Table, sourceID, string(row.Data)); err != nil {
				return result, err
			}
			result.Counts[row.Table]++
		case "table_end":
			if index >= len(FlightTables) || row.Table != FlightTables[index] || row.Count != result.Counts[row.Table] {
				return result, errors.New("flight count mismatch")
			}
			result.Counts[row.Table] = row.Count
			index++
		case "complete":
			if index != len(FlightTables) {
				return result, errors.New("incomplete flight inventory")
			}
			complete = true
		default:
			return result, errors.New("unknown flight record")
		}
	}
	if err = scanner.Err(); err != nil {
		return result, err
	}
	if !complete {
		return result, errors.New("truncated flight snapshot")
	}
	if hex.EncodeToString(verified.Sum(nil)) != checksum {
		return result, errors.New("flight snapshot changed during import")
	}
	if _, err = statement.ExecContext(ctx); err != nil {
		return result, err
	}
	if err = statement.Close(); err != nil {
		return result, err
	}
	counts, _ := json.Marshal(result.Counts)
	if _, err = tx.ExecContext(ctx, "UPDATE flights.snapshots SET counts=$1 WHERE id=$2", string(counts), result.SnapshotID); err != nil {
		return result, err
	}
	if _, err = tx.ExecContext(ctx, "SELECT flights.seed($1)", result.SnapshotID); err != nil {
		return result, err
	}
	return result, tx.Commit()
}
