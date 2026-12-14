package migration_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"gohst/app/models"
	"gohst/app/repositories/postgres"
	"gohst/app/services"
	"os"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"testing"
)

func coverageTestDB(t *testing.T) (*sql.DB, *services.AccountService, models.StaffProfile) {
	t.Helper()
	if os.Getenv("DOA_ALLOW_COVERAGE_MUTATIONS") != "1" {
		t.Skip("run scripts/verify_rfp_coverage.py")
	}
	db, e := sql.Open("postgres", os.Getenv("DOA_TEST_DATABASE_DSN"))
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { db.Close() })
	var name string
	if e = db.QueryRow("SELECT current_database()").Scan(&name); e != nil || !strings.HasPrefix(name, "doamanager_slice_test_") {
		t.Fatal("disposable database only", e)
	}
	a, e := services.NewAccountService(postgres.NewAccounts(db))
	if e != nil {
		t.Fatal(e)
	}
	staff, e := a.Authenticate(context.Background(), os.Getenv("DOA_BROWSER_STAFF_EMAIL"), os.Getenv("DOA_BROWSER_STAFF_PASSWORD"))
	if e != nil {
		t.Fatal(e)
	}
	return db, a, staff
}
func TestRealRFPCoverageSource(t *testing.T) {
	db, _, staff := coverageTestDB(t)
	ctx := context.Background()
	svc := services.NewRFPCoverageService(postgres.NewRFPCoverage(db))
	raw, e := os.ReadFile(os.Getenv("DOA_COVERAGE_EXPECTED"))
	if e != nil {
		t.Fatal(e)
	}
	var expected struct {
		Coverage struct {
			Rows []struct {
				CompanyID int64 `json:"companyId"`
			}
			Totals map[string]int64
		}
		Canonical []struct {
			ID        int64
			Company   int64
			Available *int
			Evidence  *int64
		} `json:"canonical_boards"`
		Maps map[string]struct {
			IDs     []int64 `json:"awaiting_ids"`
			Payload struct {
				TargetCount int64 `json:"targetPointCount"`
				Points      []struct {
					ID int64 `json:"billboardId"`
				}
			}
		}
	}
	if e = json.Unmarshal(raw, &expected); e != nil {
		t.Fatal(e)
	}
	d, e := svc.Coverage(ctx, staff, 28536, models.RFPCoverageFilter{})
	if e != nil {
		t.Fatal(e)
	}
	wantVendors := []int64{}
	for _, v := range expected.Coverage.Rows {
		wantVendors = append(wantVendors, v.CompanyID)
	}
	gotVendors := []int64{}
	for _, v := range d.Vendors {
		gotVendors = append(gotVendors, v.ID)
	}
	sort.Slice(wantVendors, func(i, j int) bool { return wantVendors[i] < wantVendors[j] })
	sort.Slice(gotVendors, func(i, j int) bool { return gotVendors[i] < gotVendors[j] })
	if !reflect.DeepEqual(wantVendors, gotVendors) {
		t.Fatal("source queue vendor cohort differs", wantVendors, gotVendors)
	}
	want := map[int64]int{}
	yes, no, waiting := int64(0), int64(0), int64(0)
	for _, b := range expected.Canonical {
		value := 0
		if b.Available != nil {
			value = *b.Available
		}
		want[b.ID] = value
		switch value {
		case 1:
			yes++
		case 2:
			no++
		default:
			waiting++
		}
	}
	if d.Totals.Boards != int64(len(want)) || d.Totals.Yes != yes || d.Totals.No != no || d.Totals.Unanswered != waiting {
		t.Fatal("independent MySQL physical-board counts differ", d.Totals, len(want), yes, no, waiting)
	}
	all := map[int64]int{}
	for page := 1; ; page++ {
		m, e := svc.Map(ctx, staff, 28536, models.RFPCoverageFilter{Page: page}, false)
		if e != nil {
			t.Fatal(e)
		}
		for _, b := range m.Points {
			if _, exists := all[b.ID]; exists {
				t.Fatal("duplicate map board")
			}
			all[b.ID] = b.Available
		}
		if !m.HasMore {
			break
		}
	}
	if !reflect.DeepEqual(all, want) {
		t.Fatal("map/board summary scope drift")
	}
	mapsCompared := 0
	for id, v := range expected.Maps {
		company, _ := strconv.ParseInt(id, 10, 64)
		m, e := svc.Map(ctx, staff, 28536, models.RFPCoverageFilter{CompanyID: company, State: "waiting", Page: 1}, false)
		if e != nil {
			t.Fatal(e)
		}
		got := []int64{}
		for _, p := range m.Points {
			got = append(got, p.ID)
		}
		sort.Slice(got, func(i, j int) bool { return got[i] < got[j] })
		sort.Slice(v.IDs, func(i, j int) bool { return v.IDs[i] < v.IDs[j] })
		if !reflect.DeepEqual(got, v.IDs) {
			t.Fatal("source awaiting-map IDs differ", company, len(got), len(v.IDs))
		}
		mapsCompared++
	}
	targets, e := svc.Map(ctx, staff, 28536, models.RFPCoverageFilter{Page: 1}, true)
	if e != nil || targets.Mapped != 12 {
		t.Fatal("original target points differ", e, targets.Total, targets.Mapped)
	}
	f := models.RFPCoverageFilter{Query: "%_literal_no_match", Page: 1}
	empty, e := svc.Coverage(ctx, staff, 28536, f)
	if e != nil || empty.Total != 0 || empty.Totals != d.Totals {
		t.Fatal("literal search changed denominator", e)
	}
	// Every source/deleted answer remains available through paginated evidence.
	var board, history int64
	if e = db.QueryRow(`SELECT unit_id,count(*) FROM readmodel.rfp_availability a JOIN legacy.current_snapshot s ON s.snapshot_id=a.snapshot_id WHERE campaign_id=28536 GROUP BY unit_id ORDER BY count(*) DESC LIMIT 1`).Scan(&board, &history); e != nil {
		t.Fatal(e)
	}
	h, e := svc.Evidence(ctx, staff, 28536, board, 1)
	if e != nil || h.Total != history {
		t.Fatal("source history lost", e)
	}
	if _, e = svc.Coverage(ctx, models.StaffProfile{ID: staff.ID, Role: "vendor", AuthVersion: staff.AuthVersion}, 28536, models.RFPCoverageFilter{}); !errors.Is(e, services.ErrForbidden) {
		t.Fatal("vendor saw staff coverage", e)
	}
	stale := staff
	stale.AuthVersion++
	if _, e = svc.Map(ctx, stale, 28536, models.RFPCoverageFilter{Page: 1}, true); !errors.Is(e, services.ErrForbidden) {
		t.Fatal("stale account saw targets", e)
	}

	// Controlled derived-projection fixtures exercise policy edges; raw source stays immutable.
	var marketBackup string
	if e = db.QueryRow(`SELECT coalesce(jsonb_agg(to_jsonb(m)),'[]'::jsonb)::text FROM readmodel.campaign_markets m JOIN legacy.current_snapshot cs ON cs.snapshot_id=m.snapshot_id WHERE m.campaign_id=28536`).Scan(&marketBackup); e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec(`DELETE FROM readmodel.campaign_markets WHERE snapshot_id=(SELECT snapshot_id FROM legacy.current_snapshot) AND campaign_id=28536`); e != nil {
		t.Fatal(e)
	}
	unrestricted, edgeErr := svc.Coverage(ctx, staff, 28536, models.RFPCoverageFilter{})
	if _, e = db.Exec(`INSERT INTO readmodel.campaign_markets SELECT * FROM jsonb_populate_recordset(NULL::readmodel.campaign_markets,$1::jsonb)`, marketBackup); e != nil {
		t.Fatal(e)
	}
	if edgeErr != nil || unrestricted.Totals.Boards < d.Totals.Boards {
		t.Fatal("empty-market scope unexpectedly excluded boards", edgeErr)
	}
	var originalStatus int
	chosen := expected.Canonical[0].ID
	if e = db.QueryRow(`UPDATE readmodel.inventory SET row_status=0 WHERE snapshot_id=(SELECT snapshot_id FROM legacy.current_snapshot) AND id=$1 RETURNING 1`, chosen).Scan(&originalStatus); e != nil {
		t.Fatal(e)
	}
	deleted, edgeErr := svc.Coverage(ctx, staff, 28536, models.RFPCoverageFilter{})
	if _, e = db.Exec(`UPDATE readmodel.inventory SET row_status=1 WHERE snapshot_id=(SELECT snapshot_id FROM legacy.current_snapshot) AND id=$1`, chosen); e != nil {
		t.Fatal(e)
	}
	if edgeErr != nil || deleted.Totals.Boards != d.Totals.Boards-1 {
		t.Fatal("soft-deleted board included", edgeErr)
	}
	for _, b := range expected.Canonical {
		if b.Available != nil && *b.Available == 1 && b.Evidence != nil {
			if _, e = db.Exec(`UPDATE readmodel.rfp_availability SET available=0 WHERE snapshot_id=(SELECT snapshot_id FROM legacy.current_snapshot) AND id=$1`, *b.Evidence); e != nil {
				t.Fatal(e)
			}
			unknown, er := svc.Coverage(ctx, staff, 28536, models.RFPCoverageFilter{})
			if _, e = db.Exec(`UPDATE readmodel.rfp_availability SET available=1 WHERE snapshot_id=(SELECT snapshot_id FROM legacy.current_snapshot) AND id=$1`, *b.Evidence); e != nil {
				t.Fatal(e)
			}
			if er != nil || unknown.Totals.Unknown != d.Totals.Unknown+1 || unknown.Totals.Yes != d.Totals.Yes-1 || unknown.Totals.Unanswered != d.Totals.Unanswered+1 {
				t.Fatal("unknown answer fabricated availability", er)
			}
			break
		}
	}
	var originalDiscount bool
	if e = db.QueryRow(`SELECT discount_agency FROM readmodel.rfp_campaign_rules WHERE snapshot_id=(SELECT snapshot_id FROM legacy.current_snapshot) AND campaign_id=28536`).Scan(&originalDiscount); e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec(`UPDATE readmodel.rfp_campaign_rules SET discount_agency=true WHERE snapshot_id=(SELECT snapshot_id FROM legacy.current_snapshot) AND campaign_id=28536`); e != nil {
		t.Fatal(e)
	}
	discount, edgeErr := svc.Coverage(ctx, staff, 28536, models.RFPCoverageFilter{})
	if _, e = db.Exec(`UPDATE readmodel.rfp_campaign_rules SET discount_agency=$1 WHERE snapshot_id=(SELECT snapshot_id FROM legacy.current_snapshot) AND campaign_id=28536`, originalDiscount); e != nil {
		t.Fatal(e)
	}
	if edgeErr != nil || discount.Totals.Boards > d.Totals.Boards {
		t.Fatal("discount targeting expanded scope", edgeErr)
	}
	if _, e = db.Exec(`UPDATE crm.companies SET is_deleted=true WHERE id=6503`); e != nil {
		t.Fatal(e)
	}
	historical, edgeErr := svc.Coverage(ctx, staff, 28536, models.RFPCoverageFilter{})
	if _, e = db.Exec(`UPDATE crm.companies SET is_deleted=false WHERE id=6503`); e != nil {
		t.Fatal(e)
	}
	if edgeErr != nil || historical.Totals.Vendors != d.Totals.Vendors {
		t.Fatal("historical queue cohort vanished", edgeErr)
	}
	for _, v := range historical.Vendors {
		if v.ID == 6503 && v.Counts.Boards != 0 {
			t.Fatal("deleted vendor exposed current board scope")
		}
	}
	report := map[string]any{"campaign_id": 28536, "source_vendor_cohort": len(wantVendors), "canonical_totals": d.Totals, "original_php_totals": expected.Coverage.Totals, "physical_board_ids_compared": len(want), "source_awaiting_maps_compared": mapsCompared, "mapped_targets": targets.Mapped, "source_history_rows": history, "policy_edges": "empty markets, deleted inventory/company, unknown availability, discount restriction, literal search/denominators, stale accounts and vendor denials", "test_scope": "Full read-only source index, current actual-source campaign/inventory/availability in disposable DB; original PHP queue/map helpers and independent physical-board SQL"}
	b, _ := json.MarshalIndent(report, "", "  ")
	if e = os.WriteFile(os.Getenv("DOA_COVERAGE_EVIDENCE"), b, 0600); e != nil {
		t.Fatal(e)
	}
	t.Logf("Compared %d vendors, %d physical boards, %d source map sets and %d targets", len(wantVendors), len(want), mapsCompared, targets.Mapped)
}
func TestRealRFPCoverageNative(t *testing.T) {
	db, accounts, staff := coverageTestDB(t)
	ctx := context.Background()
	svc := services.NewRFPCoverageService(postgres.NewRFPCoverage(db))
	campaign, _ := strconv.ParseInt(os.Getenv("DOA_RFP_CAMPAIGN"), 10, 64)
	company, _ := strconv.ParseInt(os.Getenv("DOA_RFP_COMPANY"), 10, 64)
	unit, _ := strconv.ParseInt(os.Getenv("DOA_RFP_UNIT"), 10, 64)
	// RFP suite leaves a reopened draft and immutable submitted/declined history.
	m, e := svc.Map(ctx, staff, campaign, models.RFPCoverageFilter{CompanyID: company, Page: 1}, false)
	if e != nil {
		t.Fatal(e)
	}
	found := false
	for _, p := range m.Points {
		if p.ID == unit {
			found = true
			if p.Available != 1 {
				t.Fatal("draft/reopen erased submitted quote", p)
			}
		}
	}
	if !found {
		t.Fatal("submitted board missing from coverage")
	}
	d, e := svc.Coverage(ctx, staff, campaign, models.RFPCoverageFilter{})
	if e != nil {
		t.Fatal(e)
	}
	var current models.RFPCoverageVendor
	for _, v := range d.Vendors {
		if v.ID == company {
			current = v
		}
	}
	if !current.Native || current.Counts.Responded != 1 {
		t.Fatal("native publication/receipt missing", current)
	}
	before := m
	var originalDraft string
	if e = db.QueryRow(`SELECT data::text FROM rfp.draft_lines WHERE request_id=(SELECT id FROM rfp.requests WHERE campaign_id=$1 AND company_id=$2) AND unit_id=$3`, campaign, company, unit).Scan(&originalDraft); e != nil {
		t.Fatal(e)
	}
	var request int64
	if e = db.QueryRow(`SELECT id FROM rfp.requests WHERE campaign_id=$1 AND company_id=$2`, campaign, company).Scan(&request); e != nil {
		t.Fatal(e)
	}
	tx, e := db.Begin()
	if e != nil {
		t.Fatal(e)
	}
	defer tx.Rollback()
	if _, e = tx.Exec(`UPDATE rfp.draft_lines SET data=jsonb_set(data,'{available}','2') WHERE request_id=$1 AND unit_id=$2`, request, unit); e != nil {
		t.Fatal(e)
	}
	if e = tx.Commit(); e != nil {
		t.Fatal(e)
	}
	after, e := svc.Map(ctx, staff, campaign, models.RFPCoverageFilter{CompanyID: company, Page: 1}, false)
	if e != nil || !reflect.DeepEqual(before, after) {
		t.Fatal("draft changed response coverage", e)
	}
	if _, e = db.Exec(`UPDATE rfp.draft_lines SET data=$1 WHERE request_id=$2 AND unit_id=$3`, originalDraft, request, unit); e != nil {
		t.Fatal(e)
	}
	actor, e := accounts.Authenticate(ctx, os.Getenv("DOA_RFP_VENDOR_EMAIL"), os.Getenv("DOA_RFP_VENDOR_PASSWORD"))
	if e != nil { // harness sets email after this test; derive the explicitly linked account.
		if e = db.QueryRow(`SELECT u.id,u.auth_version FROM users u JOIN portal.memberships m ON m.account_id=u.id WHERE m.company_id=$1 AND m.state='active' LIMIT 1`, company).Scan(&actor.ID, &actor.AuthVersion); e != nil {
			t.Fatal(e)
		}
		actor.Role = "vendor"
	}
	if _, e = svc.Map(ctx, actor, campaign, models.RFPCoverageFilter{Page: 1}, false); !errors.Is(e, services.ErrForbidden) {
		t.Fatal("vendor read campaign-wide map", e)
	}
	// An actual decline receipt counts as a vendor response without invented No rows.
	tx, e = db.Begin()
	if e != nil {
		t.Fatal(e)
	}
	defer tx.Rollback()
	if _, e = tx.Exec(`INSERT INTO rfp.submissions(request_id,request_revision,actor_id,contact_id,outcome,note,decline_reason,lines,source_snapshot_id) SELECT q.id,999999,u.account_id,mc.contact_id,'declined','','Fixture decline','[]',q.source_snapshot_id FROM rfp.requests q JOIN portal.memberships u ON u.company_id=q.company_id AND u.state='active' JOIN portal.membership_contacts mc ON mc.membership_id=u.id WHERE q.id=$1 LIMIT 1`, request); e != nil {
		t.Fatal(e)
	}
	// Roll back fixture facts after checking via the same SQL-owned adapter is not enough;
	// commit this isolated receipt, verify counts, then remove only by rolling back the outer DB at harness cleanup.
	if e = tx.Commit(); e != nil {
		t.Fatal(e)
	}
	d, e = svc.Coverage(ctx, staff, campaign, models.RFPCoverageFilter{})
	if e != nil {
		t.Fatal(e)
	}
	for _, v := range d.Vendors {
		if v.ID == company && (v.Counts.No != current.Counts.No || !v.Declined || v.Counts.Responded != 1) {
			t.Fatal("decline fabricated board answers", v)
		}
	}
	// Leave immutable receipt in place; the browser's real submission supersedes it.
}
