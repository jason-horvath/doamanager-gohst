package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"gohst/app/models"
	"gohst/app/planner"
	"gohst/app/recordaudit"
	"gohst/app/services"
	"reflect"
	"strings"
	"testing"
)

func verifyPlannerCoverage(t *testing.T, db *sql.DB, svc *services.PlannerService, a models.StaffProfile, before, after planner.Run) {
	t.Helper()
	ctx := recordaudit.WithAccount(context.Background(), a)
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	read := func(q planner.CoverageQuery) planner.PlanImpact {
		t.Helper()
		out, e := svc.Coverage(ctx, a, 101, before.ID, q)
		must(e)
		return out
	}
	counts := func() string {
		var v string
		must(db.QueryRow(`SELECT jsonb_build_array((SELECT count(*) FROM planner.reviews),(SELECT count(*) FROM planner.review_receipts),(SELECT count(*) FROM planner.provider_calls),(SELECT count(*) FROM campaign_media.entries),(SELECT count(*) FROM record_audit.events))::text`).Scan(&v))
		return v
	}
	original := counts()
	d := read(planner.CoverageQuery{})
	c := d.Counts
	if !d.MetadataFrozen || !d.ReadOnly || c.Active != 3 || c.Unused != 1 || c.Kept != 1 || c.Restored != 1 || c.New != 1 || c.Omitted != 2 || c.ActiveNotCaptured != 1 || c.ActiveEligibleOmitted != 1 || c.Planned != 3 || d.PlanTotals.TotalCost != "306.00" {
		t.Fatalf("Frozen baseline coverage %+v", d)
	}
	filtered := read(planner.CoverageQuery{State: "omitted", Eligibility: "not_captured"})
	if filtered.Total != 1 || filtered.Items[0].Board.ID != 5 || !reflect.DeepEqual(d.Counts, filtered.Counts) {
		t.Fatal("Filtered denominator/candidate attribution", filtered)
	}
	personal := read(planner.CoverageQuery{Basis: "review"})
	if personal.ReviewRevision != 1 || personal.Counts.Planned != 2 || personal.Counts.Kept != 1 || personal.Counts.Restored != 1 {
		t.Fatal("Personal review", personal)
	}
	var other models.StaffProfile
	other.Role = "admin"
	must(db.QueryRow(`SELECT id,auth_version FROM users WHERE email='other-review@example.invalid'`).Scan(&other.ID, &other.AuthVersion))
	otherCtx := recordaudit.WithAccount(context.Background(), other)
	empty, e := svc.Coverage(otherCtx, other, 101, before.ID, planner.CoverageQuery{Basis: "review"})
	must(e)
	if empty.Counts.Planned != 0 || empty.ReviewRevision != 0 || empty.Counts.ActiveMatchPercent == nil || *empty.Counts.ActiveMatchPercent != 0 || empty.Counts.PlanExistingPercent != nil {
		t.Fatal("Actor isolation or undefined ratio", empty)
	}
	if _, e = svc.Coverage(ctx, a, 1, before.ID, planner.CoverageQuery{}); !errors.Is(e, services.ErrNotFound) {
		t.Fatal("Cross-campaign", e)
	}
	if _, e = svc.Coverage(ctx, models.StaffProfile{ID: a.ID, Role: "vendor"}, 101, before.ID, planner.CoverageQuery{}); !errors.Is(e, services.ErrForbidden) {
		t.Fatal("Vendor scope", e)
	}
	if _, e = svc.Coverage(ctx, a, 101, before.ID, planner.CoverageQuery{Variant: "gemini"}); !errors.Is(e, services.ErrConflict) {
		t.Fatal("Invented alternative", e)
	}
	if _, e = svc.Coverage(ctx, a, 101, before.ID, planner.CoverageQuery{State: "invalid"}); !errors.Is(e, services.ErrInvalidFilter) {
		t.Fatal("Unknown filter", e)
	}
	raw, _ := json.Marshal(d)
	for _, field := range []string{"campaign_input", "features", "source_data", "vendorQuote", "privateKey"} {
		if strings.Contains(string(raw), field) {
			t.Fatal("Private/full snapshot leaked", field)
		}
	}
	// Native/source projection changes cannot rewrite frozen baseline labels.
	var snapshot int64
	var old sql.NullString
	must(db.QueryRow(`SELECT snapshot_id,name FROM readmodel.inventory WHERE id=5 ORDER BY snapshot_id DESC LIMIT 1`).Scan(&snapshot, &old))
	_, e = db.Exec(`UPDATE readmodel.inventory SET name='Changed after capture' WHERE snapshot_id=$1 AND id=5`, snapshot)
	must(e)
	changed := read(planner.CoverageQuery{State: "omitted", Eligibility: "not_captured"})
	if changed.Items[0].Board.Name != old.String {
		t.Fatal("Past coverage label changed", changed.Items[0])
	}
	_, stale := svc.Apply(ctx, a, 101, after.ID, planner.Command{RequestKey: "coverage-fixture-stale-baseline", Fingerprint: after.Fingerprint, Action: "add", Reason: "Reject changed baseline inventory metadata", BoardIDs: []int64{10001}})
	_, restore := db.Exec(`UPDATE readmodel.inventory SET name=$2 WHERE snapshot_id=$1 AND id=5`, snapshot, old)
	must(restore)
	if !errors.Is(stale, services.ErrConflict) {
		t.Fatal("Changed frozen baseline accepted", stale)
	}
	if counts() != original {
		t.Fatal("Coverage read mutated review/provider/Media/audit records")
	}
	t.Log("Verified frozen plan-impact counts, omitted-candidate attribution, exact plan totals, personal review/actor isolation, archive access, no writes, safe compact payload and stale baseline revalidation")
}
