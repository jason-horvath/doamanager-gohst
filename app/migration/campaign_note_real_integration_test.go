package migration_test

import (
	"context"
	"database/sql"
	"gohst/app/models"
	"gohst/app/repositories/postgres"
	"gohst/app/services"
	"os"
	"strconv"
	"strings"
	"testing"
)

func TestRealCampaignNotes(t *testing.T) {
	if os.Getenv("DOA_ALLOW_NOTE_MUTATIONS") != "1" {
		t.Skip("run scripts/verify_campaign_notes.py")
	}
	db, err := sql.Open("postgres", os.Getenv("DOA_TEST_DATABASE_DSN"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	var name string
	if err = db.QueryRow("SELECT current_database()").Scan(&name); err != nil || !strings.HasPrefix(name, "doamanager_slice_test_") {
		t.Fatal("refusing non-disposable database", err)
	}
	var actor models.StaffProfile
	actor.Role = "admin"
	if err = db.QueryRow("SELECT id FROM users WHERE email='notes-verification@example.invalid'").Scan(&actor.ID); err != nil {
		t.Fatal(err)
	}
	campaign, err := strconv.ParseInt(os.Getenv("DOA_NOTES_CAMPAIGN"), 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	var differences, unmapped, sourceNotes, sourceLinks int
	if err = db.QueryRow(`SELECT count(*) FROM campaign.note_source r JOIN campaign.note_import i ON i.snapshot_id=r.snapshot_id LEFT JOIN campaign.notes n ON n.legacy_id=r.source_id WHERE r.source_table='note' AND (n.id IS NULL OR n.body IS DISTINCT FROM coalesce(r.data->>'note','') OR n.source_author_id IS DISTINCT FROM (r.data->>'userId')::bigint OR n.source_company_id IS DISTINCT FROM(r.data->>'userCompanyId')::bigint OR n.source_datetime IS DISTINCT FROM r.data->>'datetime' OR n.source_row_status IS DISTINCT FROM(r.data->>'rowStatus')::integer)`).Scan(&differences); err != nil || differences != 0 {
		t.Fatal("real note fields differ", differences, err)
	}
	if err = db.QueryRow(`SELECT count(*) FROM campaign.note_source r JOIN campaign.note_import i ON i.snapshot_id=r.snapshot_id LEFT JOIN campaign.notes n ON n.legacy_id=(r.data->>'noteId')::bigint LEFT JOIN campaign.note_links l ON l.legacy_lookup_id=r.source_id WHERE r.source_table='notelookup' AND (r.data->>'noteForTable')::integer=2 AND n.id IS NOT NULL AND(l.id IS NULL OR l.note_id<>n.id OR l.campaign_id<>(r.data->>'noteForId')::bigint OR l.source_row_status IS DISTINCT FROM(r.data->>'rowStatus')::integer)`).Scan(&unmapped); err != nil || unmapped != 0 {
		t.Fatal("real ownership projection differs", unmapped, err)
	}
	_ = db.QueryRow(`SELECT (SELECT count(*) FROM campaign.note_source WHERE source_table='note'),(SELECT count(*) FROM campaign.note_source WHERE source_table='notelookup')`).Scan(&sourceNotes, &sourceLinks)
	if sourceNotes == 0 || sourceLinks == 0 {
		t.Fatal("real source not imported")
	}
	s := services.NewNoteService(postgres.NewNotes(db))
	list, err := s.List(ctx, actor, campaign, models.NoteFilter{})
	if err != nil || list.Total == 0 || list.ImportedAt == nil {
		t.Fatal("real notes unavailable", err)
	}
	n := list.Items[0]
	saved, err := s.Change(ctx, actor, campaign, n.ID, "updated", models.NoteChange{Revision: n.Revision, Body: n.Body})
	if err != nil || saved.Revision != n.Revision || saved.SourceDate != n.SourceDate || saved.Author != n.Author {
		t.Fatal("untouched actual source changed", err)
	}
	changed, err := s.Change(ctx, actor, campaign, n.ID, "updated", models.NoteChange{Revision: n.Revision, Body: n.Body + "<p>Disposable verification edit</p>"})
	if err != nil || changed.Author != n.Author || changed.SourceDate != n.SourceDate {
		t.Fatal("edit lost actual authorship/date", err)
	}
	raw := 0
	if err = db.QueryRow(`SELECT count(*) FROM campaign.note_source r JOIN campaign.notes n ON n.legacy_id=r.source_id WHERE r.source_table='note' AND n.id=$1 AND r.data->>'note'=$2`, n.ID, n.Body).Scan(&raw); err != nil || raw == 0 {
		t.Fatal("original note evidence changed", err)
	}
	t.Logf("Preserved %d complete source notes and %d ownership rows; zero note-field or resolved campaign-link differences.", sourceNotes, sourceLinks)
}
