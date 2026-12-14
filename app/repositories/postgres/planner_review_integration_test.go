package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"gohst/app/models"
	"gohst/app/planner"
	"gohst/app/recordaudit"
	"gohst/app/services"
	"sync"
	"testing"
)

// Called only by the guarded disposable Signal fixture, before its Media mutations.
func verifyPlannerReviews(t *testing.T, db *sql.DB, svc *services.PlannerService, a models.StaffProfile, before, after planner.Run) {
	t.Helper()
	ctx := recordaudit.WithAccount(context.Background(), a)
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	get := func(run int64) planner.Review {
		t.Helper()
		out, e := svc.Review(ctx, a, 101, run)
		must(e)
		return out
	}
	first := get(before.ID)
	if first.Revision != 0 || len(first.Boards) != 0 {
		t.Fatal("Reading created a review", first)
	}
	input := planner.ReviewCommand{RequestKey: "review-fixture-save-first", Fingerprint: before.Fingerprint, BoardIDs: []int64{10002, 10001}, View: planner.CardQuery{State: "all", Sort: "rank"}}
	saved, e := svc.SaveReview(ctx, a, 101, before.ID, input)
	must(e)
	if saved.Revision != 1 {
		t.Fatal(saved)
	}
	replay, e := svc.SaveReview(ctx, a, 101, before.ID, input)
	must(e)
	if !replay.Replayed || replay.Revision != 1 {
		t.Fatal("Replay changed review", replay)
	}
	input.BoardIDs = []int64{10003}
	if _, e = svc.SaveReview(ctx, a, 101, before.ID, input); !errors.Is(e, services.ErrConflict) {
		t.Fatal("Changed replay accepted", e)
	}
	input.RequestKey = "review-fixture-stale-first"
	if _, e = svc.SaveReview(ctx, a, 101, before.ID, input); !errors.Is(e, services.ErrConflict) {
		t.Fatal("Stale revision accepted", e)
	}
	input.BoardIDs = []int64{10001, 10001}
	if _, e = svc.SaveReview(ctx, a, 101, before.ID, input); !errors.Is(e, services.ErrInvalidFilter) {
		t.Fatal("Duplicate board accepted", e)
	}
	input.Revision = 1
	input.BoardIDs = []int64{9999999}
	if _, e = svc.SaveReview(ctx, a, 101, before.ID, input); e == nil {
		t.Fatal("Unknown board accepted")
	}
	input.BoardIDs = []int64{10001, 10002}
	input.RequestKey = "review-fixture-no-op-first"
	saved, e = svc.SaveReview(ctx, a, 101, before.ID, input)
	must(e)
	if saved.Revision != 1 {
		t.Fatal("No-op invented revision")
	}
	var b models.StaffProfile
	b.Role = "admin"
	must(db.QueryRow(`INSERT INTO users(firstname,lastname,email,password_hash,role_id)VALUES('Other','Reviewer','other-review@example.invalid','unused',(SELECT id FROM roles WHERE name='admin'))RETURNING id,auth_version`).Scan(&b.ID, &b.AuthVersion))
	otherctx := recordaudit.WithAccount(context.Background(), b)
	empty, e := svc.Review(otherctx, b, 101, before.ID)
	must(e)
	if empty.Revision != 0 || len(empty.Boards) != 0 {
		t.Fatal("Another actor's checks leaked")
	}
	if _, e = svc.Review(ctx, a, 1, before.ID); !errors.Is(e, services.ErrNotFound) {
		t.Fatal("Cross-campaign review", e)
	}
	vendor := models.StaffProfile{ID: a.ID, Role: "vendor"}
	if _, e = svc.Review(ctx, vendor, 101, before.ID); !errors.Is(e, services.ErrForbidden) {
		t.Fatal("Vendor review", e)
	}
	input = planner.ReviewCommand{RequestKey: "review-fixture-save-second", Fingerprint: after.Fingerprint, BoardIDs: []int64{10002, 10003}, View: planner.CardQuery{State: "recommended", Sort: "cost", MarketID: 1, Query: "SIGNAL"}}
	_, e = svc.SaveReview(ctx, a, 101, after.ID, input)
	must(e)
	comparison, e := svc.Compare(ctx, a, 101, after.ID, planner.ComparisonQuery{OtherRun: before.ID, Basis: "review"})
	must(e)
	if comparison.Added != 1 || comparison.Removed != 1 || comparison.Retained != 1 || comparison.CostDelta != "2.00" || comparison.Before.ReviewRevision != 1 || comparison.After.ReviewRevision != 1 {
		t.Fatal("Review comparison", comparison)
	}
	if _, e = svc.Compare(ctx, a, 1, after.ID, planner.ComparisonQuery{OtherRun: before.ID}); !errors.Is(e, services.ErrNotFound) {
		t.Fatal("Cross-campaign compare", e)
	}
	// Two tabs race with the same base revision. Exactly one different edit wins.
	var wg sync.WaitGroup
	results := make(chan error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			cmd := input
			cmd.RequestKey = fmt.Sprintf("review-fixture-race-command-%d", i)
			cmd.Revision = 1
			cmd.View.Query = fmt.Sprintf("tab-%d", i)
			_, err := svc.SaveReview(ctx, a, 101, after.ID, cmd)
			results <- err
		}(i)
	}
	wg.Wait()
	close(results)
	success, conflict := 0, 0
	for err := range results {
		if err == nil {
			success++
		} else if errors.Is(err, services.ErrConflict) {
			conflict++
		} else {
			t.Fatal(err)
		}
	}
	if success != 1 || conflict != 1 || get(after.ID).Revision != 2 {
		t.Fatal("Concurrent review overwrite", success, conflict)
	}
	// Receipt retries concurrently observe the same winner, without extra revisions.
	input.RequestKey = "review-fixture-retry-concurrent"
	input.Revision = 2
	input.View.Query = "same concurrent edit"
	receipts := make(chan planner.ReviewReceipt, 2)
	errs := make(chan error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r, e := svc.SaveReview(ctx, a, 101, after.ID, input)
			receipts <- r
			errs <- e
		}()
	}
	wg.Wait()
	close(receipts)
	close(errs)
	for err := range errs {
		must(err)
	}
	replays := 0
	for r := range receipts {
		if r.Replayed {
			replays++
		}
		if r.Revision != 3 {
			t.Fatal(r)
		}
	}
	if replays != 1 {
		t.Fatal("Concurrent retry receipts", replays)
	}
	// Failing the shared audit capture rolls back both review and receipt.
	_, e = db.Exec(`CREATE FUNCTION planner.fail_review_audit()RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'review audit fixture';END $$;CREATE TRIGGER fixture_review_audit AFTER INSERT ON record_audit.events FOR EACH ROW WHEN(NEW.relation='planner.reviews')EXECUTE FUNCTION planner.fail_review_audit()`)
	must(e)
	input.RequestKey = "review-fixture-audit-failure"
	input.Revision = 3
	input.BoardIDs = []int64{10005}
	_, failed := svc.SaveReview(ctx, a, 101, after.ID, input)
	_, e = db.Exec(`DROP TRIGGER fixture_review_audit ON record_audit.events;DROP FUNCTION planner.fail_review_audit()`)
	must(e)
	if failed == nil || get(after.ID).Revision != 3 {
		t.Fatal("Audit failure did not roll back review")
	}
	var count int
	must(db.QueryRow(`SELECT count(*) FROM planner.review_receipts WHERE request_key='review-fixture-audit-failure'`).Scan(&count))
	if count != 0 {
		t.Fatal("Receipt survived failed audit")
	}
	var creator, updater int64
	must(db.QueryRow(`SELECT created_by,updated_by FROM planner.reviews WHERE run_id=$1 AND actor_id=$2`, after.ID, a.ID).Scan(&creator, &updater))
	if creator != a.ID || updater != a.ID {
		t.Fatal("Review actor metadata lost")
	}
	must(svc.Cancel(ctx, a, 101, before.ID, true))
	if !get(before.ID).ReadOnly {
		t.Fatal("Archived review is mutable")
	}
	input.Fingerprint = before.Fingerprint
	input.Revision = 1
	input.RequestKey = "review-fixture-archived-change"
	if _, e = svc.SaveReview(ctx, a, 101, before.ID, input); !errors.Is(e, services.ErrConflict) {
		t.Fatal("Archived review changed", e)
	}
	_, e = svc.Compare(ctx, a, 101, after.ID, planner.ComparisonQuery{OtherRun: before.ID, Basis: "recommended"})
	must(e)
	t.Log("Verified durable actor-owned reviews, exact comparison, replay/no-op, cross-campaign access, CAS races, atomic audit rollback and archived read-only history")
}
