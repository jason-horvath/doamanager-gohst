package migration

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"
)

type DocumentReconciliation struct {
	FileDifferences     int64            `json:"original_file_metadata_differences"`
	SnapshotID          int64            `json:"snapshot_id"`
	BaseSnapshotID      int64            `json:"base_snapshot_id"`
	CapturedAt          time.Time        `json:"captured_at"`
	SourceCounts        map[string]int64 `json:"source_counts"`
	FieldDifferences    int64            `json:"untouched_field_differences"`
	DeletionDifferences int64            `json:"untouched_deletion_differences"`
	OrphanLinks         int64            `json:"retained_orphan_links"`
	NativeRows          int64            `json:"native_rows"`
	EditedRows          int64            `json:"edited_imported_rows"`
}

func VerifyDocuments(ctx context.Context, db *sql.DB) (DocumentReconciliation, error) {
	var r DocumentReconciliation
	tx, e := beginImportTx(ctx, db, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if e != nil {
		return r, e
	}
	defer tx.Rollback()
	var raw []byte
	if e = tx.QueryRowContext(ctx, `SELECT s.id,(SELECT snapshot_id FROM legacy.current_snapshot),s.captured_at,s.counts FROM documents.snapshots s JOIN documents.import i ON i.snapshot_id=s.id`).Scan(&r.SnapshotID, &r.BaseSnapshotID, &r.CapturedAt, &raw); e != nil {
		return r, e
	}
	if e = json.Unmarshal(raw, &r.SourceCounts); e != nil {
		return r, e
	}
	if e = tx.QueryRowContext(ctx, `SELECT count(*) FILTER(WHERE d.id IS NULL OR d.revision=1 AND d.data IS DISTINCT FROM s.data),count(*) FILTER(WHERE d.revision=1 AND d.is_deleted IS DISTINCT FROM (coalesce(s.data->>'rowStatus','0')<>'1')) FROM documents.source s LEFT JOIN documents.records d ON d.legacy_id=s.source_id WHERE s.snapshot_id=$1 AND s.source_table='document'`, r.SnapshotID).Scan(&r.FieldDifferences, &r.DeletionDifferences); e != nil {
		return r, e
	}
	if e = tx.QueryRowContext(ctx, `SELECT count(*) FROM documents.source s LEFT JOIN documents.records d ON d.legacy_id=s.source_id LEFT JOIN documents.files f ON f.document_id=d.id AND f.revision=1 WHERE s.snapshot_id=$1 AND s.source_table='document' AND (f.id IS NULL OR f.storage_key IS DISTINCT FROM coalesce(s.data->>'document','') OR f.name IS DISTINCT FROM coalesce(s.data->>'originalFileName','') OR f.mime IS DISTINCT FROM coalesce(s.data->>'type','') OR f.size IS DISTINCT FROM coalesce((s.data->>'size')::bigint,0) OR d.revision=1 AND d.current_file IS DISTINCT FROM f.id)`, r.SnapshotID).Scan(&r.FileDifferences); e != nil {
		return r, e
	}
	r.FieldDifferences += r.FileDifferences
	var diff, del int64
	if e = tx.QueryRowContext(ctx, `SELECT count(*) FILTER(WHERE l.id IS NULL OR l.data IS DISTINCT FROM s.data OR l.owner_type IS DISTINCT FROM CASE WHEN s.source_table='documentlookup' THEN (s.data->>'documentForTable')::integer ELSE 6 END OR l.owner_id IS DISTINCT FROM coalesce(s.data->>'documentForId',s.data->>'proposalId')::bigint OR l.document_id IS DISTINCT FROM d.id OR l.vendor_id IS DISTINCT FROM CASE WHEN s.source_table='proposal_vendor_document' THEN (s.data->>'vendorId')::bigint ELSE 0 END),count(*) FILTER(WHERE coalesce(d.revision,1)=1 AND l.is_deleted IS DISTINCT FROM CASE WHEN s.source_table='documentlookup' THEN coalesce(s.data->>'rowStatus','0')<>'1' ELSE false END) FROM documents.source s LEFT JOIN documents.links l ON l.source_table=s.source_table AND l.legacy_id=s.source_id LEFT JOIN documents.records d ON d.legacy_id=CASE WHEN s.data->>'documentId' ~ '^[1-9][0-9]{0,17}$' THEN (s.data->>'documentId')::bigint END WHERE s.snapshot_id=$1 AND s.source_table IN('documentlookup','proposal_vendor_document')`, r.SnapshotID).Scan(&diff, &del); e != nil {
		return r, e
	}
	r.FieldDifferences += diff
	r.DeletionDifferences += del
	if e = tx.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM documents.links WHERE document_id IS NULL),(SELECT count(*) FROM documents.records WHERE legacy_id IS NULL),(SELECT count(*) FROM documents.records WHERE legacy_id IS NOT NULL AND revision>1)`).Scan(&r.OrphanLinks, &r.NativeRows, &r.EditedRows); e != nil {
		return r, e
	}
	return r, tx.Commit()
}
