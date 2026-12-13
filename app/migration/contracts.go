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
	"gohst/app/contracts"
	"io"
	"os"
	"strings"
	"time"

	"github.com/lib/pq"
)

var ContractTables = []string{"insertion_order", "agency_contract", "insertion_order_custom_line_items", "insertionOrderNotes", "insertionOrderDocuments", "vendor_billing_profile", "proposal_vendor_billing_profile", "insertion_order_approval", "mbox_export"}

func ContractsExportSQL(columns map[string][]Column, now time.Time) (string, error) {
	if len(columns) != len(ContractTables) {
		return "", errors.New("incomplete contract source inventory")
	}
	for _, t := range ContractTables {
		found := false
		for _, c := range columns[t] {
			if c.Name == "id" {
				found = true
			}
		}
		if !found && !compositeSource(t) {
			return "", fmt.Errorf("missing %s.id", t)
		}
	}
	return exportSQL(columns, now, 2, "doa_manager_contracts", ContractTables)
}

// ImportContracts preserves every agreement and related source row in a separate
// immutable stream. It never switches the active campaign/RFP source snapshot.
func ImportContracts(ctx context.Context, db *sql.DB, path string) (ImportResult, error) {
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
	if _, err = tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(617230430)"); err != nil {
		return result, err
	}
	err = tx.QueryRowContext(ctx, "SELECT id FROM contracts.snapshots WHERE digest=$1", checksum).Scan(&result.SnapshotID)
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
		return result, errors.New("contract snapshot header missing")
	}
	var header Header
	if err = json.Unmarshal(scanner.Bytes(), &header); err != nil || header.Kind != "header" || (header.Version != 1 && header.Version != 2) || header.Source != "doa_manager_contracts" || header.CapturedAt.IsZero() {
		return result, errors.New("unsupported contract snapshot")
	}
	if _, err = ContractsExportSQL(header.Columns, header.CapturedAt); err != nil {
		return result, err
	}
	var previous time.Time
	err = tx.QueryRowContext(ctx, `SELECT s.captured_at FROM contracts.snapshots s JOIN contracts.import i ON i.snapshot_id=s.id`).Scan(&previous)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return result, err
	}
	if err == nil && header.CapturedAt.Before(previous) {
		return result, errors.New("older contracts cannot replace the active contract stream")
	}
	metadata := string(scanner.Bytes())
	if err = tx.QueryRowContext(ctx, `INSERT INTO contracts.snapshots(digest,captured_at,metadata,counts) VALUES($1,$2,$3,'{}') RETURNING id`, checksum, header.CapturedAt, metadata).Scan(&result.SnapshotID); err != nil {
		return result, err
	}
	statement, err := tx.PrepareContext(ctx, pq.CopyInSchema("contracts", "source", "snapshot_id", "source_table", "source_id", "data", "raw_columns"))
	if err != nil {
		return result, err
	}
	defer statement.Close()
	index := 0
	complete := false
	for scanner.Scan() {
		if complete {
			return result, errors.New("data after contract completion")
		}
		var row record
		if json.Unmarshal(scanner.Bytes(), &row) != nil {
			return result, errors.New("invalid contract record")
		}
		switch row.Kind {
		case "row":
			if index >= len(ContractTables) || row.Table != ContractTables[index] {
				return result, errors.New("contract tables out of order")
			}
			var values map[string]json.RawMessage
			if json.Unmarshal(row.Data, &values) != nil || values == nil {
				return result, errors.New("invalid contract data")
			}
			if len(values) != len(header.Columns[row.Table]) {
				return result, errors.New("contract row column inventory differs from header")
			}
			for _, column := range header.Columns[row.Table] {
				if _, ok := values[column.Name]; !ok {
					return result, errors.New("contract row column missing")
				}
			}

			if header.Version >= 2 {
				var raw map[string]*string
				if json.Unmarshal(row.RawColumns, &raw) != nil || raw == nil {
					return result, errors.New("original contract column bytes missing")
				}
				expected := 0
				for _, c := range header.Columns[row.Table] {
					isText := strings.Contains(strings.ToLower(c.Type), "char") || strings.Contains(strings.ToLower(c.Type), "text") || strings.HasPrefix(strings.ToLower(c.Type), "enum(") || strings.HasPrefix(strings.ToLower(c.Type), "set(")
					if isText && c.Charset == "" {
						return result, errors.New("source text charset missing")
					}
					if c.Charset == "" {
						continue
					}
					expected++
					value, found := raw[c.Name]
					if !found {
						return result, errors.New("original source text column missing")
					}
					if value == nil {
						if string(values[c.Name]) != "null" {
							return result, errors.New("original text null differs from logical value")
						}
						continue
					}
					b, e := hex.DecodeString(*value)
					if e != nil {
						return result, errors.New("invalid original source bytes")
					}
					text, e := contracts.MySQLText(b, c.Charset)
					if e != nil {
						return result, e
					}
					var logical string
					if json.Unmarshal(values[c.Name], &logical) != nil || logical != text {
						return result, errors.New("original contract bytes differ from logical source value")
					}
				}
				if len(raw) != expected {
					return result, errors.New("unexpected original source columns")
				}
			}
			var sourceID int64
			if compositeSource(row.Table) && row.SourceID != nil {
				sourceID = *row.SourceID
			} else if json.Unmarshal(values["id"], &sourceID) != nil {
				return result, errors.New("invalid contract source id")
			}
			if sourceID <= 0 {
				return result, errors.New("invalid contract source id")
			}
			if _, err = statement.ExecContext(ctx, result.SnapshotID, row.Table, sourceID, string(row.Data), func() string {
				if len(row.RawColumns) == 0 {
					return "{}"
				}
				return string(row.RawColumns)
			}()); err != nil {
				return result, err
			}
			result.Counts[row.Table]++
		case "table_end":
			if index >= len(ContractTables) || row.Table != ContractTables[index] || row.Count != result.Counts[row.Table] {
				return result, errors.New("contract count mismatch")
			}
			result.Counts[row.Table] = row.Count
			index++
		case "complete":
			if index != len(ContractTables) {
				return result, errors.New("incomplete contract inventory")
			}
			complete = true
		default:
			return result, errors.New("unknown contract record")
		}
	}
	if err = scanner.Err(); err != nil {
		return result, err
	}
	if !complete {
		return result, errors.New("truncated contract snapshot")
	}
	if hex.EncodeToString(verified.Sum(nil)) != checksum {
		return result, errors.New("contract snapshot changed during import")
	}
	if _, err = statement.ExecContext(ctx); err != nil {
		return result, err
	}
	if err = statement.Close(); err != nil {
		return result, err
	}
	counts, _ := json.Marshal(result.Counts)
	if _, err = tx.ExecContext(ctx, "UPDATE contracts.snapshots SET counts=$1 WHERE id=$2", string(counts), result.SnapshotID); err != nil {
		return result, err
	}
	if _, err = tx.ExecContext(ctx, "SELECT contracts.seed($1)", result.SnapshotID); err != nil {
		return result, err
	}
	return result, tx.Commit()
}
