package migration

import (
	"context"
	"database/sql"
	"encoding/json"
	"gohst/app/contracts"
	"time"
)

type ContractReconciliation struct {
	OriginalByteDifferences     int64            `json:"original_byte_differences"`
	RecoveredUsingOriginalBytes int64            `json:"recovered_using_original_bytes"`
	WithoutLineSnapshots        int64            `json:"without_line_snapshots"`
	BaseSnapshotID              int64            `json:"base_snapshot_id"`
	SnapshotID                  int64            `json:"snapshot_id"`
	CapturedAt                  time.Time        `json:"captured_at"`
	SourceCounts                map[string]int64 `json:"source_counts"`
	CanonicalCounts             map[string]int64 `json:"canonical_counts"`
	FieldDifferences            int64            `json:"untouched_field_differences"`
	DeletionDifferences         int64            `json:"untouched_deletion_differences"`
	NativeRows                  int64            `json:"native_rows"`
	EditedImported              int64            `json:"edited_imported_rows"`
	OrphanRows                  int64            `json:"retained_orphan_rows"`
	HeldDeliveries              int64            `json:"held_deliveries"`
	DecodedOrders               int64            `json:"decoded_orders"`
	UndecodableOrders           int64            `json:"retained_undecodable_orders"`
}

func VerifyContracts(ctx context.Context, db *sql.DB) (ContractReconciliation, error) {
	r := ContractReconciliation{CanonicalCounts: map[string]int64{}}
	tx, e := beginImportTx(ctx, db, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if e != nil {
		return r, e
	}
	defer tx.Rollback()
	var counts []byte
	e = tx.QueryRowContext(ctx, `SELECT s.id,s.captured_at,s.counts,(SELECT snapshot_id FROM legacy.current_snapshot) FROM contracts.snapshots s JOIN contracts.import i ON i.snapshot_id=s.id`).Scan(&r.SnapshotID, &r.CapturedAt, &counts, &r.BaseSnapshotID)
	if e != nil {
		return r, e
	}
	if e = json.Unmarshal(counts, &r.SourceCounts); e != nil {
		return r, e
	}
	for table, kind := range map[string]string{"insertion_order": "vendor", "agency_contract": "agency", "insertion_order_custom_line_items": "line", "insertionOrderNotes": "note", "insertionOrderDocuments": "attachment", "vendor_billing_profile": "profile", "proposal_vendor_billing_profile": "selection", "insertion_order_approval": "approval", "mbox_export": "mbox"} {
		var n, diff, del int64
		e = tx.QueryRowContext(ctx, `SELECT count(*) FROM contracts.records WHERE kind=$1 AND legacy_id IS NOT NULL`, kind).Scan(&n)
		if e != nil {
			return r, e
		}
		r.CanonicalCounts[table] = n
		if n != r.SourceCounts[table] {
			r.FieldDifferences++
		}
		e = tx.QueryRowContext(ctx, `SELECT count(*) FILTER(WHERE r.id IS NULL OR r.revision=1 AND r.data IS DISTINCT FROM s.data),count(*) FILTER(WHERE r.revision=1 AND (r.is_deleted IS DISTINCT FROM CASE WHEN s.data ? 'rowStatus' THEN coalesce(s.data->>'rowStatus','0')<>'1' ELSE false END OR r.deleted_at IS NOT NULL)) FROM contracts.source s LEFT JOIN contracts.records r ON r.kind=$1 AND r.legacy_id=s.source_id WHERE s.snapshot_id=$2 AND s.source_table=$3`, kind, r.SnapshotID, table).Scan(&diff, &del)
		if e != nil {
			return r, e
		}
		r.FieldDifferences += diff
		r.DeletionDifferences += del
	}
	if e = tx.QueryRowContext(ctx, `SELECT count(*) FILTER(WHERE legacy_id IS NULL),count(*) FILTER(WHERE legacy_id IS NOT NULL AND revision>1),count(*) FILTER(WHERE legacy_id IS NOT NULL AND kind<>'profile' AND NOT EXISTS(SELECT 1 FROM readmodel.campaigns p JOIN legacy.current_snapshot s ON s.snapshot_id=p.snapshot_id WHERE p.id=r.campaign_id)) FROM contracts.records r`).Scan(&r.NativeRows, &r.EditedImported, &r.OrphanRows); e != nil {
		return r, e
	}
	if e = tx.QueryRowContext(ctx, `SELECT count(*) FROM contracts.records r JOIN contracts.source s ON s.snapshot_id=(SELECT snapshot_id FROM contracts.import) AND s.source_id=r.legacy_id AND r.kind=CASE s.source_table WHEN 'insertion_order' THEN 'vendor' WHEN 'agency_contract' THEN 'agency' WHEN 'insertion_order_custom_line_items' THEN 'line' WHEN 'insertionOrderNotes' THEN 'note' WHEN 'insertionOrderDocuments' THEN 'attachment' WHEN 'vendor_billing_profile' THEN 'profile' WHEN 'proposal_vendor_billing_profile' THEN 'selection' WHEN 'insertion_order_approval' THEN 'approval' ELSE 'mbox' END WHERE r.original_source_bytes IS DISTINCT FROM s.raw_columns`).Scan(&r.OriginalByteDifferences); e != nil {
		return r, e
	}
	if e = tx.QueryRowContext(ctx, `SELECT count(*) FROM contracts.delivery_outbox`).Scan(&r.HeldDeliveries); e != nil {
		return r, e
	}
	rows, e := tx.QueryContext(ctx, `SELECT data->>'serialItems',original_source_bytes->>'serialItems',original_source_encodings->>'serialItems' FROM contracts.records WHERE kind IN('vendor','agency') AND legacy_id IS NOT NULL`)
	if e != nil {
		return r, e
	}
	for rows.Next() {
		var s, raw, encoding sql.NullString
		if e = rows.Scan(&s, &raw, &encoding); e != nil {
			break
		}
		if s.String == "" {
			r.WithoutLineSnapshots++
		}
		if _, recovered, e := contracts.SourceRows(s.String, raw.String, encoding.String); e != nil {
			r.UndecodableOrders++
		} else {
			r.DecodedOrders++
			if recovered {
				r.RecoveredUsingOriginalBytes++
			}
		}
	}
	if e == nil {
		e = rows.Err()
	}
	rows.Close()
	if e != nil {
		return r, e
	}
	return r, tx.Commit()
}
