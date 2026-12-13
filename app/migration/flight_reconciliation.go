package migration

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"
)

type FlightReconciliation struct {
	BaseSnapshotID            int64            `json:"base_snapshot_id"`
	SnapshotID                int64            `json:"snapshot_id"`
	CapturedAt                time.Time        `json:"captured_at"`
	SourceCounts              map[string]int64 `json:"source_counts"`
	CanonicalCounts           map[string]int64 `json:"canonical_counts"`
	FieldDifferences          int64            `json:"untouched_field_differences"`
	DeletionDifferences       int64            `json:"untouched_deletion_differences"`
	EditedImported            int64            `json:"edited_imported_rows"`
	NativeRows                int64            `json:"native_rows"`
	OrphanRows                int64            `json:"retained_orphan_rows"`
	DuplicateAssignmentGroups int64            `json:"retained_duplicate_assignment_groups"`
	HeldIntents               int64            `json:"held_integration_intents"`
}

// VerifyFlights checks exact imported payload/deletion parity for untouched rows.
// Deliberate later edits are counted separately; source evidence stays immutable.
func VerifyFlights(ctx context.Context, db *sql.DB) (FlightReconciliation, error) {
	r := FlightReconciliation{SourceCounts: map[string]int64{}, CanonicalCounts: map[string]int64{}}
	tx, e := beginImportTx(ctx, db, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if e != nil {
		return r, e
	}
	defer tx.Rollback()
	if e = tx.QueryRowContext(ctx, "SELECT coalesce((SELECT snapshot_id FROM legacy.current_snapshot),0)").Scan(&r.BaseSnapshotID); e != nil {
		return r, e
	}
	var counts []byte
	if e = tx.QueryRowContext(ctx, `SELECT s.id,s.captured_at,s.counts FROM flights.snapshots s JOIN flights.import i ON i.snapshot_id=s.id`).Scan(&r.SnapshotID, &r.CapturedAt, &counts); e != nil {
		return r, e
	}
	if e = json.Unmarshal(counts, &r.SourceCounts); e != nil {
		return r, e
	}
	for table, kind := range map[string]string{"flight_date": "flight", "creative": "creative", "content_group": "group", "billboard_pop": "assignment", "creative_dimensions": "variant", "dynamic_content": "dynamic", "conflicting_ads": "conflict"} {
		var n, diff, deleted int64
		if e = tx.QueryRowContext(ctx, `SELECT count(*) FROM flights.records WHERE kind=$1 AND legacy_id IS NOT NULL`, kind).Scan(&n); e != nil {
			return r, e
		}
		r.CanonicalCounts[table] = n
		if n != r.SourceCounts[table] {
			r.FieldDifferences++
		}
		if e = tx.QueryRowContext(ctx, `SELECT count(*) FILTER(WHERE r.id IS NULL OR r.revision=1 AND r.data IS DISTINCT FROM s.data),count(*) FILTER(WHERE r.revision=1 AND (r.is_deleted IS DISTINCT FROM CASE WHEN s.data ? 'rowStatus' THEN coalesce(s.data->>'rowStatus','0')<>'1' ELSE false END OR r.deleted_at IS NOT NULL)) FROM flights.source s LEFT JOIN flights.records r ON r.kind=$1 AND r.legacy_id=s.source_id WHERE s.snapshot_id=$2 AND s.source_table=$3`, kind, r.SnapshotID, table).Scan(&diff, &deleted); e != nil {
			return r, e
		}
		r.FieldDifferences += diff
		r.DeletionDifferences += deleted
	}
	if e = tx.QueryRowContext(ctx, `SELECT count(*) FILTER(WHERE legacy_id IS NOT NULL AND revision>1),count(*) FILTER(WHERE legacy_id IS NULL),count(*) FILTER(WHERE legacy_id IS NOT NULL AND (campaign_id=0 OR kind NOT IN('flight','conflict') AND NOT EXISTS(SELECT 1 FROM flights.records f WHERE f.kind='flight' AND f.id=r.flight_id))) FROM flights.records r`).Scan(&r.EditedImported, &r.NativeRows, &r.OrphanRows); e != nil {
		return r, e
	}
	if e = tx.QueryRowContext(ctx, `SELECT count(*) FROM(SELECT campaign_id,flight_id,creative_id,data->>'billboardId' FROM flights.records WHERE kind='assignment' AND legacy_id IS NOT NULL GROUP BY campaign_id,flight_id,creative_id,data->>'billboardId' HAVING count(*)>1) d`).Scan(&r.DuplicateAssignmentGroups); e != nil {
		return r, e
	}
	if e = tx.QueryRowContext(ctx, "SELECT count(*) FROM flights.integration_intents WHERE state='held'").Scan(&r.HeldIntents); e != nil {
		return r, e
	}
	return r, tx.Commit()
}
