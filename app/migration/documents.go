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

var DocumentTables = []string{"document", "documentlookup", "lu_documenttype", "proposal_vendor_document"}

func DocumentsExportSQL(columns map[string][]Column, now time.Time) (string, error) {
	if len(columns) != len(DocumentTables) {
		return "", errors.New("complete document inventory required")
	}
	required := map[string][]string{"document": {"id", "title", "document", "rowStatus", "originalFileName", "includeInProposal", "documentTypeId", "documentLocation"}, "documentlookup": {"id", "documentId", "documentForTable", "documentForId", "rowStatus"}, "lu_documenttype": {"id", "content", "rowStatus"}, "proposal_vendor_document": {"id", "documentId", "proposalId", "vendorId"}}
	for t, keys := range required {
		seen := map[string]bool{}
		for _, c := range columns[t] {
			if seen[c.Name] {
				return "", errors.New("duplicate document column")
			}
			seen[c.Name] = true
		}
		for _, k := range keys {
			if !seen[k] {
				return "", fmt.Errorf("missing %s.%s", t, k)
			}
		}
	}
	return exportSQL(columns, now, 1, "doa_manager_documents", DocumentTables)
}

// ImportDocuments preserves every document and polymorphic ownership row in a separate
// immutable stream. It never switches the active campaign/RFP source snapshot.
func ImportDocuments(ctx context.Context, db *sql.DB, path string) (ImportResult, error) {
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
	if _, err = tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(617230440)"); err != nil {
		return result, err
	}
	err = tx.QueryRowContext(ctx, "SELECT id FROM documents.snapshots WHERE digest=$1", checksum).Scan(&result.SnapshotID)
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
		return result, errors.New("document snapshot header missing")
	}
	var header Header
	if err = json.Unmarshal(scanner.Bytes(), &header); err != nil || header.Kind != "header" || header.Version != 1 || header.Source != "doa_manager_documents" || header.CapturedAt.IsZero() {
		return result, errors.New("unsupported document snapshot")
	}
	if _, err = DocumentsExportSQL(header.Columns, header.CapturedAt); err != nil {
		return result, err
	}
	var previous time.Time
	err = tx.QueryRowContext(ctx, `SELECT s.captured_at FROM documents.snapshots s JOIN documents.import i ON i.snapshot_id=s.id`).Scan(&previous)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return result, err
	}
	if err == nil && header.CapturedAt.Before(previous) {
		return result, errors.New("older documents cannot replace the active note stream")
	}
	metadata := string(scanner.Bytes())
	if err = tx.QueryRowContext(ctx, `INSERT INTO documents.snapshots(digest,captured_at,metadata,counts) VALUES($1,$2,$3,'{}') RETURNING id`, checksum, header.CapturedAt, metadata).Scan(&result.SnapshotID); err != nil {
		return result, err
	}
	statement, err := tx.PrepareContext(ctx, pq.CopyInSchema("documents", "source", "snapshot_id", "source_table", "source_id", "data"))
	if err != nil {
		return result, err
	}
	defer statement.Close()
	index := 0
	complete := false
	for scanner.Scan() {
		if complete {
			return result, errors.New("data after document completion")
		}
		var row record
		if json.Unmarshal(scanner.Bytes(), &row) != nil {
			return result, errors.New("invalid document record")
		}
		switch row.Kind {
		case "row":
			if index >= len(DocumentTables) || row.Table != DocumentTables[index] {
				return result, errors.New("document tables out of order")
			}
			var values map[string]json.RawMessage
			if json.Unmarshal(row.Data, &values) != nil || values == nil {
				return result, errors.New("invalid document data")
			}
			if len(values) != len(header.Columns[row.Table]) {
				return result, errors.New("document column inventory mismatch")
			}
			for _, c := range header.Columns[row.Table] {
				if _, ok := values[c.Name]; !ok {
					return result, errors.New("document column missing")
				}
			}
			var sourceID int64
			if json.Unmarshal(values["id"], &sourceID) != nil || sourceID <= 0 {
				return result, errors.New("invalid document source id")
			}
			if _, err = statement.ExecContext(ctx, result.SnapshotID, row.Table, sourceID, string(row.Data)); err != nil {
				return result, err
			}
			result.Counts[row.Table]++
		case "table_end":
			if index >= len(DocumentTables) || row.Table != DocumentTables[index] || row.Count != result.Counts[row.Table] {
				return result, errors.New("document count mismatch")
			}
			result.Counts[row.Table] = row.Count
			index++
		case "complete":
			if index != len(DocumentTables) {
				return result, errors.New("incomplete document inventory")
			}
			complete = true
		default:
			return result, errors.New("unknown document record")
		}
	}
	if err = scanner.Err(); err != nil {
		return result, err
	}
	if !complete {
		return result, errors.New("truncated document snapshot")
	}
	if hex.EncodeToString(verified.Sum(nil)) != checksum {
		return result, errors.New("document snapshot changed during import")
	}
	if _, err = statement.ExecContext(ctx); err != nil {
		return result, err
	}
	if err = statement.Close(); err != nil {
		return result, err
	}
	counts, _ := json.Marshal(result.Counts)
	if _, err = tx.ExecContext(ctx, "UPDATE documents.snapshots SET counts=$1 WHERE id=$2", string(counts), result.SnapshotID); err != nil {
		return result, err
	}
	if _, err = tx.ExecContext(ctx, "SELECT documents.seed($1)", result.SnapshotID); err != nil {
		return result, err
	}
	return result, tx.Commit()
}
