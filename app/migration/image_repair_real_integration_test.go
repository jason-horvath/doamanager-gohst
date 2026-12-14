package migration_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"gohst/app/models"
	"gohst/app/repositories/postgres"
	"gohst/app/services"
	"gohst/app/storage"
	"image"
	"image/color"
	"image/png"
	"io"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

func repairPNG(c color.Color) []byte {
	i := image.NewRGBA(image.Rect(0, 0, 360, 180))
	for y := 0; y < 180; y++ {
		for x := 0; x < 360; x++ {
			i.Set(x, y, c)
		}
	}
	var b bytes.Buffer
	png.Encode(&b, i)
	return b.Bytes()
}
func TestRealImageRepair(t *testing.T) {
	if os.Getenv("DOA_ALLOW_IMAGE_REPAIR_MUTATIONS") != "1" {
		t.Skip("run scripts/verify_image_repair.py")
	}
	db, e := sql.Open("postgres", os.Getenv("DOA_TEST_DATABASE_DSN"))
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	var name string
	if e = db.QueryRow(`SELECT current_database()`).Scan(&name); e != nil || !strings.HasPrefix(name, "doamanager_slice_test_") {
		t.Fatal("disposable database only")
	}
	ctx := context.Background()
	a := models.StaffProfile{Role: "admin"}
	if e = db.QueryRow(`SELECT id,auth_version FROM users WHERE email='media-verification@example.invalid'`).Scan(&a.ID, &a.AuthVersion); e != nil {
		t.Fatal(e)
	}
	legacy, e := storage.NewActivityLocal(os.Getenv("ACTIVITY_ASSET_ROOT"))
	if e != nil {
		t.Fatal(e)
	}
	defer legacy.Close()
	local, e := storage.NewFlightLocal(os.Getenv("CONTRACT_ASSET_ROOT"), legacy)
	if e != nil {
		t.Fatal(e)
	}
	defer local.Close()
	files := &storage.DocumentLocal{FlightLocal: local}
	svc := services.NewImageRepairService(postgres.NewImageRepair(db), files)
	expected := map[string]struct {
		Missing, Selected int64
		IncompleteIDs     []int64 `json:"incomplete_ids"`
	}{}
	raw, e := os.ReadFile(os.Getenv("DOA_IMAGE_REPAIR_EXPECTED"))
	if e != nil {
		t.Fatal(e)
	}
	if e = json.Unmarshal(raw, &expected); e != nil {
		t.Fatal(e)
	}
	for _, c := range []int64{29624, 29631, 28536, 50} {
		d, err := svc.Page(ctx, a, c, models.ImageRepairQuery{Scope: "all", Page: 1}, 1)
		if err != nil {
			t.Fatal(err)
		}
		report, err := svc.Report(ctx, a, c)
		if err != nil {
			t.Fatal(err)
		}
		reported := map[int64]bool{}
		for _, item := range report {
			reported[item.ID] = true
		}
		for _, id := range expected[fmt.Sprint(c)].IncompleteIDs {
			if !reported[id] {
				t.Fatal("source incomplete inventory omitted", c, id)
			}
		}
		want := expected[fmt.Sprint(c)]
		if d.Missing != want.Missing || d.Total != want.Selected {
			t.Fatal("source queue differs", c, d.Missing, d.Total, want)
		}
	}
	page, e := svc.Page(ctx, a, 29624, models.ImageRepairQuery{Scope: "all"}, 1)
	if e != nil || len(page.Items) == 0 {
		t.Fatal(e)
	}
	unit := page.Items[0]
	original := unit.Data
	// Corrections never grant access to an unrelated board or vendor account.
	if _, e = svc.Page(ctx, a, 29631, models.ImageRepairQuery{UnitID: unit.ID, Scope: "all"}, 1); !errors.Is(e, services.ErrNotFound) {
		t.Fatal("cross-campaign board visible", e)
	}
	if _, e = svc.Page(ctx, models.StaffProfile{ID: a.ID, Role: "vendor", AuthVersion: a.AuthVersion}, 29624, models.ImageRepairQuery{Scope: "all"}, 1); !errors.Is(e, services.ErrForbidden) {
		t.Fatal("vendor entered repair", e)
	}
	cmd := models.ImageRepairCommand{Action: "save", RequestKey: "image-repair-real-upload-0001", Source: "upload", Revision: unit.Revision, Recipe: json.RawMessage(`{"version":1,"operations":[{"type":"manual-upload"}]}`), Review: models.ImageReview{Rating: 4, Usable: true, Flags: []string{"no_issue"}}, Reason: "Actual-source image repair verification"}
	photo := repairPNG(color.RGBA{20, 110, 140, 255})
	var wg sync.WaitGroup
	errs := make(chan error, 4)
	results := make(chan models.ImageRepairResult, 4)
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			v, err := svc.Save(ctx, a, 29624, unit.ID, cmd, "test-photo.png", bytes.NewReader(photo))
			errs <- err
			results <- v
		}()
	}
	wg.Wait()
	close(errs)
	close(results)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	var result models.ImageRepairResult
	for v := range results {
		if result.VersionID != 0 && v.VersionID != result.VersionID {
			t.Fatal("retry created multiple versions")
		}
		result = v
	}
	d, e := svc.Page(ctx, a, 29624, models.ImageRepairQuery{UnitID: unit.ID, Scope: "all"}, 1)
	if e != nil {
		t.Fatal(e)
	}
	if d.Current.Value("pendingImageId") != "0" || d.Current.Value("vendorImage") != "" || d.Current.Value("imageNeeded") != "2" || d.Current.Value("imageApproval1") != "0" || d.Current.Value("imageApproval2") != "0" {
		t.Fatal("source image side effects missing", d.Current.Values)
	}
	var source []byte
	if e = db.QueryRow(`SELECT data FROM legacy.records WHERE snapshot_id=(SELECT snapshot_id FROM legacy.current_snapshot) AND source_table='billboard' AND source_id=$1`, unit.ID).Scan(&source); e != nil || !bytes.Equal(source, original) {
		t.Fatal("original inventory changed", e)
	}
	f, _, e := svc.Source(ctx, a, 29624, unit.ID, "current", 0)
	if e != nil {
		t.Fatal(e)
	}
	got, _ := io.ReadAll(f)
	f.Close()
	if !bytes.Equal(got, photo) {
		t.Fatal("current image bytes differ")
	}
	pdf, e := postgres.NewCampaignPDFs(db).Snapshot(ctx, a, 29624, models.CampaignPDFOptions{UseDefaults: true})
	if e != nil {
		t.Fatal(e)
	}
	found := false
	for _, m := range pdf.Markets {
		for _, b := range m.Boards {
			if b.ID == unit.ID {
				found = strings.HasPrefix(b.Photo.Key, "native/")
			}
		}
	}
	if !found {
		t.Fatal("PDF did not adopt corrected image")
	}
	// A second replacement retains exact original bytes, then restores them.
	starting := repairPNG(color.RGBA{200, 170, 20, 255})
	cmd.RequestKey = "image-repair-second-upload-0002"
	cmd.Revision = d.Current.Revision
	blue := repairPNG(color.RGBA{10, 30, 210, 255})
	if _, e = svc.Save(ctx, a, 29624, unit.ID, cmd, "second.png", bytes.NewReader(blue), bytes.NewReader(starting)); e != nil {
		t.Fatal(e)
	}
	d, e = svc.Page(ctx, a, 29624, models.ImageRepairQuery{UnitID: unit.ID, Scope: "all"}, 1)
	if e != nil || len(d.Versions) < 2 {
		t.Fatal(e)
	}
	retainedInput := false
	for _, version := range d.Versions {
		if version.Kind == "source" && version.Asset.Digest == sha256hex(starting) {
			retainedInput = true
		}
	}
	if !retainedInput {
		t.Fatal("exact starting photograph not retained")
	}
	var first int64
	for _, v := range d.Versions {
		if v.Asset.Digest == sha256hex(photo) && v.DocumentID != nil {
			first = v.ID
		}
	}
	if first == 0 {
		t.Fatal("original version not retained")
	}
	restore := models.ImageRepairCommand{Action: "restore", RequestKey: "image-repair-restore-0003", Revision: d.Current.Revision, VersionID: first}
	if _, e = svc.Save(ctx, a, 29624, unit.ID, restore, "", nil); e != nil {
		t.Fatal(e)
	}
	f, _, e = svc.Source(ctx, a, 29624, unit.ID, "current", 0)
	if e != nil {
		t.Fatal(e)
	}
	got, _ = io.ReadAll(f)
	f.Close()
	if !bytes.Equal(got, photo) {
		t.Fatal("restore changed original pixels")
	}
	d, e = svc.Page(ctx, a, 29624, models.ImageRepairQuery{UnitID: unit.ID, Scope: "all"}, 1)
	if e != nil {
		t.Fatal(e)
	}
	specs := models.ImageRepairCommand{Action: "specs", RequestKey: "image-repair-specs-verification-0004", Revision: d.Current.Revision, Fields: map[string]string{"description": "Verified replacement description", "adWidth": "576", "adHeight": "1856", "width": "576", "height": "168"}, Reason: "Specification correction"}
	if _, e = svc.Save(ctx, a, 29624, unit.ID, specs, "", nil); e != nil {
		t.Fatal(e)
	}
	if _, e = svc.Save(ctx, a, 29624, unit.ID, specs, "", nil); e != nil {
		t.Fatal("spec receipt replay failed", e)
	}
	specs.RequestKey = "image-repair-stale-specs-0005"
	if _, e = svc.Save(ctx, a, 29624, unit.ID, specs, "", nil); !errors.Is(e, services.ErrConflict) {
		t.Fatal("stale correction accepted", e)
	}
	var description string
	if e = db.QueryRow(`SELECT description FROM readmodel.inventory WHERE snapshot_id=(SELECT snapshot_id FROM legacy.current_snapshot) AND id=$1`, unit.ID).Scan(&description); e != nil || description != "Verified replacement description" {
		t.Fatal("directory projection stale", e)
	}
	var snapshot int64
	db.QueryRow(`SELECT snapshot_id FROM legacy.current_snapshot`).Scan(&snapshot)
	if _, e = db.Exec(`SELECT inventory.check_source($1)`, snapshot); e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec(`SELECT inventory.check_source(0)`); e == nil {
		t.Fatal("source drift accepted")
	}
	if _, e = db.Exec(`UPDATE inventory.events SET action='changed' WHERE unit_id=$1`, unit.ID); e == nil {
		t.Fatal("history mutable")
	}
	if _, e = svc.Save(ctx, a, 29624, unit.ID, models.ImageRepairCommand{Action: "save", RequestKey: "image-repair-invalid-file-0006", Source: "upload"}, "bad.png", strings.NewReader("not an image")); e == nil {
		t.Fatal("invalid image accepted")
	}
	// Durable assisted previews preserve their input, remain separate from native
	// inventory until explicit save, and support cancellation and failed providers.
	svc.WithProcessor(imageFixtureProcessor{})
	current, err := svc.Page(ctx, a, 29624, models.ImageRepairQuery{UnitID: unit.ID, Scope: "all"}, 1)
	if err != nil {
		t.Fatal(err)
	}
	preview, err := svc.CreatePreview(ctx, a, 29624, unit.ID, models.ImagePreview{Action: "remaster", RequestKey: "image-preview-verification-0001", Revision: current.Current.Revision, Options: json.RawMessage(`{}`)}, bytes.NewReader(photo))
	if err != nil {
		t.Fatal(err)
	}
	replay, err := svc.CreatePreview(ctx, a, 29624, unit.ID, models.ImagePreview{Action: "remaster", RequestKey: "image-preview-verification-0001", Revision: current.Current.Revision, Options: json.RawMessage(`{}`)}, bytes.NewReader(photo))
	if err != nil || replay.ID != preview.ID {
		t.Fatal("preview receipt", err)
	}
	queued, err := svc.CreatePreview(ctx, a, 29624, unit.ID, models.ImagePreview{Action: "remaster", RequestKey: "image-preview-cancel-verification-0002", Revision: current.Current.Revision, Options: json.RawMessage(`{}`)}, bytes.NewReader(photo))
	if err != nil {
		t.Fatal(err)
	}
	if err = svc.CancelPreview(ctx, a, 29624, unit.ID, queued.ID); err != nil {
		t.Fatal(err)
	}
	run, stop := context.WithCancel(ctx)
	defer stop()
	go svc.RunPreviews(run)
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		preview, err = svc.Preview(ctx, a, 29624, unit.ID, preview.ID)
		if err != nil {
			t.Fatal(err)
		}
		if preview.State == "ready" {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if preview.State != "ready" {
		t.Fatal("assisted preview did not complete", preview.State, preview.Error)
	}
	if _, err = svc.Preview(ctx, a, 29631, unit.ID, preview.ID); !errors.Is(err, services.ErrNotFound) {
		t.Fatal("cross-campaign preview visible", err)
	}
	cancelled, err := svc.Preview(ctx, a, 29624, unit.ID, queued.ID)
	if err != nil || cancelled.State != "cancelled" {
		t.Fatal("cancelled preview revived", err)
	}
	afterPreview, err := svc.Page(ctx, a, 29624, models.ImageRepairQuery{UnitID: unit.ID, Scope: "all"}, 1)
	if err != nil || afterPreview.Current.Revision != current.Current.Revision {
		t.Fatal("preview mutated inventory", err)
	}
	var historyRows, counted int64
	if err = db.QueryRow(`SELECT sum((value::text)::bigint) FROM image_history.snapshots s JOIN image_history.import i ON i.snapshot_id=s.id CROSS JOIN LATERAL jsonb_each(s.counts)`).Scan(&historyRows); err != nil {
		t.Fatal(err)
	}
	db.QueryRow(`SELECT count(*) FROM image_history.source s JOIN image_history.import i ON i.snapshot_id=s.snapshot_id`).Scan(&counted)
	if historyRows != counted {
		t.Fatal("source history row loss")
	}
	var beforeAuditCount int64
	db.QueryRow(`SELECT count(*) FROM inventory.events`).Scan(&beforeAuditCount)
	if _, err = db.Exec(`CREATE FUNCTION inventory.reject_fixture_audit() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'fixture failure';END $$;CREATE TRIGGER reject_fixture_audit BEFORE INSERT ON inventory.events FOR EACH ROW EXECUTE FUNCTION inventory.reject_fixture_audit()`); err != nil {
		t.Fatal(err)
	}
	if _, err = svc.Save(ctx, a, 29624, unit.ID, models.ImageRepairCommand{Action: "review", RequestKey: "image-repair-audit-rollback-verification", Revision: afterPreview.Current.Revision, Source: "current"}, "", nil); err == nil {
		t.Fatal("audit failure accepted")
	}
	if _, err = db.Exec(`DROP TRIGGER reject_fixture_audit ON inventory.events;DROP FUNCTION inventory.reject_fixture_audit()`); err != nil {
		t.Fatal(err)
	}
	failed, err := svc.Page(ctx, a, 29624, models.ImageRepairQuery{UnitID: unit.ID, Scope: "all"}, 1)
	if err != nil || failed.Current.Revision != afterPreview.Current.Revision {
		t.Fatal("audit rollback changed inventory", err)
	}
	var afterAuditCount, receiptCount int64
	db.QueryRow(`SELECT count(*) FROM inventory.events`).Scan(&afterAuditCount)
	db.QueryRow(`SELECT count(*) FROM inventory.receipts WHERE request_key='image-repair-audit-rollback-verification'`).Scan(&receiptCount)
	if afterAuditCount != beforeAuditCount || receiptCount != 0 {
		t.Fatal("audit failure retained a partial write or receipt")
	}
	evidence := map[string]any{"source_campaigns_reconciled": 4, "distinct_source_queue_equal": true, "source_php_completeness_conditions_retained": true, "original_inventory_unchanged": true, "concurrent_retry_single_version": true, "image_side_effects_equal": true, "exact_image_restore": true, "exact_starting_photograph_retained": true, "specification_projection": true, "pdf_adopts_corrected_photo": true, "history_immutable": true, "audit_failure_atomic_rollback": true, "stale_and_cross_campaign_denial": true, "source_drift_rejected": true, "assisted_preview_receipt_and_cancellation": true, "source_image_history_rows": counted, "verified_at": time.Now().UTC()}
	out, _ := json.MarshalIndent(evidence, "", "  ")
	if e = os.WriteFile(os.Getenv("DOA_IMAGE_REPAIR_EVIDENCE_FILE"), out, 0600); e != nil {
		t.Fatal(e)
	}
}

func sha256hex(raw []byte) string { sum := sha256.Sum256(raw); return hex.EncodeToString(sum[:]) }

type imageFixtureProcessor struct{}

func (imageFixtureProcessor) Capabilities() map[string]bool { return map[string]bool{"remaster": true} }
func (imageFixtureProcessor) Process(ctx context.Context, action string, raw []byte, options json.RawMessage) (models.ImageProcessResult, error) {
	return models.ImageProcessResult{Image: raw, Metadata: json.RawMessage(`{"model":"fixture-only","result":"preview"}`)}, nil
}
