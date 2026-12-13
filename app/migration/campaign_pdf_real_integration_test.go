package migration_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"gohst/app/models"
	"gohst/app/repositories/postgres"
	"gohst/app/services"
	"gohst/app/storage"
	"io"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

type pdfTestRenderer struct{ fail bool }

func (r *pdfTestRenderer) StreetMapsReady() bool { return true }
func (r *pdfTestRenderer) Render(context.Context, models.CampaignPDFSnapshot) ([]byte, []byte, error) {
	if r.fail {
		return nil, nil, &services.CampaignPDFError{Message: "Required source photo is unavailable."}
	}
	return []byte("%PDF-1.7\nverification"), []byte(`{"layout":"verification"}`), nil
}

type pdfSlowRenderer struct{ started chan struct{} }

func (r *pdfSlowRenderer) StreetMapsReady() bool { return true }
func (r *pdfSlowRenderer) Render(ctx context.Context, _ models.CampaignPDFSnapshot) ([]byte, []byte, error) {
	close(r.started)
	<-ctx.Done()
	return nil, nil, ctx.Err()
}

func TestRealCampaignPDFs(t *testing.T) {
	if os.Getenv("DOA_ALLOW_PDF_MUTATIONS") != "1" {
		t.Skip("run scripts/verify_campaign_pdfs.py")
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
	ctx := context.Background()
	var a models.StaffProfile
	a.Role = "admin"
	if e = db.QueryRow(`SELECT id,auth_version FROM users WHERE email='pdf-verification@example.invalid'`).Scan(&a.ID, &a.AuthVersion); e != nil {
		t.Fatal(e)
	}
	repo := postgres.NewCampaignPDFs(db)
	legacy, e := storage.NewActivityLocal(os.Getenv("ACTIVITY_ASSET_ROOT"))
	if e != nil {
		t.Fatal(e)
	}
	defer legacy.Close()
	files, e := storage.NewFlightLocal(os.Getenv("CONTRACT_ASSET_ROOT"), legacy)
	if e != nil {
		t.Fatal(e)
	}
	defer files.Close()
	artifacts, e := storage.NewCampaignPDFLocal(os.Getenv("CAMPAIGN_PDF_ROOT"))
	if e != nil {
		t.Fatal(e)
	}
	defer artifacts.Close()
	renderer := &storage.CampaignLocalRenderer{Files: &storage.DocumentLocal{FlightLocal: files}}
	svc := services.NewCampaignPDFService(repo, renderer, artifacts)
	opts := models.CampaignPDFOptions{Format: "both", Cover: true, Key: true, MapOnly: true, Draft: true, MapStyle: "overview", RequestKey: "pdf-parity-request-00001-verification"}
	d, e := svc.Page(ctx, a, 29624, opts, 1)
	if e != nil {
		t.Fatal(e)
	}
	var expected struct {
		Selected []struct {
			ID          int64
			MarketID    int64 `json:"market_id"`
			Number      string
			Identifiers []string
		}
		DistanceSamples []struct {
			Points []float64
			Miles  float64
		} `json:"distance_samples"`
		WithMapOnly []struct{ ID int64 } `json:"with_map_only"`
	}
	raw, e := os.ReadFile(os.Getenv("DOA_PDF_EXPECTED"))
	if e != nil {
		t.Fatal(e)
	}
	if e = json.Unmarshal(raw, &expected); e != nil {
		t.Fatal(e)
	}
	for _, sample := range expected.DistanceSamples {
		p := sample.Points
		if math.Abs(services.PDFMiles(p[0], p[1], p[2], p[3])-sample.Miles) > 0.000001 {
			t.Fatal("source PDF mile conversion changed")
		}
	}
	var gotIDs, wantIDs []int64
	unresolved := 0
	for _, b := range expected.Selected {
		wantIDs = append(wantIDs, b.ID)
	}
	for _, m := range d.Snapshot.Markets {
		for _, b := range m.Boards {
			if !b.Found {
				unresolved++
				continue
			}
			if b.Selected {
				gotIDs = append(gotIDs, b.ID)
				for _, ex := range expected.Selected {
					if ex.ID == b.ID {
						for i, f := range []string{"both", "id", "unitNumber"} {
							if b.Identifier(f) != ex.Identifiers[i] {
								t.Fatal("identifier differs", b.ID, f)
							}
						}
					}
				}
			}
		}
	}
	if !reflect.DeepEqual(gotIDs, wantIDs) {
		t.Fatalf("selected occurrence/order mismatch: %v != %v", gotIDs, wantIDs)
	}
	if d.Snapshot.MapBoards-unresolved != len(expected.WithMapOnly) {
		t.Fatal("map-only selection mismatch", d.Snapshot.MapBoards, len(expected.WithMapOnly))
	}
	if _, e = svc.Page(ctx, models.StaffProfile{ID: a.ID, Role: "vendor", AuthVersion: a.AuthVersion}, 29624, opts, 1); !errors.Is(e, services.ErrForbidden) {
		t.Fatal("vendor entered staff export", e)
	}
	// Same receipt returns the first captured snapshot, even after defaults change.
	j, e := svc.Request(ctx, a, 29624, opts)
	if e != nil {
		t.Fatal(e)
	}
	newFormat := "id"
	if d.Snapshot.DefaultFormat == "id" {
		newFormat = "both"
	}
	if e = svc.SetFormat(ctx, a, 29624, newFormat, d.Snapshot.FormatRevision); e != nil {
		t.Fatal(e)
	}
	repeated, e := svc.Request(ctx, a, 29624, opts)
	if e != nil || repeated.ID != j.ID || !reflect.DeepEqual(repeated.Payload, j.Payload) {
		t.Fatal("receipt did not retain original snapshot", e)
	}
	changed := opts
	changed.Cover = false
	if _, e = svc.Request(ctx, a, 29624, changed); !errors.Is(e, services.ErrConflict) {
		t.Fatal("receipt changed its meaning", e)
	}
	if e = svc.SetFormat(ctx, a, 29624, "unitNumber", d.Snapshot.FormatRevision); !errors.Is(e, services.ErrConflict) {
		t.Fatal("stale settings accepted", e)
	}
	root, e := filepath.Abs("../..")
	if e != nil {
		t.Fatal(e)
	}
	t.Chdir(root)
	if e = svc.ProcessOne(ctx); e != nil {
		t.Fatal("real PDF render", e)
	}
	ready, f, _, e := svc.Download(ctx, a, 29624, j.ID)
	if e != nil {
		t.Fatal(e)
	}
	pdf, e := io.ReadAll(f)
	f.Close()
	if e != nil || !strings.HasPrefix(string(pdf), "%PDF-") {
		t.Fatal("invalid document", e)
	}
	os.MkdirAll(filepath.Join(root, "output/pdf"), 0755)
	sample := filepath.Join(root, "output/pdf/campaign-modern-preview.pdf")
	if e = os.WriteFile(sample, pdf, 0600); e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec(`UPDATE campaign_pdf.jobs SET payload='{}' WHERE id=$1`, j.ID); e == nil {
		t.Fatal("input snapshot mutable")
	}
	if _, e = db.Exec(`UPDATE campaign_pdf.jobs SET artifact_digest='changed' WHERE id=$1`, j.ID); e == nil {
		t.Fatal("finished artifact mutable")
	}
	if _, e = svc.Job(ctx, a, 29631, j.ID); !errors.Is(e, services.ErrNotFound) {
		t.Fatal("cross-campaign job visible", e)
	}
	if e = svc.Cancel(ctx, a, 29624, j.ID); !errors.Is(e, services.ErrConflict) {
		t.Fatal("ready document cancelled", e)
	}
	// Running cancellation interrupts the adapter and cannot publish a file.
	activeOptions := opts
	activeOptions.RequestKey = "pdf-running-cancel-verification"
	active, e := svc.Request(ctx, a, 29624, activeOptions)
	if e != nil {
		t.Fatal(e)
	}
	slow := &pdfSlowRenderer{started: make(chan struct{})}
	activeWorker := services.NewCampaignPDFService(repo, slow, artifacts)
	complete := make(chan error, 1)
	go func() { complete <- activeWorker.ProcessOne(ctx) }()
	select {
	case <-slow.started:
	case <-time.After(5 * time.Second):
		t.Fatal("worker did not start")
	}
	if e = svc.Cancel(ctx, a, 29624, active.ID); e != nil {
		t.Fatal(e)
	}
	select {
	case err := <-complete:
		if err == nil {
			t.Fatal("cancelled render succeeded")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("adapter did not stop after cancellation")
	}
	cancelled, e := svc.Job(ctx, a, 29624, active.ID)
	if e != nil || cancelled.State != "cancelled" || cancelled.StorageKey != "" {
		t.Fatal("cancelled result published", e)
	}
	// Cancellation and concurrent receipt submissions create one durable job.
	opts.RequestKey = "pdf-cancel-request-0001-verification"
	var wg sync.WaitGroup
	ids := make(chan int64, 5)
	errs := make(chan error, 5)
	for range 5 {
		wg.Add(1)
		go func() { defer wg.Done(); x, err := svc.Request(ctx, a, 29624, opts); ids <- x.ID; errs <- err }()
	}
	wg.Wait()
	close(ids)
	close(errs)
	var cancelID int64
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	for id := range ids {
		if cancelID != 0 && cancelID != id {
			t.Fatal("duplicate jobs")
		}
		cancelID = id
	}
	if e = svc.Cancel(ctx, a, 29624, cancelID); e != nil {
		t.Fatal(e)
	}
	retried, e := svc.Retry(ctx, a, 29624, cancelID, "pdf-retry-request-00001-verification")
	if e != nil {
		t.Fatal(e)
	}
	fake := &pdfTestRenderer{fail: true}
	worker := services.NewCampaignPDFService(repo, fake, artifacts)
	if e = worker.ProcessOne(ctx); e == nil {
		t.Fatal("expected failure")
	}
	failed, e := svc.Job(ctx, a, 29624, retried.ID)
	if e != nil || failed.State != "failed" || failed.Error != "Required source photo is unavailable." {
		t.Fatal("failure not retained", e, failed.State)
	}
	recovery, e := svc.Retry(ctx, a, 29624, retried.ID, "pdf-recovery-request-001-verification")
	if e != nil {
		t.Fatal(e)
	}
	claimed, e := repo.Claim(ctx, "expired-pdf-worker")
	if e != nil || claimed.ID != recovery.ID {
		t.Fatal(e)
	}
	if _, e = db.Exec(`UPDATE campaign_pdf.jobs SET lease_until=clock_timestamp()-interval '1 minute' WHERE id=$1`, claimed.ID); e != nil {
		t.Fatal(e)
	}
	fake.fail = false
	if e = worker.ProcessOne(ctx); e != nil {
		t.Fatal(e)
	}
	recovered, e := svc.Job(ctx, a, 29624, recovery.ID)
	if e != nil || recovered.State != "ready" || recovered.Attempts != 2 {
		t.Fatal("lease recovery failed", e)
	}
	if e = repo.Finish(ctx, claimed, models.FlightAsset{}, []byte(`[]`), "stale worker"); !errors.Is(e, services.ErrConflict) {
		t.Fatal("stale worker overwrote finished job", e)
	}
	// Revocation after submission fails closed before publishing an artifact.
	opts.RequestKey = "pdf-revocation-request-1-verification"
	revoked, e := svc.Request(ctx, a, 29624, opts)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec(`UPDATE users SET auth_version=auth_version+1 WHERE id=$1`, a.ID); e != nil {
		t.Fatal(e)
	}
	if e = worker.ProcessOne(ctx); e == nil {
		t.Fatal("revoked actor generated document")
	}
	if _, e = db.Exec(`UPDATE users SET auth_version=auth_version-1 WHERE id=$1`, a.ID); e != nil {
		t.Fatal(e)
	}
	blocked, e := svc.Job(ctx, a, 29624, revoked.ID)
	if e != nil || blocked.State != "failed" {
		t.Fatal("revocation not retained", e)
	}
	// Byte corruption is never served under a retained checksum.
	bad := []byte(strings.Repeat("x", int(recovered.Size)))
	if e = os.WriteFile(filepath.Join(os.Getenv("CAMPAIGN_PDF_ROOT"), recovered.StorageKey), bad, 0600); e != nil {
		t.Fatal(e)
	}
	if _, f, _, e = svc.Download(ctx, a, 29624, recovered.ID); e == nil {
		f.Close()
		t.Fatal("corrupt artifact served")
	}
	evidence := map[string]any{"source_campaign": 29624, "selected_occurrences": len(gotIDs), "map_entries": d.Snapshot.MapBoards, "source_warnings": len(d.Snapshot.Warnings), "pdf_bytes": len(pdf), "sha256": ready.Digest, "unresolved_entries_kept_visible": unresolved, "source_order_and_identifiers_match": true, "idempotency_and_concurrency": true, "cancel_retry_expired_lease": true, "revocation_cross_campaign_vendor_denials": true, "immutable_snapshot_artifact_and_download_integrity": true, "verified_at": time.Now().UTC(), "street_map_provider": "not configured; coordinate layout draft reviewed"}
	raw, _ = json.MarshalIndent(evidence, "", "  ")
	if e = os.WriteFile(os.Getenv("DOA_PDF_EVIDENCE_FILE"), raw, 0600); e != nil {
		t.Fatal(e)
	}
}
