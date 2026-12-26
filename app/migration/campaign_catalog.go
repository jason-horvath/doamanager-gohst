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

var CampaignCatalogTables = []string{"team", "team_member", "lu_rfplostreasons"}

func CampaignCatalogExportSQL(columns map[string][]Column, now time.Time) (string, error) {
	if len(columns) != len(CampaignCatalogTables) {
		return "", errors.New("complete team/member/lost-reason catalog required")
	}
	for _, table := range CampaignCatalogTables {
		seen := map[string]bool{}
		for _, c := range columns[table] {
			if seen[c.Name] {
				return "", errors.New("duplicate catalog column")
			}
			seen[c.Name] = true
		}
		if !seen["id"] {
			return "", fmt.Errorf("missing catalog identity for %s", table)
		}
	}
	return exportSQL(columns, now, 1, "doa_manager_campaign_catalog", CampaignCatalogTables)
}

// ImportCampaignCatalog preserves complete team, membership and lost-reason
// source tables independently of the active campaign/RFP snapshot.
func ImportCampaignCatalog(ctx context.Context, db *sql.DB, path string) (ImportResult, error) {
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
	if _, err = tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(617230531)"); err != nil {
		return result, err
	}
	err = tx.QueryRowContext(ctx, "SELECT id FROM campaign_catalog.snapshots WHERE digest=$1", checksum).Scan(&result.SnapshotID)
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
		return result, errors.New("campaign-catalog snapshot header missing")
	}
	var header Header
	if err = json.Unmarshal(scanner.Bytes(), &header); err != nil || header.Kind != "header" || header.Version != 1 || header.Source != "doa_manager_campaign_catalog" || header.CapturedAt.IsZero() {
		return result, errors.New("unsupported campaign-catalog snapshot")
	}
	if _, err = CampaignCatalogExportSQL(header.Columns, header.CapturedAt); err != nil {
		return result, err
	}
	var previous time.Time
	err = tx.QueryRowContext(ctx, `SELECT s.captured_at FROM campaign_catalog.snapshots s JOIN campaign_catalog.import i ON i.snapshot_id=s.id`).Scan(&previous)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return result, err
	}
	if err == nil && header.CapturedAt.Before(previous) {
		return result, errors.New("older campaign catalogs cannot replace the active reference stream")
	}
	metadata := string(scanner.Bytes())
	if err = tx.QueryRowContext(ctx, `INSERT INTO campaign_catalog.snapshots(digest,captured_at,metadata,counts) VALUES($1,$2,$3,'{}') RETURNING id`, checksum, header.CapturedAt, metadata).Scan(&result.SnapshotID); err != nil {
		return result, err
	}
	statement, err := tx.PrepareContext(ctx, pq.CopyInSchema("campaign_catalog", "source", "snapshot_id", "source_table", "source_id", "data"))
	if err != nil {
		return result, err
	}
	defer statement.Close()
	index := 0
	complete := false
	for scanner.Scan() {
		if complete {
			return result, errors.New("data after campaign-catalog completion")
		}
		var row record
		if json.Unmarshal(scanner.Bytes(), &row) != nil {
			return result, errors.New("invalid campaign-catalog record")
		}
		switch row.Kind {
		case "row":
			if index >= len(CampaignCatalogTables) || row.Table != CampaignCatalogTables[index] {
				return result, errors.New("campaign-catalog tables out of order")
			}
			var values map[string]json.RawMessage
			if json.Unmarshal(row.Data, &values) != nil || values == nil {
				return result, errors.New("invalid campaign-catalog data")
			}
			if len(values) != len(header.Columns[row.Table]) {
				return result, errors.New("campaign-catalog column inventory mismatch")
			}
			for _, c := range header.Columns[row.Table] {
				if _, ok := values[c.Name]; !ok {
					return result, errors.New("campaign-catalog column missing")
				}
			}
			var sourceID int64
			if json.Unmarshal(values["id"], &sourceID) != nil || sourceID <= 0 {
				return result, errors.New("invalid campaign-catalog source id")
			}
			if _, err = statement.ExecContext(ctx, result.SnapshotID, row.Table, sourceID, string(row.Data)); err != nil {
				return result, err
			}
			result.Counts[row.Table]++
		case "table_end":
			if index >= len(CampaignCatalogTables) || row.Table != CampaignCatalogTables[index] || row.Count != result.Counts[row.Table] {
				return result, errors.New("campaign-catalog count mismatch")
			}
			result.Counts[row.Table] = row.Count
			index++
		case "complete":
			if index != len(CampaignCatalogTables) {
				return result, errors.New("incomplete campaign-catalog inventory")
			}
			complete = true
		default:
			return result, errors.New("unknown campaign-catalog record")
		}
	}
	if err = scanner.Err(); err != nil {
		return result, err
	}
	if !complete {
		return result, errors.New("truncated campaign-catalog snapshot")
	}
	if hex.EncodeToString(verified.Sum(nil)) != checksum {
		return result, errors.New("campaign-catalog snapshot changed during import")
	}
	if _, err = statement.ExecContext(ctx); err != nil {
		return result, err
	}
	if err = statement.Close(); err != nil {
		return result, err
	}
	counts, _ := json.Marshal(result.Counts)
	if _, err = tx.ExecContext(ctx, "UPDATE campaign_catalog.snapshots SET counts=$1 WHERE id=$2", string(counts), result.SnapshotID); err != nil {
		return result, err
	}
	if _, err = tx.ExecContext(ctx, "INSERT INTO campaign_catalog.import(singleton,snapshot_id)VALUES(true,$1)ON CONFLICT(singleton)DO UPDATE SET snapshot_id=excluded.snapshot_id", result.SnapshotID); err != nil {
		return result, err
	}
	return result, tx.Commit()
}
