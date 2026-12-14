package migration

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"github.com/lib/pq"
	"io"
	"os"
	"time"
)

func ImportPlannerTargets(ctx context.Context, db *sql.DB, path string) (ImportResult, error) {
	result := ImportResult{Counts: map[string]int64{}}
	raw, e := os.ReadFile(path)
	if e != nil {
		return result, e
	}
	sum := sha256.Sum256(raw)
	digest := hex.EncodeToString(sum[:])
	input, e := gzip.NewReader(bytes.NewReader(raw))
	if e != nil {
		return result, e
	}
	defer input.Close()
	decoder := json.NewDecoder(io.LimitReader(input, 64<<20))
	var header struct {
		Kind       string            `json:"kind"`
		Version    int               `json:"version"`
		Source     string            `json:"source"`
		CapturedAt time.Time         `json:"captured_at"`
		Count      int64             `json:"count"`
		Columns    []json.RawMessage `json:"columns"`
	}
	if decoder.Decode(&header) != nil || header.Kind != "header" || header.Version != 1 || header.Source != "doa_manager.proposal_exclude_locations" || header.CapturedAt.IsZero() || len(header.Columns) == 0 || header.Count < 0 {
		return result, errors.New("invalid planner location source")
	}
	tx, e := beginImportTx(ctx, db, nil)
	if e != nil {
		return result, e
	}
	defer tx.Rollback()
	if _, e = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(617230490)`); e != nil {
		return result, e
	}
	e = tx.QueryRowContext(ctx, `SELECT id,record_count FROM planner.source_snapshots WHERE digest=$1`, digest).Scan(&result.SnapshotID, new(int64))
	if e == nil {
		result.Existing = true
		result.Counts["proposal_exclude_locations"] = header.Count
		return result, nil
	}
	if e != sql.ErrNoRows {
		return result, e
	}
	var previous time.Time
	e = tx.QueryRowContext(ctx, `SELECT captured_at FROM planner.source_snapshots s JOIN planner.source_import i ON i.snapshot_id=s.id`).Scan(&previous)
	if e != nil && e != sql.ErrNoRows {
		return result, e
	}
	if e == nil && header.CapturedAt.Before(previous) {
		return result, errors.New("older planner source cannot replace the current capture")
	}
	meta, _ := json.Marshal(header)
	if e = tx.QueryRowContext(ctx, `INSERT INTO planner.source_snapshots(digest,captured_at,metadata,record_count)VALUES($1,$2,$3,$4)RETURNING id`, digest, header.CapturedAt, string(meta), header.Count).Scan(&result.SnapshotID); e != nil {
		return result, e
	}
	stmt, e := tx.PrepareContext(ctx, pq.CopyInSchema("planner", "excluded_lists", "snapshot_id", "id", "campaign_id", "list_id", "data"))
	if e != nil {
		return result, e
	}
	defer stmt.Close()
	complete := false
	for {
		var row struct {
			Kind string          `json:"kind"`
			Data json.RawMessage `json:"data"`
		}
		e = decoder.Decode(&row)
		if e == io.EOF {
			break
		}
		if e != nil {
			return result, e
		}
		if complete {
			return result, errors.New("records after source completion")
		}
		if row.Kind == "complete" {
			complete = true
			continue
		}
		if row.Kind != "row" {
			return result, errors.New("unknown planner source record")
		}
		var ids struct {
			ID       int64 `json:"id"`
			Campaign int64 `json:"proposalId"`
			List     int64 `json:"locationListId"`
		}
		var fields map[string]json.RawMessage
		if json.Unmarshal(row.Data, &ids) != nil || json.Unmarshal(row.Data, &fields) != nil || len(fields) != len(header.Columns) || ids.ID <= 0 || ids.Campaign < 0 || ids.List < 0 {
			return result, errors.New("invalid source membership")
		}
		if _, e = stmt.ExecContext(ctx, result.SnapshotID, ids.ID, ids.Campaign, ids.List, string(row.Data)); e != nil {
			return result, e
		}
		result.Counts["proposal_exclude_locations"]++
	}
	if !complete || result.Counts["proposal_exclude_locations"] != header.Count {
		return result, errors.New("planner location source is incomplete")
	}
	if _, e = stmt.ExecContext(ctx); e != nil {
		return result, e
	}
	if e = stmt.Close(); e != nil {
		return result, e
	}
	if _, e = tx.ExecContext(ctx, `INSERT INTO planner.source_import VALUES(true,$1)ON CONFLICT(id)DO UPDATE SET snapshot_id=excluded.snapshot_id`, result.SnapshotID); e != nil {
		return result, e
	}
	return result, tx.Commit()
}
