package migration_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"gohst/app/migration"
	"gohst/app/models"
	"gohst/app/repositories/postgres"
	"gohst/app/services"
	"os"
	"strings"
	"sync"
	"testing"
)

// Mutations run only against the real-data harness's disposable database.
func TestRealActivity(t *testing.T) {
	if os.Getenv("DOA_REAL_CRM_FIXTURE") == "" || os.Getenv("DOA_TEST_DATABASE_DSN") == "" {
		t.Skip("run scripts/verify_crm_real_data.py")
	}
	db, err := sql.Open("postgres", os.Getenv("DOA_TEST_DATABASE_DSN"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	var database string
	if err = db.QueryRow("SELECT current_database()").Scan(&database); err != nil || !strings.HasPrefix(database, "doamanager_slice_test_") {
		t.Fatal("requires disposable database")
	}
	repo := postgres.NewActivity(db)
	s := services.NewActivityService(repo, nil)
	actor := models.StaffProfile{Role: "admin"}
	other := models.StaffProfile{Role: "admin"}
	if err = db.QueryRow("SELECT id FROM users WHERE email=$1", os.Getenv("DOA_ACTIVITY_STAFF_EMAIL")).Scan(&actor.ID); err != nil {
		t.Fatal(err)
	}
	if err = db.QueryRow("SELECT id FROM users WHERE email='crm-verification@example.invalid'").Scan(&other.ID); err != nil {
		t.Fatal(err)
	}
	var sourceEvents, sourceNotifications, typedEvents, typedNotifications int64
	if err = db.QueryRow(`SELECT (SELECT count(*) FROM legacy.records WHERE snapshot_id=(SELECT snapshot_id FROM legacy.current_snapshot) AND source_table='activity_feed_event'),(SELECT count(*) FROM legacy.records WHERE snapshot_id=(SELECT snapshot_id FROM legacy.current_snapshot) AND source_table='activity_feed_notification'),(SELECT count(*) FROM activity.events WHERE legacy_event_id IS NOT NULL),(SELECT count(*) FROM activity.notifications WHERE legacy_notification_id IS NOT NULL)`).Scan(&sourceEvents, &sourceNotifications, &typedEvents, &typedNotifications); err != nil {
		t.Fatal(err)
	}
	if sourceEvents != typedEvents || sourceNotifications != typedNotifications || sourceEvents < 1000 {
		t.Fatal("historical rows missing")
	}
	settings, err := s.Settings(ctx, actor)
	if err != nil || !settings.LegacyLinked {
		t.Fatal("reviewed staff profile not linked", err)
	}
	var defaultScope string
	if err = db.QueryRow(`SELECT data->>'deliveryScope' FROM legacy.records WHERE snapshot_id=(SELECT snapshot_id FROM legacy.current_snapshot) AND source_table='activity_notification_preference' AND data->>'userId'='51' AND data->>'eventType'='*'`).Scan(&defaultScope); err != nil || settings.DefaultScope != defaultScope {
		t.Fatal("source default lost", err)
	}
	catalog, err := s.Catalog(ctx, actor)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	recorded := 0
	for _, o := range catalog.Events {
		seen[o.Code] = true
		if o.Count > 0 {
			recorded++
		}
		if o.Count > 0 {
			p, err := s.List(ctx, actor, models.ActivityFilter{EventType: o.Code, Limit: 2})
			if err != nil || len(p.Items) == 0 || p.Items[0].EventType != o.Code {
				t.Fatalf("unreadable type %s: %v", o.Code, err)
			}
		}
	}
	if recorded < 31 || !seen["play_logs_upload"] || !seen["proposal_intake_received"] {
		t.Fatal("observed or configured event type omitted")
	}
	p, err := s.List(ctx, actor, models.ActivityFilter{Limit: 3})
	if err != nil || !p.HasMore {
		t.Fatal("first page", err)
	}
	next, err := s.List(ctx, actor, models.ActivityFilter{Limit: 3, BeforeID: p.NextID})
	if err != nil || next.Items[0].ID >= p.NextID {
		t.Fatal("cursor duplicate", err)
	}
	e := p.Items[0]
	if _, err = s.Event(ctx, actor, e.ID); err != nil {
		t.Fatal("event detail", err)
	}
	raw, _ := json.Marshal(e)
	if strings.Contains(string(raw), "metadataJson") || strings.Contains(string(raw), "thumbnail_source") || strings.Contains(string(raw), "source_link") {
		t.Fatal("private source exposed")
	}
	// Legacy IDs are separate from login IDs; an unrelated staff login cannot adopt another user's inbox.
	if err = repo.LinkLegacyProfile(ctx, other.ID, 51); !errors.Is(err, services.ErrNotFound) {
		t.Fatal("email mismatch allowed identity adoption", err)
	}
	before, err := s.Inbox(ctx, actor, 0, 5)
	if err != nil || len(before.Items) == 0 {
		t.Fatal("historical inbox", err)
	}
	otherInbox, err := s.Inbox(ctx, other, 0, 5)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.MarkRead(ctx, other, []int64{before.Items[0].NotificationID}, 0); !errors.Is(err, services.ErrNotFound) {
		t.Fatal("marked another staff inbox", err)
	}
	afterOther, _ := s.Counts(ctx, other)
	if afterOther.Unread != otherInbox.Unread {
		t.Fatal("foreign inbox mutation")
	}
	// Revision conflict permits exactly one concurrent writer and retains unrelated overrides.
	all := "all"
	change := models.NotificationChanges{Revision: settings.Revision, DefaultScope: "none", Overrides: map[string]*string{"play_logs_upload": &all}}
	outcomes := make(chan error, 2)
	var wg sync.WaitGroup
	for range 2 {
		wg.Add(1)
		go func() { defer wg.Done(); _, err := s.SaveSettings(ctx, actor, change); outcomes <- err }()
	}
	wg.Wait()
	close(outcomes)
	success, conflict := 0, 0
	for err := range outcomes {
		if err == nil {
			success++
		} else if errors.Is(err, services.ErrConflict) {
			conflict++
		} else {
			t.Fatal(err)
		}
	}
	if success != 1 || conflict != 1 {
		t.Fatal("settings writers not serialized")
	}
	revised, err := s.Settings(ctx, actor)
	if err != nil || revised.Overrides["play_logs_upload"] != "all" {
		t.Fatal("settings override lost", err)
	}
	for key, value := range settings.Overrides {
		if key != "play_logs_upload" && revised.Overrides[key] != value {
			t.Fatal("unrelated source override erased")
		}
	}
	// Direct shares bypass 'none', exclude the actor and are idempotent.
	initial, _ := s.Counts(ctx, actor)
	if err = s.Share(ctx, other, e.ID, []int64{actor.ID}); err != nil {
		t.Fatal("direct share", err)
	}
	if err = s.Share(ctx, other, e.ID, []int64{actor.ID}); err != nil {
		t.Fatal("share retry", err)
	}
	shared, _ := s.Counts(ctx, actor)
	if shared.Unread != initial.Unread+1 {
		t.Fatal("share duplicate or preference incorrectly blocked direct share")
	}
	// A high-water mark leaves arrivals after the rendered inbox unread.
	if _, err = s.MarkRead(ctx, actor, nil, initial.ThroughID); err != nil {
		t.Fatal(err)
	}
	remaining, _ := s.Counts(ctx, actor)
	if remaining.Unread != 1 {
		t.Fatalf("mark-all read a later arrival: %d", remaining.Unread)
	}
	// A domain write, event and recipients roll back together, then retry only once.
	draft := models.ActivityDraft{OperationKey: "verification:atomic:rollback", EventType: "company_updated", Category: "sales", SubjectType: "company", SubjectID: 1, ActorID: other.ID, Title: "Verification rollback", DirectAccounts: []int64{actor.ID}}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = postgres.PublishActivity(ctx, tx, draft); err != nil {
		tx.Rollback()
		t.Fatal(err)
	}
	tx.Rollback()
	var n int
	if err = db.QueryRow("SELECT count(*) FROM activity.events WHERE operation_key=$1", draft.OperationKey).Scan(&n); err != nil || n != 0 {
		t.Fatal("rollback leaked event", err)
	}
	for range 2 {
		tx, err = db.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = postgres.PublishActivity(ctx, tx, draft); err != nil {
			tx.Rollback()
			t.Fatal(err)
		}
		if err = tx.Commit(); err != nil {
			t.Fatal(err)
		}
	}
	current, _ := s.Counts(ctx, actor)
	if current.Unread != 2 {
		t.Fatal("retry duplicated or omitted notification")
	}
	// Reimport preserves current read states, saved settings, and all historical IDs.
	refreshed, err := migration.Import(ctx, db, realRefreshFixture(t, false, 1))
	if err != nil || refreshed.Existing {
		t.Fatal("source refresh", err)
	}
	preserved, _ := s.Settings(ctx, actor)
	counts, _ := s.Counts(ctx, actor)
	if preserved.Revision != revised.Revision || preserved.DefaultScope != "none" || counts.Unread != current.Unread {
		t.Fatal("import overwrote personal state")
	}
	// Restore historical subscriptions for subsequent browser checks in this disposable copy.
	overrides := map[string]*string{}
	for key := range preserved.Overrides {
		overrides[key] = nil
	}
	for key, value := range settings.Overrides {
		v := value
		overrides[key] = &v
	}
	if _, err = s.SaveSettings(ctx, actor, models.NotificationChanges{Revision: preserved.Revision, DefaultScope: settings.DefaultScope, Overrides: overrides}); err != nil {
		t.Fatal(err)
	}
	t.Logf("preserved %d source events, %d inbox rows, %d recorded event types; ownership, revisions, atomic publish, dedupe, high-water reads and import replay passed", sourceEvents, sourceNotifications, recorded)
}
