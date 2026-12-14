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
	"gohst/app/finance"
)

var FinancialTables = []string{"association", "billing_data", "quickbooks_export", "agency_billing_code", "lu_agency_billing_code_type"}

func FinancialExportSQL(columns map[string][]Column, now time.Time) (string, error) {
	if len(columns) != len(FinancialTables) {
		return "", errors.New("complete financial source inventory required")
	}
	for _, table := range FinancialTables {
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
	return exportSQL(columns, now, 1, "doa_manager_financial", FinancialTables)
}

// ImportFinancial preserves every financial lookup, legacy detail, status and order-reference row in a separate
// immutable stream. It never switches the active campaign/RFP source snapshot.
func ImportFinancial(ctx context.Context, db *sql.DB, path string) (ImportResult, error) {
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
	if _, err = tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(617230489)"); err != nil {
		return result, err
	}
	err = tx.QueryRowContext(ctx, "SELECT id FROM financial.snapshots WHERE digest=$1", checksum).Scan(&result.SnapshotID)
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
		return result, errors.New("financial snapshot header missing")
	}
	var header Header
	if err = json.Unmarshal(scanner.Bytes(), &header); err != nil || header.Kind != "header" || header.Version != 1 || header.Source != "doa_manager_financial" || header.CapturedAt.IsZero() {
		return result, errors.New("unsupported financial snapshot")
	}
	if _, err = FinancialExportSQL(header.Columns, header.CapturedAt); err != nil {
		return result, err
	}
	var previous time.Time
	err = tx.QueryRowContext(ctx, `SELECT s.captured_at FROM financial.snapshots s JOIN financial.import i ON i.snapshot_id=s.id`).Scan(&previous)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return result, err
	}
	if err == nil && header.CapturedAt.Before(previous) {
		return result, errors.New("older financial snapshots cannot replace the active stream")
	}
	metadata := string(scanner.Bytes())
	if err = tx.QueryRowContext(ctx, `INSERT INTO financial.snapshots(digest,captured_at,metadata,counts) VALUES($1,$2,$3,'{}') RETURNING id`, checksum, header.CapturedAt, metadata).Scan(&result.SnapshotID); err != nil {
		return result, err
	}
	statement, err := tx.PrepareContext(ctx, pq.CopyInSchema("financial", "source", "snapshot_id", "source_table", "source_id", "data"))
	if err != nil {
		return result, err
	}
	defer statement.Close()
	index := 0
	complete := false
	for scanner.Scan() {
		if complete {
			return result, errors.New("data after financial completion")
		}
		var row record
		if json.Unmarshal(scanner.Bytes(), &row) != nil {
			return result, errors.New("invalid financial record")
		}
		switch row.Kind {
		case "row":
			if index >= len(FinancialTables) || row.Table != FinancialTables[index] {
				return result, errors.New("financial tables out of order")
			}
			var values map[string]json.RawMessage
			if json.Unmarshal(row.Data, &values) != nil || values == nil {
				return result, errors.New("invalid financial data")
			}
			if len(values) != len(header.Columns[row.Table]) {
				return result, errors.New("financial column inventory mismatch")
			}
			for _, c := range header.Columns[row.Table] {
				if _, ok := values[c.Name]; !ok {
					return result, errors.New("financial column missing")
				}
			}
			var sourceID int64
			if json.Unmarshal(values["id"], &sourceID) != nil || sourceID <= 0 {
				return result, errors.New("invalid financial source id")
			}
			if _, err = statement.ExecContext(ctx, result.SnapshotID, row.Table, sourceID, string(row.Data)); err != nil {
				return result, err
			}
			result.Counts[row.Table]++
		case "table_end":
			if index >= len(FinancialTables) || row.Table != FinancialTables[index] || row.Count != result.Counts[row.Table] {
				return result, errors.New("financial count mismatch")
			}
			result.Counts[row.Table] = row.Count
			index++
		case "complete":
			if index != len(FinancialTables) {
				return result, errors.New("incomplete financial inventory")
			}
			complete = true
		default:
			return result, errors.New("unknown financial record")
		}
	}
	if err = scanner.Err(); err != nil {
		return result, err
	}
	if !complete {
		return result, errors.New("truncated financial snapshot")
	}
	if hex.EncodeToString(verified.Sum(nil)) != checksum {
		return result, errors.New("financial snapshot changed during import")
	}
	if _, err = statement.ExecContext(ctx); err != nil {
		return result, err
	}
	if err = statement.Close(); err != nil {
		return result, err
	}
	counts, _ := json.Marshal(result.Counts)
	if _, err = tx.ExecContext(ctx, "UPDATE financial.snapshots SET counts=$1 WHERE id=$2", string(counts), result.SnapshotID); err != nil {
		return result, err
	}
	if err = projectFinancial(ctx, tx, result.SnapshotID, header.CapturedAt); err != nil {
		return result, err
	}
	if _, err = tx.ExecContext(ctx, "ANALYZE financial.source;ANALYZE financial.import;ANALYZE financial.relationships;ANALYZE financial.observations"); err != nil {
		return result, err
	}
	return result, tx.Commit()
}

