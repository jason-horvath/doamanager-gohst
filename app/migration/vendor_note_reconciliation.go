package migration

import (
	"context"
	"database/sql"
	"time"
)

type VendorNoteReconciliation struct {
	SnapshotID          int64     `json:"snapshot_id"`
	BaseSnapshotID      int64     `json:"base_snapshot_id"`
	CapturedAt          time.Time `json:"captured_at"`
	SourceRows          int64     `json:"source_rows"`
	CanonicalRows       int64     `json:"canonical_rows"`
	Differences         int64     `json:"untouched_field_differences"`
	UnresolvedVendors   int64     `json:"unresolved_vendors"`
	UnresolvedCampaigns int64     `json:"unresolved_campaigns"`
	NativeRows          int64     `json:"native_rows"`
	CorrectedRows       int64     `json:"corrected_source_rows"`
}

func VerifyVendorNotes(ctx context.Context, db *sql.DB) (VendorNoteReconciliation, error) {
	var r VendorNoteReconciliation
	tx, e := beginImportTx(ctx, db, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if e != nil {
		return r, e
	}
	defer tx.Rollback()
	e = tx.QueryRowContext(ctx, `SELECT s.id,s.captured_at,(SELECT snapshot_id FROM legacy.current_snapshot) FROM vendor_notes.snapshots s JOIN vendor_notes.import i ON i.snapshot_id=s.id`).Scan(&r.SnapshotID, &r.CapturedAt, &r.BaseSnapshotID)
	if e != nil {
		return r, e
	}
	e = tx.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM vendor_notes.source WHERE snapshot_id=$1),(SELECT count(*) FROM vendor_notes.records WHERE legacy_id IS NOT NULL),(SELECT count(*) FROM vendor_notes.source s LEFT JOIN vendor_notes.records n ON n.legacy_id=s.source_id WHERE s.snapshot_id=$1 AND (n.id IS NULL OR n.campaign_id IS DISTINCT FROM (s.data->>'proposalId')::bigint OR n.vendor_id IS DISTINCT FROM (s.data->>'vendorId')::bigint OR n.source_user_id IS DISTINCT FROM (s.data->>'userId')::bigint OR n.source_date IS DISTINCT FROM s.data->>'datetime' OR n.origin<>'legacy' OR n.visibility<>'vendor' OR n.revision=1 AND(n.body IS DISTINCT FROM coalesce(s.data->>'note','') OR n.archived OR n.format<>'legacy'))),(SELECT count(*) FROM vendor_notes.records n WHERE legacy_id IS NOT NULL AND NOT EXISTS(SELECT 1 FROM crm.companies c WHERE c.id=n.vendor_id)),(SELECT count(*) FROM vendor_notes.records n WHERE legacy_id IS NOT NULL AND NOT EXISTS(SELECT 1 FROM readmodel.campaigns p WHERE p.snapshot_id=$2 AND p.id=n.campaign_id)),(SELECT count(*) FROM vendor_notes.records WHERE legacy_id IS NULL),(SELECT count(*) FROM vendor_notes.records WHERE legacy_id IS NOT NULL AND revision>1)`, r.SnapshotID, r.BaseSnapshotID).Scan(&r.SourceRows, &r.CanonicalRows, &r.Differences, &r.UnresolvedVendors, &r.UnresolvedCampaigns, &r.NativeRows, &r.CorrectedRows)
	if e != nil {
		return r, e
	}
	if r.SourceRows != r.CanonicalRows {
		r.Differences++
	}
	return r, tx.Commit()
}
