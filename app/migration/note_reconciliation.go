package migration

import (
	"context"
	"database/sql"
	"time"
)

// NoteReconciliation reports aggregates only; it contains no note contents,
// authors, credentials or account identifiers.
type NoteReconciliation struct {
	SnapshotID       int64     `json:"note_snapshot_id"`
	BaseSnapshotID   int64     `json:"campaign_snapshot_id"`
	CapturedAt       time.Time `json:"captured_at"`
	SourceNotes      int64     `json:"source_notes"`
	SourceLinks      int64     `json:"source_ownership_rows"`
	CampaignLinks    int64     `json:"source_campaign_links"`
	FieldDifferences int64     `json:"unmodified_note_field_or_original_metadata_differences"`
	LinkDifferences  int64     `json:"resolved_campaign_link_differences"`
	MissingNotes     int64     `json:"ownership_rows_with_missing_notes"`
	MissingCampaigns int64     `json:"campaign_links_with_missing_campaigns_in_base_snapshot"`
	SharedNotes      int64     `json:"notes_shared_across_distinct_owners"`
}

func VerifyNotes(ctx context.Context, db *sql.DB) (NoteReconciliation, error) {
	var r NoteReconciliation
	tx, err := beginImportTx(ctx, db, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return r, err
	}
	defer tx.Rollback()
	err = tx.QueryRowContext(ctx, `SELECT i.snapshot_id,c.snapshot_id,s.captured_at FROM campaign.note_import i JOIN campaign.note_snapshots s ON s.id=i.snapshot_id CROSS JOIN legacy.current_snapshot c`).Scan(&r.SnapshotID, &r.BaseSnapshotID, &r.CapturedAt)
	if err != nil {
		return r, err
	}
	err = tx.QueryRowContext(ctx, `SELECT
 (SELECT count(*) FROM campaign.note_source WHERE snapshot_id=$1 AND source_table='note'),
 (SELECT count(*) FROM campaign.note_source WHERE snapshot_id=$1 AND source_table='notelookup'),
 (SELECT count(*) FROM campaign.note_source WHERE snapshot_id=$1 AND source_table='notelookup' AND(data->>'noteForTable')::integer=2),
 (SELECT count(*) FROM campaign.note_source x LEFT JOIN campaign.notes n ON n.legacy_id=x.source_id WHERE x.snapshot_id=$1 AND x.source_table='note' AND (n.id IS NULL OR (n.revision=1 AND n.body IS DISTINCT FROM coalesce(x.data->>'note','')) OR n.source_author_id IS DISTINCT FROM(x.data->>'userId')::bigint OR n.source_company_id IS DISTINCT FROM(x.data->>'userCompanyId')::bigint OR n.source_datetime IS DISTINCT FROM x.data->>'datetime' OR n.source_row_status IS DISTINCT FROM(x.data->>'rowStatus')::integer)),
 (SELECT count(*) FROM campaign.note_source x JOIN campaign.notes n ON n.legacy_id=(x.data->>'noteId')::bigint LEFT JOIN campaign.note_links l ON l.legacy_lookup_id=x.source_id WHERE x.snapshot_id=$1 AND x.source_table='notelookup' AND(x.data->>'noteForTable')::integer=2 AND (l.id IS NULL OR l.note_id IS DISTINCT FROM n.id OR l.campaign_id IS DISTINCT FROM(x.data->>'noteForId')::bigint OR l.source_row_status IS DISTINCT FROM(x.data->>'rowStatus')::integer)),
 (SELECT count(*) FROM campaign.note_source x LEFT JOIN campaign.notes n ON n.legacy_id=(x.data->>'noteId')::bigint WHERE x.snapshot_id=$1 AND x.source_table='notelookup' AND n.id IS NULL),
 (SELECT count(*) FROM campaign.note_links l LEFT JOIN readmodel.campaigns p ON p.snapshot_id=$2 AND p.id=l.campaign_id WHERE l.legacy_lookup_id IS NOT NULL AND p.id IS NULL),
 (SELECT count(*) FROM(SELECT data->>'noteId' FROM campaign.note_source WHERE snapshot_id=$1 AND source_table='notelookup' GROUP BY data->>'noteId' HAVING count(DISTINCT(data->>'noteForTable',data->>'noteForId'))>1) shared)
 `, r.SnapshotID, r.BaseSnapshotID).Scan(&r.SourceNotes, &r.SourceLinks, &r.CampaignLinks, &r.FieldDifferences, &r.LinkDifferences, &r.MissingNotes, &r.MissingCampaigns, &r.SharedNotes)
	if err != nil {
		return r, err
	}
	return r, tx.Commit()
}