func financialID(v int64) any {
	if v <= 0 {
		return nil
	}
	return v
}
func financialDate(v string) any {
	if v == "" {
		return nil
	}
	return v
}
func projectFinancial(ctx context.Context, tx *sql.Tx, snapshot int64, captured time.Time) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO financial.relationships(snapshot_id,source_id,parent_source_id,child_source_id,parent_id,child_id,row_status,start_raw,end_raw,description)
 SELECT s.snapshot_id,s.source_id,nullif(s.data->>'companyId','')::bigint,nullif(s.data->>'company2Id','')::bigint,p.id,c.id,nullif(s.data->>'rowStatus','')::integer,s.data->>'startDate',s.data->>'endDate',coalesce(s.data->>'description','') FROM financial.source s LEFT JOIN crm.companies p ON p.legacy_id=nullif(s.data->>'companyId','')::bigint LEFT JOIN crm.companies c ON c.legacy_id=nullif(s.data->>'company2Id','')::bigint WHERE s.snapshot_id=$1 AND s.source_table='association'`, snapshot)
	if err != nil {
		return err
	}
	// Decode only archived export facts. No provider action or native accounting write.
	rows, err := tx.QueryContext(ctx, `SELECT source_id,data FROM financial.source WHERE snapshot_id=$1 AND source_table='quickbooks_export' ORDER BY source_id`, snapshot)
	if err != nil {
		return err
	}
	facts := []finance.Observation{}
	for rows.Next() {
		var id int64
		var raw []byte
		if err = rows.Scan(&id, &raw); err != nil {
			break
		}
		facts = append(facts, finance.LegacyExport(raw, id, captured.Format("2006-01-02"))...)
	}
	if err == nil {
		err = rows.Err()
	}
	rows.Close()
	if err != nil {
		return err
	}
	valid := map[int64]bool{}
	rows, err = tx.QueryContext(ctx, `SELECT id FROM readmodel.campaigns WHERE snapshot_id=(SELECT snapshot_id FROM legacy.current_snapshot)`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var id int64
		if err = rows.Scan(&id); err != nil {
			break
		}
		valid[id] = true
	}
	if err == nil {
		err = rows.Err()
	}
	rows.Close()
	if err != nil {
		return err
	}
	cols := []string{"snapshot_id", "source_id", "item_key", "campaign_id", "source_campaign_id", "namespace", "kind", "external_id", "target_kind", "target_id", "status", "number", "currency", "amount", "balance", "requested_amount", "transaction_date", "due_date", "observed_on", "batch_key", "party_ref", "problem", "details"}
	copy, err := tx.PrepareContext(ctx, pq.CopyInSchema("financial", "observations", cols...))
	if err != nil {
		return err
	}
	defer copy.Close()
	for _, v := range facts {
		if !valid[v.CampaignID] {
			v.CampaignID = 0
		}
		if v.TargetKind == "" {
			v.TargetKind = "invoice"
		}
		_, err = copy.ExecContext(ctx, snapshot, v.SourceID, v.ItemKey, financialID(v.CampaignID), financialID(v.SourceCampaignID), v.Namespace, v.Kind, v.ExternalID, v.TargetKind, v.TargetID, v.Status, v.Number, v.Currency, v.Amount, v.Balance, v.Requested, financialDate(v.Date), financialDate(v.Due), v.Observed, v.BatchKey, v.PartyRef, v.Problem, string(v.Details))
		if err != nil {
			return err
		}
	}
	if _, err = copy.ExecContext(ctx); err != nil {
		return err
	}
	if err = copy.Close(); err != nil {
		return err
	}
	// Preserve existing observations/snapshots when later source captures are activated.
	_, err = tx.ExecContext(ctx, `INSERT INTO financial.import VALUES(true,$1) ON CONFLICT(singleton) DO UPDATE SET snapshot_id=excluded.snapshot_id`, snapshot)
	return err
}
