package migration_test

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"gohst/app/migration"
	"gohst/app/models"
	"gohst/app/repositories/postgres"
	"gohst/app/services"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func noteFixture(t *testing.T, drift bool) string {
	t.Helper()
	body := "<p>Original note</p>"
	if drift {
		body = "Changed source note"
	}
	notes := []map[string]any{
		{"id": 1, "note": body, "userId": 55, "datetime": "2009-01-01 10:00:00", "rowStatus": 1, "userCompanyId": 7},
		{"id": 2, "note": "Deleted note", "userId": 999, "datetime": "0000-00-00 00:00:00", "rowStatus": 0},
		{"id": 3, "note": "Deleted ownership", "userId": 55, "datetime": "2010-01-01 10:00:00", "rowStatus": 1},
		{"id": 4, "note": "Shared context", "userId": 55, "rowStatus": 1},
		{"id": 5, "note": "Unlinked note", "rowStatus": 1},
	}
	links := []map[string]any{
		{"id": 1, "noteId": 1, "noteForTable": 2, "noteForId": 101, "rowStatus": 1},
		{"id": 2, "noteId": 2, "noteForTable": 2, "noteForId": 101, "rowStatus": 1},
		{"id": 3, "noteId": 3, "noteForTable": 2, "noteForId": 101, "rowStatus": 0},
		{"id": 4, "noteId": 4, "noteForTable": 2, "noteForId": 101, "rowStatus": 1},
		{"id": 5, "noteId": 4, "noteForTable": 1, "noteForId": 101, "rowStatus": 1},
		{"id": 6, "noteId": 888, "noteForTable": 2, "noteForId": 101, "rowStatus": 1},
		{"id": 7, "noteId": 1, "noteForTable": 2, "noteForId": 101, "rowStatus": 0},
	}
	columns := map[string][]migration.Column{"note": {}, "notelookup": {}}
	for _, key := range []string{"id", "note", "userId", "datetime", "rowStatus", "userCompanyId"} {
		columns["note"] = append(columns["note"], migration.Column{Name: key, Type: "test"})
	}
	for _, key := range []string{"id", "noteId", "noteForTable", "noteForId", "rowStatus"} {
		columns["notelookup"] = append(columns["notelookup"], migration.Column{Name: key, Type: "test"})
	}
	var out bytes.Buffer
	e := json.NewEncoder(&out)
	if err := e.Encode(migration.Header{Kind: "header", Version: 1, Source: "doa_manager_notes", CapturedAt: time.Now().UTC(), Columns: columns}); err != nil {
		t.Fatal(err)
	}
	for i, rows := range [][]map[string]any{notes, links} {
		for _, r := range rows {
			_ = e.Encode(map[string]any{"kind": "row", "table": migration.NoteTables[i], "data": r})
		}
		_ = e.Encode(map[string]any{"kind": "table_end", "table": migration.NoteTables[i], "count": len(rows)})
	}
	_ = e.Encode(map[string]any{"kind": "complete"})
	path := filepath.Join(t.TempDir(), "notes.ndjson")
	if err := os.WriteFile(path, out.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}
func verifyCampaignNotes(t *testing.T, db *sql.DB, actor models.StaffProfile) {
	ctx := context.Background()
	path := noteFixture(t, false)
	imported, err := migration.ImportNotes(ctx, db, path)
	if err != nil || imported.Counts["note"] != 5 || imported.Counts["notelookup"] != 7 {
		t.Fatal("note import failed", err)
	}
	repeat, err := migration.ImportNotes(ctx, db, path)
	if err != nil || !repeat.Existing {
		t.Fatal("note replay not idempotent", err)
	}
	s := services.NewNoteService(postgres.NewNotes(db))
	list, err := s.List(ctx, actor, 101, models.NoteFilter{})
	if err != nil || list.Total != 2 || list.Items[0].Author != "Legacy Owner" || list.Items[0].SourceDate != "2009-01-01 10:00:00" {
		t.Fatalf("history/author/ownership lost: %+v %v", list, err)
	}
	var current, raw int
	_ = db.QueryRow("SELECT (SELECT snapshot_id FROM legacy.current_snapshot),(SELECT count(*) FROM campaign.note_source)").Scan(&current, &raw)
	if raw != 12 {
		t.Fatal("unlinked/shared/orphan source evidence lost")
	}
	deleted, err := s.List(ctx, actor, 101, models.NoteFilter{State: "deleted"})
	if err != nil || deleted.Total != 2 || deleted.Items[0].DeletedAt != nil || !(deleted.Items[0].LinkDeleted || deleted.Items[1].LinkDeleted) {
		t.Fatal("independent deletion states lost", err)
	}
	for _, role := range []string{"vendor", "staff", ""} {
		if _, err = s.List(ctx, models.StaffProfile{ID: 1, Role: role}, 101, models.NoteFilter{}); !errors.Is(err, services.ErrForbidden) {
			t.Fatal("note policy bypass")
		}
	}
	for _, f := range []models.NoteFilter{{Sort: "datetime;DROP"}, {State: "active"}, {Query: "\x00"}, {Page: -1}} {
		if _, err = s.List(ctx, actor, 101, f); !errors.Is(err, services.ErrInvalidFilter) {
			t.Fatal("invalid note filter accepted")
		}
	}
	old := list.Items[0]
	unchanged, err := s.Change(ctx, actor, 101, old.ID, "updated", models.NoteChange{Revision: old.Revision, Body: old.Body})
	if err != nil || unchanged.Revision != old.Revision || unchanged.Body != old.Body {
		t.Fatal("unchanged source rewritten", err)
	}
	if _, err = s.Get(ctx, actor, 102, old.ID); !errors.Is(err, services.ErrNotFound) {
		t.Fatal("cross campaign note exposed", err)
	}
	for _, n := range list.Items {
		if n.Shared {
			if _, err = s.Change(ctx, actor, 101, n.ID, "updated", models.NoteChange{Revision: n.Revision, Body: "unexpected shared edit"}); !errors.Is(err, services.ErrConflict) {
				t.Fatal("shared ownership changed", err)
			}
		}
	}
	for _, n := range deleted.Items {
		restored, e := s.Change(ctx, actor, 101, n.ID, "restored", models.NoteChange{Revision: n.Revision})
		if e != nil || restored.IsDeleted {
			t.Fatal("source note/link restore failed", e)
		}
	}
	key := strings.Repeat("a", 32)
	change := models.NoteChange{Body: "<p>New <strong>decision</strong></p><script>bad()</script>", RequestKey: key}
	created, err := s.Change(ctx, actor, 101, 0, "created", change)
	if err != nil || strings.Contains(created.Body, "script") || created.Author != "Fixture Admin" {
		t.Fatal("create sanitization/actor failed", err)
	}
	replay, err := s.Change(ctx, actor, 101, 0, "created", change)
	if err != nil || replay.ID != created.ID {
		t.Fatal("replayed creation duplicated note", err)
	}
	change.Body = "different"
	if _, err = s.Change(ctx, actor, 101, 0, "created", change); !errors.Is(err, services.ErrConflict) {
		t.Fatal("reused creation key silently accepted different content", err)
	}
	if _, err = s.Change(ctx, actor, 102, 0, "created", models.NoteChange{Body: "Deleted campaign", RequestKey: strings.Repeat("b", 32)}); !errors.Is(err, services.ErrDeleted) {
		t.Fatal("deleted campaign note created", err)
	}
	for _, body := range []string{"", "<p>&nbsp;</p>", strings.Repeat("x", 100001), "\x00"} {
		if _, err = s.Change(ctx, actor, 101, created.ID, "updated", models.NoteChange{Revision: created.Revision, Body: body}); err == nil {
			t.Fatal("invalid note accepted")
		}
	}
	outcomes := make(chan error, 2)
	for _, body := range []string{"Concurrent A", "Concurrent B"} {
		go func(body string) {
			_, e := s.Change(ctx, actor, 101, created.ID, "updated", models.NoteChange{Revision: created.Revision, Body: body})
			outcomes <- e
		}(body)
	}
	a, b := <-outcomes, <-outcomes
	if !((a == nil && errors.Is(b, services.ErrConflict)) || (b == nil && errors.Is(a, services.ErrConflict))) {
		t.Fatal("lost concurrent note update", a, b)
	}
	updated, err := s.Get(ctx, actor, 101, created.ID)
	if err != nil {
		t.Fatal(err)
	}
	removed, err := s.Change(ctx, actor, 101, created.ID, "deleted", models.NoteChange{Revision: updated.Revision})
	if err != nil || !removed.IsDeleted || removed.DeletedAt == nil {
		t.Fatal("soft delete failed", err)
	}
	if _, err = s.Change(ctx, actor, 101, created.ID, "updated", models.NoteChange{Revision: removed.Revision, Body: "cannot edit deleted"}); !errors.Is(err, services.ErrDeleted) {
		t.Fatal("deleted note edited", err)
	}
	restored, err := s.Change(ctx, actor, 101, created.ID, "restored", models.NoteChange{Revision: removed.Revision})
	if err != nil || restored.IsDeleted || restored.Body != updated.Body {
		t.Fatal("restore lost content", err)
	}
	history, err := s.History(ctx, actor, 101, created.ID, 1)
	if err != nil || history.Total != 4 {
		t.Fatal("audit count incorrect", history.Total, err)
	}
	var events int
	if err = db.QueryRow(`SELECT count(*) FROM activity.events WHERE operation_key LIKE $1`, "campaign:note:"+strconv.FormatInt(created.ID, 10)+":%").Scan(&events); err != nil || events != 4 {
		t.Fatal("activity/audit not atomic", events, err)
	}
	newer := noteFixture(t, false)
	if _, err = migration.ImportNotes(ctx, db, newer); err != nil {
		t.Fatal("unchanged source refresh blocked", err)
	}
	if _, err = migration.ImportNotes(ctx, db, noteFixture(t, true)); err == nil {
		t.Fatal("source drift overwrote notes")
	}
	rawFile, _ := os.ReadFile(path)
	for _, data := range [][]byte{bytes.Replace(rawFile, []byte(`"count":5`), []byte(`"count":99`), 1), bytes.Replace(rawFile, []byte("{\"kind\":\"complete\"}\n"), nil, 1)} {
		bad := filepath.Join(t.TempDir(), "bad.ndjson")
		_ = os.WriteFile(bad, data, 0600)
		if _, err = migration.ImportNotes(ctx, db, bad); err == nil {
			t.Fatal("corrupt note import accepted")
		}
	}
	final, _ := s.Get(ctx, actor, 101, created.ID)
	if final.Revision != restored.Revision || final.Body != restored.Body {
		t.Fatal("import overwrote native edits")
	}
	var after int
	_ = db.QueryRow("SELECT snapshot_id FROM legacy.current_snapshot").Scan(&after)
	if after != current {
		t.Fatal("notes switched active campaign/RFP snapshot")
	}
	// A failed audit must roll back the note write and its revision.
	if _, err = db.Exec(`CREATE FUNCTION campaign.reject_note_audit() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'test audit failure'; END $$;CREATE TRIGGER reject_note_audit BEFORE INSERT ON campaign.note_audit FOR EACH ROW EXECUTE FUNCTION campaign.reject_note_audit()`); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Change(ctx, actor, 101, created.ID, "updated", models.NoteChange{Revision: final.Revision, Body: "must roll back"}); err == nil {
		t.Fatal("audit failure accepted")
	}
	rolledBack, _ := s.Get(ctx, actor, 101, created.ID)
	if rolledBack.Revision != final.Revision || rolledBack.Body != final.Body {
		t.Fatal("audit failure left a partial write")
	}
	if _, err = db.Exec(`DROP TRIGGER reject_note_audit ON campaign.note_audit;DROP FUNCTION campaign.reject_note_audit()`); err != nil {
		t.Fatal(err)
	}
	ids := make(chan int64, 2)
	errs := make(chan error, 2)
	for range 2 {
		go func() {
			n, e := s.Change(ctx, actor, 101, 0, "created", models.NoteChange{Body: "One concurrent creation", RequestKey: strings.Repeat("c", 32)})
			ids <- n.ID
			errs <- e
		}()
	}
	aID, bID := <-ids, <-ids
	if aID == 0 || aID != bID {
		t.Fatal("concurrent creation duplicated notes")
	}
	if e := <-errs; e != nil {
		t.Fatal(e)
	}
	if e := <-errs; e != nil {
		t.Fatal(e)
	}
	// Stable pagination and literal search need more than one page of notes.
	for i := range 27 {
		_, e := s.Change(ctx, actor, 101, 0, "created", models.NoteChange{Body: "Pagination needle " + strconv.Itoa(i), RequestKey: strings.Repeat("d", 30) + strconv.Itoa(100+i)})
		if e != nil {
			t.Fatal(e)
		}
	}
	firstPage, e := s.List(ctx, actor, 101, models.NoteFilter{Query: "Pagination needle"})
	if e != nil || firstPage.Total != 27 || len(firstPage.Items) != 25 {
		t.Fatal("first note page incorrect", e)
	}
	lastPage, e := s.List(ctx, actor, 101, models.NoteFilter{Query: "Pagination needle", Page: 2})
	if e != nil || lastPage.Total != 27 || len(lastPage.Items) != 2 || firstPage.Items[24].ID == lastPage.Items[0].ID {
		t.Fatal("note pagination lost/repeated rows", e)
	}
	literal, e := s.List(ctx, actor, 101, models.NoteFilter{Query: "%"})
	if e != nil || literal.Total != 0 {
		t.Fatal("note search interpreted SQL wildcard", e)
	}
	report, e := migration.VerifyNotes(ctx, db)
	if e != nil || report.SourceNotes != 5 || report.SourceLinks != 7 || report.FieldDifferences != 0 || report.LinkDifferences != 0 || report.MissingNotes != 1 || report.SharedNotes != 1 {
		t.Fatalf("note aggregate reconciliation lost exceptions: %+v %v", report, e)
	}
}
