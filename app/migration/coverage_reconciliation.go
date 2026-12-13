package migration

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"
)

type CoverageReconciliation struct {
	SnapshotID     int64            `json:"snapshot_id"`
	BaseSnapshotID int64            `json:"base_snapshot_id"`
	CapturedAt     time.Time        `json:"captured_at"`
	Counts         map[string]int64 `json:"index_counts"`
	QueueRows      int64            `json:"original_type_1_queue_rows"`
	MarkedSentRows int64            `json:"source_marked_sent_rows_not_transport_confirmation"`
	Differences    int64            `json:"count_differences"`
}

func VerifyCoverageIndex(ctx context.Context, db *sql.DB) (CoverageReconciliation, error) {
	r := CoverageReconciliation{Counts: map[string]int64{}}
	tx, e := beginImportTx(ctx, db, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if e != nil {
		return r, e
	}
	defer tx.Rollback()
	var raw []byte
	if e = tx.QueryRowContext(ctx, `SELECT s.id,s.captured_at,s.counts,(SELECT snapshot_id FROM legacy.current_snapshot) FROM rfp_coverage.snapshots s JOIN rfp_coverage.import i ON i.snapshot_id=s.id`).Scan(&r.SnapshotID, &r.CapturedAt, &raw, &r.BaseSnapshotID); e != nil {
		return r, e
	}
	var expected map[string]int64
	if e = json.Unmarshal(raw, &expected); e != nil {
		return r, e
	}
	for _, table := range CoverageTables {
		var n int64
		if e = tx.QueryRowContext(ctx, `SELECT count(*) FROM rfp_coverage.source WHERE snapshot_id=$1 AND source_table=$2`, r.SnapshotID, table).Scan(&n); e != nil {
			return r, e
		}
		r.Counts[table] = n
		if n != expected[table] {
			r.Differences++
		}
	}
	if e = tx.QueryRowContext(ctx, `SELECT coalesce(sum((data->>'queueRows')::bigint),0),coalesce(sum((data->>'markedSentRows')::bigint),0) FROM rfp_coverage.source WHERE snapshot_id=$1 AND source_table='rfp_queue_cohort'`, r.SnapshotID).Scan(&r.QueueRows, &r.MarkedSentRows); e != nil {
		return r, e
	}
	if r.Differences > 0 {
		return r, fmt.Errorf("coverage index count mismatch")
	}
	return r, tx.Commit()
}
