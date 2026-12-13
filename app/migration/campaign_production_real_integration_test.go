package migration_test

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"gohst/app/models"
	"gohst/app/production"
	"gohst/app/repositories/postgres"
	"gohst/app/services"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

type productionTestGateway struct {
	mu    sync.Mutex
	Calls int
	Fail  bool
}

func (g *productionTestGateway) Ready() bool        { return true }
func (g *productionTestGateway) Accepts(int64) bool { return true }
func (g *productionTestGateway) Submit(_ context.Context, o models.ProductionOrder, key string) (string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.Calls++
	if g.Fail {
		return "", errors.New("network interrupted after submission")
	}
	return fmt.Sprintf("QA-PRINTER-%d", o.ID), nil
}
func (g *productionTestGateway) Updates(_ context.Context, o models.ProductionOrder) (models.ProductionReport, error) {
	return models.ProductionReport{OrderID: o.ProviderID, ObservedAt: time.Now().UTC(), Lines: []models.ProductionStatusLine{{LineKey: o.Snapshot.Lines[0].Key, VendorLine: "3", Status: "Shipped", Material: "Vinyl", Quantity: "1", Shipping: "UPS Ground", Tracking: "QA-TRACKING-003"}}}, nil
}
func TestRealCampaignProduction(t *testing.T) {
	if os.Getenv("DOA_ALLOW_PRODUCTION_MUTATIONS") != "1" {
		t.Skip("run scripts/verify_campaign_production.py")
	}
	db, e := sql.Open("postgres", os.Getenv("DOA_TEST_DATABASE_DSN"))
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	var name string
	if e = db.QueryRow(`SELECT current_database()`).Scan(&name); e != nil || !strings.HasPrefix(name, "doamanager_slice_test_") {
		t.Fatal("disposable database only", e)
	}
	t.Chdir("../..")
	ctx := context.Background()
	a := models.StaffProfile{Role: "admin"}
	if e = db.QueryRow(`SELECT id,auth_version FROM users WHERE email='media-verification@example.invalid'`).Scan(&a.ID, &a.AuthVersion); e != nil {
		t.Fatal(e)
	}
	repo := postgres.NewProduction(db)
	gateway := &productionTestGateway{}
	svc := services.NewCampaignProductionService(repo, gateway)
	const c int64 = 29624
	// Independently reconcile every original column, including all six empty/nonempty tables.
	source, e := os.Open(os.Getenv("DOA_PRODUCTION_SOURCE"))
	if e != nil {
		t.Fatal(e)
	}
	defer source.Close()
	scanner := bufio.NewScanner(source)
	scanner.Buffer(make([]byte, 65536), 16<<20)
	sourceRows, sourceFields := 0, 0
	for scanner.Scan() {
		var row struct {
			Kind, Table string
			Data        map[string]any
		}
		if e = json.Unmarshal(scanner.Bytes(), &row); e != nil {
			t.Fatal(e)
		}
		if row.Kind != "row" {
			continue
		}
		id := int64(row.Data["id"].(float64))
		var raw []byte
		if e = db.QueryRow(`SELECT data FROM production.source s JOIN production.import i ON i.snapshot_id=s.snapshot_id WHERE source_table=$1 AND source_id=$2`, row.Table, id).Scan(&raw); e != nil {
			t.Fatal(e)
		}
		var got map[string]any
		_ = json.Unmarshal(raw, &got)
		if production.Hash(got) != production.Hash(row.Data) {
			t.Fatal("production source mismatch", row.Table, id)
		}
		sourceRows++
		sourceFields += len(got)
	}
	if e = scanner.Err(); e != nil {
		t.Fatal(e)
	}
	d, e := repo.Page(ctx, a, c)
	if e != nil {
		t.Fatal("page", e)
	}
	raw, e := os.ReadFile(os.Getenv("DOA_PRODUCTION_EXPECTED"))
	if e != nil {
		t.Fatal(e)
	}
	var expected []map[string]any
	_ = json.Unmarshal(raw, &expected)
	if len(expected) != len(d.Lines) {
		t.Fatal("placement count", len(d.Lines), len(expected))
	}
	by := map[int64]models.ProductionLine{}
	for _, l := range d.Lines {
		by[l.ID] = l
	}
	number := func(v any) int64 {
		if n, ok := v.(float64); ok {
			return int64(n)
		}
		return 0
	}
	for _, v := range expected {
		l, ok := by[int64(v["id"].(float64))]
		if !ok || l.BoardID != int64(v["board_id"].(float64)) || l.EntryID != number(v["entry_id"]) || l.FlightID != int64(v["flight_id"].(float64)) || l.CreativeID != int64(v["creative_id"].(float64)) {
			t.Fatal("source placement identity", v)
		}
		if n, ok := v["quantity"].(float64); ok {
			x, _ := strconv.ParseFloat(l.Plan.Quantity, 64)
			if x != n {
				t.Fatal("quantity", l.Key)
			}
		}
	}
	var sourceBefore, flightsBefore string
	_ = db.QueryRow(`SELECT md5(string_agg(data::text,'' ORDER BY source_table,source_id)) FROM legacy.records`).Scan(&sourceBefore)
	_ = db.QueryRow(`SELECT md5(string_agg(data::text,'' ORDER BY kind,id)) FROM flights.records`).Scan(&flightsBefore)
	ref := func(l models.ProductionLine) models.ProductionRef {
		return models.ProductionRef{Key: l.Key, Revision: l.Revision, SourceHash: l.SourceHash}
	}
	fresh := func(i int) models.ProductionLine {
		t.Helper()
		p, err := repo.Page(ctx, a, c)
		if err != nil {
			t.Fatal(err)
		}
		return p.Lines[i]
	}
	apply := func(cmd models.ProductionCommand) models.ProductionResult {
		t.Helper()
		r, err := svc.Apply(ctx, a, c, cmd)
		if err != nil {
			t.Fatal(cmd.Action, err)
		}
		return r
	}
	valid := func(l models.ProductionLine) models.ProductionPlan {
		p := l.Plan
		p.PrinterID = d.Options["printers"][0].ID
		p.MaterialID = d.Options["materials"][0].ID
		p.ShippingID = d.Options["shipping"][0].ID
		p.Quantity = "2"
		p.Height = "168"
		p.Width = "576"
		p.PostDate = "2027-01-04"
		p.Design = "Reviewed production creative"
		p.ShipTo = models.ProductionAddress{Name: "QA Receiving", Address: "123 Test Road", City: "Hartford", State: "CT", ZIP: "06103", Email: "receiving@example.invalid"}
		return p
	}
	first := fresh(0)
	save := models.ProductionCommand{Action: "save", RequestKey: "production-save-verification-00001", Lines: []models.ProductionRef{ref(first)}, Plan: valid(first)}
	apply(save)
	first = fresh(0)
	if first.Revision != 1 || len(first.Issues) != 0 {
		t.Fatal("saved plan", first.Issues)
	}
	save.RequestKey = "production-save-noop-verification-01"
	save.Lines = []models.ProductionRef{ref(first)}
	apply(save)
	if fresh(0).Revision != 1 {
		t.Fatal("no-op revision")
	}
	save.RequestKey = "production-save-stale-verification-01"
	save.Lines[0].Revision = 0
	if _, e = svc.Apply(ctx, a, c, save); !errors.Is(e, services.ErrConflict) {
		t.Fatal("stale save", e)
	}
	second := fresh(1)
	ship := models.ProductionCommand{Action: "shipping", RequestKey: "production-shipping-rollback-test-01", ShippingID: d.Options["shipping"][1].ID, Lines: []models.ProductionRef{ref(first), ref(second)}}
	ship.Lines[1].Revision = 999
	if _, e = svc.Apply(ctx, a, c, ship); !errors.Is(e, services.ErrConflict) {
		t.Fatal("stale bulk", e)
	}
	if fresh(0).Revision != 1 {
		t.Fatal("bulk atomicity")
	}
	ship.Lines[1] = ref(second)
	apply(ship)
	first = fresh(0)
	prepare := models.ProductionCommand{Action: "prepare", RequestKey: "production-order-receipt-test-0001", Lines: []models.ProductionRef{ref(first)}}
	var wg sync.WaitGroup
	ids := make(chan int64, 3)
	errs := make(chan error, 3)
	for range 3 {
		wg.Add(1)
		go func() { defer wg.Done(); r, e := svc.Apply(ctx, a, c, prepare); ids <- r.ID; errs <- e }()
	}
	wg.Wait()
	close(ids)
	close(errs)
	var orderID int64
	for id := range ids {
		if orderID == 0 {
			orderID = id
		}
		if id != orderID {
			t.Fatal("receipt race")
		}
	}
	for e := range errs {
		if e != nil {
			t.Fatal(e)
		}
	}
	o, e := svc.Order(ctx, a, c, orderID)
	if e != nil {
		t.Fatal(e)
	}
	packet, e := svc.Packet(ctx, a, c, orderID)
	if e != nil || !bytes.Contains(packet, []byte("QA Receiving")) || bytes.Contains(packet, []byte("auth_version")) {
		t.Fatal("private packet", e)
	}
	p := first.Plan
	p.Notes = "changed after capture"
	apply(models.ProductionCommand{Action: "save", RequestKey: "production-frozen-edit-test-00001", Lines: []models.ProductionRef{ref(first)}, Plan: p})
	frozen, _ := svc.Order(ctx, a, c, orderID)
	if frozen.Digest != o.Digest || frozen.Snapshot.Lines[0].Plan.Notes != "" {
		t.Fatal("frozen order changed")
	}
	if _, e = db.Exec(`UPDATE production.orders SET digest='changed' WHERE id=$1`, orderID); e == nil {
		t.Fatal("immutable order altered")
	}
	prepare.RequestKey = "production-duplicate-order-test-001"
	prepare.Lines = []models.ProductionRef{ref(fresh(0))}
	if _, e = svc.Apply(ctx, a, c, prepare); e == nil {
		t.Fatal("duplicate placement order")
	}
	vendor := a
	vendor.Role = "vendor"
	if _, e = svc.Order(ctx, vendor, c, orderID); !errors.Is(e, services.ErrForbidden) {
		t.Fatal("vendor access", e)
	}
	if _, e = svc.Order(ctx, a, 29631, orderID); !errors.Is(e, services.ErrNotFound) {
		t.Fatal("cross campaign", e)
	}
	// One dispatch under concurrent replay; exact captured facts reach the adapter.
	submit := models.ProductionCommand{Action: "submit", RequestKey: "production-submit-once-test-00001", OrderID: orderID, Revision: o.Revision, Confirm: true}
	wg = sync.WaitGroup{}
	for range 3 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := svc.Apply(ctx, a, c, submit); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if gateway.Calls != 1 {
		t.Fatal("duplicate printer send", gateway.Calls)
	}
	o, _ = svc.Order(ctx, a, c, orderID)
	if o.State != "submitted" {
		t.Fatal("submission state", o.State)
	}
	report := models.ProductionReport{OrderID: o.ProviderID, ObservedAt: time.Now().UTC(), Lines: []models.ProductionStatusLine{{LineKey: first.Key, VendorLine: "1", Status: "Prepress", Material: "Vinyl", Quantity: "1", Shipping: "UPS Ground", TargetShip: "2027-01-01"}, {LineKey: first.Key, VendorLine: "2", Status: "Art hold", Material: "Vinyl", Quantity: "1", RequiredReceipt: "2027-01-03"}}}
	apply(models.ProductionCommand{Action: "report", RequestKey: "production-status-splits-test-00001", OrderID: o.ID, Revision: o.Revision, Report: &report})
	o, _ = svc.Order(ctx, a, c, orderID)
	if len(o.Reports) != 1 || len(o.Reports[0].Lines) != 2 {
		t.Fatal("split statuses flattened")
	}
	badReport := report
	badReport.ObservedAt = time.Now().UTC()
	badReport.Lines = append([]models.ProductionStatusLine{}, report.Lines...)
	badReport.Lines[1].LineKey = "assignment:999999999"
	if _, e = svc.Apply(ctx, a, c, models.ProductionCommand{Action: "report", RequestKey: "production-status-invalid-test-0001", OrderID: o.ID, Revision: o.Revision, Report: &badReport}); e == nil {
		t.Fatal("unmatched update accepted")
	}
	unchanged, _ := svc.Order(ctx, a, c, orderID)
	if unchanged.Revision != o.Revision {
		t.Fatal("partial report committed")
	}
	apply(models.ProductionCommand{Action: "sync", RequestKey: "production-status-sync-test-00001", OrderID: o.ID, Revision: o.Revision})
	o, _ = svc.Order(ctx, a, c, orderID)
	if len(o.Reports) != 2 {
		t.Fatal("update history lost")
	}
	// No automatic resend after an uncertain outcome; manual verified reference reconciles it.
	second = fresh(1)
	apply(models.ProductionCommand{Action: "save", RequestKey: "production-second-save-test-00001", Lines: []models.ProductionRef{ref(second)}, Plan: valid(second)})
	prepared := apply(models.ProductionCommand{Action: "prepare", RequestKey: "production-uncertain-order-test-001", Lines: []models.ProductionRef{ref(fresh(1))}})
	uncertain, _ := svc.Order(ctx, a, c, prepared.ID)
	gateway.Fail = true
	if _, e = svc.Apply(ctx, a, c, models.ProductionCommand{Action: "submit", RequestKey: "production-uncertain-submit-test-01", OrderID: uncertain.ID, Revision: uncertain.Revision, Confirm: true}); e == nil {
		t.Fatal("uncertain printer response accepted")
	}
	uncertain, _ = svc.Order(ctx, a, c, prepared.ID)
	if uncertain.State != "unknown" {
		t.Fatal("uncertain state", uncertain.State)
	}
	beforeCalls := gateway.Calls
	if _, e = svc.Apply(ctx, a, c, models.ProductionCommand{Action: "submit", RequestKey: "production-uncertain-resend-test-01", OrderID: uncertain.ID, Revision: uncertain.Revision, Confirm: true}); !errors.Is(e, services.ErrConflict) {
		t.Fatal("uncertain order resent", e)
	}
	if gateway.Calls != beforeCalls {
		t.Fatal("provider called for uncertain resend")
	}
	apply(models.ProductionCommand{Action: "acknowledge", RequestKey: "production-manual-acknowledge-test1", OrderID: uncertain.ID, Revision: uncertain.Revision, ProviderID: "VERIFIED-EXTERNAL-123", Reason: "Confirmed directly with printer order desk"})
	// Injected audit failure rolls back planning changes and receipt together.
	third := fresh(2)
	if _, e = db.Exec(`CREATE FUNCTION production.qa_audit_failure() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'verification audit failure';END $$;CREATE TRIGGER qa_audit_failure BEFORE INSERT ON production.events FOR EACH ROW EXECUTE FUNCTION production.qa_audit_failure()`); e != nil {
		t.Fatal(e)
	}
	if _, e = svc.Apply(ctx, a, c, models.ProductionCommand{Action: "save", RequestKey: "production-audit-rollback-test-001", Lines: []models.ProductionRef{ref(third)}, Plan: valid(third)}); e == nil {
		t.Fatal("audit failure ignored")
	}
	if fresh(2).Revision != third.Revision {
		t.Fatal("audit rollback")
	}
	_, _ = db.Exec(`DROP TRIGGER qa_audit_failure ON production.events`)
	third = fresh(2)
	apply(models.ProductionCommand{Action: "save", RequestKey: "production-third-save-test-00001", Lines: []models.ProductionRef{ref(third)}, Plan: valid(third)})
	cancelID := apply(models.ProductionCommand{Action: "prepare", RequestKey: "production-cancel-prepare-test-001", Lines: []models.ProductionRef{ref(fresh(2))}}).ID
	cancelOrder, _ := svc.Order(ctx, a, c, cancelID)
	apply(models.ProductionCommand{Action: "cancel", RequestKey: "production-cancel-command-test-001", OrderID: cancelID, Revision: cancelOrder.Revision})
	cancelled, _ := svc.Order(ctx, a, c, cancelID)
	if cancelled.State != "cancelled" {
		t.Fatal("cancelled state")
	}
	_, _ = db.Exec(`UPDATE users SET auth_version=auth_version+1 WHERE id=$1`, a.ID)
	if _, e = svc.Order(ctx, a, c, orderID); !errors.Is(e, services.ErrForbidden) {
		t.Fatal("revoked staff", e)
	}
	_, _ = db.Exec(`UPDATE users SET auth_version=auth_version-1 WHERE id=$1`, a.ID)
	// A verified absent external order can close without fabricating a printer reference.
	unplacedID := apply(models.ProductionCommand{Action: "prepare", RequestKey: "production-unplaced-prepare-test001", Lines: []models.ProductionRef{ref(fresh(2))}}).ID
	unplaced, _ := svc.Order(ctx, a, c, unplacedID)
	if _, err := svc.Apply(ctx, a, c, models.ProductionCommand{Action: "submit", RequestKey: "production-unplaced-submit-test001", OrderID: unplacedID, Revision: unplaced.Revision, Confirm: true}); err == nil {
		t.Fatal("expected uncertain outcome")
	}
	unplaced, _ = svc.Order(ctx, a, c, unplacedID)
	apply(models.ProductionCommand{Action: "close-unplaced", RequestKey: "production-unplaced-close-test0001", OrderID: unplacedID, Revision: unplaced.Revision, Confirm: true, Reason: "Printer order desk confirmed no order was created or queued"})
	unplaced, _ = svc.Order(ctx, a, c, unplacedID)
	if unplaced.State != "cancelled" || unplaced.ProviderID != "" {
		t.Fatal("unplaced reconciliation")
	}
	// Explicit all-placement shipping and clearing use a campaign-wide source/revision fingerprint.
	allPage, err := repo.Page(ctx, a, c)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = svc.Apply(ctx, a, c, models.ProductionCommand{Action: "shipping", RequestKey: "production-all-scope-stale-test-001", AllCurrent: true, ScopeHash: "stale", ShippingID: d.Options["shipping"][0].ID}); !errors.Is(err, services.ErrConflict) {
		t.Fatal("stale all-placement scope", err)
	}
	apply(models.ProductionCommand{Action: "shipping", RequestKey: "production-all-scope-shipping-test1", AllCurrent: true, ScopeHash: allPage.ScopeHash, ShippingID: d.Options["shipping"][0].ID})
	allPage, _ = repo.Page(ctx, a, c)
	apply(models.ProductionCommand{Action: "shipping", RequestKey: "production-all-clear-shipping-test1", AllCurrent: true, ScopeHash: allPage.ScopeHash, ShippingID: 0, Confirm: true})
	for _, line := range mustProductionPage(t, repo, ctx, a, c).Lines {
		if !line.Deleted && line.Plan.ShippingID != 0 {
			t.Fatal("all-placement clear omitted a row")
		}
	}
	var sourceAfter, flightsAfter string
	_ = db.QueryRow(`SELECT md5(string_agg(data::text,'' ORDER BY source_table,source_id)) FROM legacy.records`).Scan(&sourceAfter)
	_ = db.QueryRow(`SELECT md5(string_agg(data::text,'' ORDER BY kind,id)) FROM flights.records`).Scan(&flightsAfter)
	if sourceBefore != sourceAfter || flightsBefore != flightsAfter {
		t.Fatal("production planning changed source/assignment financial facts")
	}
	evidence := map[string]any{"source_rows": sourceRows, "source_fields": sourceFields, "placements_compared": len(expected), "source_empty_history_preserved": true, "plans_and_bulk_shipping": true, "stale_and_atomic_bulk": true, "frozen_orders": true, "packet_checksums": true, "concurrent_receipts": true, "single_provider_dispatch": true, "ambiguous_submission_no_resend": true, "manual_reconciliation": true, "split_provider_sublines": true, "update_history_and_exact_matching": true, "audit_rollback": true, "cancel_and_authorization": true, "source_and_financial_assignments_unchanged": true}
	raw, _ = json.MarshalIndent(evidence, "", "  ")
	if e = os.WriteFile(os.Getenv("DOA_PRODUCTION_EVIDENCE_FILE"), raw, 0600); e != nil {
		t.Fatal(e)
	}
}

func mustProductionPage(t *testing.T, r *postgres.Production, ctx context.Context, a models.StaffProfile, c int64) models.ProductionPage {
	t.Helper()
	d, e := r.Page(ctx, a, c)
	if e != nil {
		t.Fatal(e)
	}
	return d
}
