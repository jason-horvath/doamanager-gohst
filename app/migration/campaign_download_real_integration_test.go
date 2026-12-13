package migration_test

import (
	"archive/zip"
	"bytes"
	"context"
	"database/sql"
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
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
)

type downloadOriginals struct {
	raw []byte
	key string
}

func (s *downloadOriginals) Put(context.Context, string, io.Reader) (models.FlightAsset, error) {
	return models.FlightAsset{}, errors.New("read-only source")
}
func (s *downloadOriginals) Open(_ context.Context, k string) (services.ActivityAsset, services.ActivityAssetInfo, error) {
	if k != s.key || len(s.raw) == 0 {
		return nil, services.ActivityAssetInfo{}, os.ErrNotExist
	}
	return &downloadReadCloser{bytes.NewReader(s.raw)}, services.ActivityAssetInfo{Size: int64(len(s.raw)), MIME: "image/png"}, nil
}

type downloadReadCloser struct{ *bytes.Reader }

func (*downloadReadCloser) Close() error { return nil }

type failingDownloadSpecs struct{}

func (failingDownloadSpecs) RenderSpecs(context.Context, models.DownloadPayload, models.DownloadMember) ([]byte, []string, error) {
	return nil, nil, errors.New("deliberate renderer failure")
}
func TestRealCampaignDownloads(t *testing.T) {
	if os.Getenv("DOA_ALLOW_DOWNLOAD_MUTATIONS") != "1" {
		t.Skip("run scripts/verify_campaign_downloads.py")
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
	var before string
	if e = db.QueryRow(`SELECT md5(string_agg(data::text,'' ORDER BY source_table,source_id)) FROM legacy.records`).Scan(&before); e != nil {
		t.Fatal(e)
	}
	repo := postgres.NewCampaignDownloads(db)
	src, e := repo.Source(ctx, a, 29624, 0)
	if e != nil {
		t.Fatal("source", e)
	}
	raw, e := os.ReadFile(os.Getenv("DOA_DOWNLOAD_EXPECTED"))
	if e != nil {
		t.Fatal(e)
	}
	var expected map[string][]map[string]any
	if e = json.Unmarshal(raw, &expected); e != nil {
		t.Fatal(e)
	}
	compare := func(kind string, actual any) {
		t.Helper()
		raw, _ := json.Marshal(actual)
		var got []map[string]any
		_ = json.Unmarshal(raw, &got)
		sort.Slice(got, func(i, j int) bool { return got[i]["entry_id"].(float64) < got[j]["entry_id"].(float64) })
		if len(got) != len(expected[kind]) {
			t.Fatalf("%s count: %d vs %d", kind, len(got), len(expected[kind]))
		}
		for i, row := range expected[kind] {
			for key, want := range row {
				value := got[i][key]
				if key == "digital" || key == "assigned" {
					if n, ok := want.(float64); ok {
						want = n == 1
					}
				}
				if value == nil {
					value = ""
				}
				if want == nil {
					want = ""
				}
				if key == "height" || key == "width" || key == "bleed_height" || key == "bleed_width" || key == "pixel_height" || key == "pixel_width" {
					x, xe := strconv.ParseFloat(fmt.Sprint(value), 64)
					y, ye := strconv.ParseFloat(fmt.Sprint(want), 64)
					if xe == nil && ye == nil && x == y {
						continue
					}
				}
				if fmt.Sprint(value) != fmt.Sprint(want) {
					t.Fatalf("%s entry %v %s: %q vs %q", kind, row["entry_id"], key, fmt.Sprint(value), fmt.Sprint(want))
				}
			}
		}
	}
	compare("photos", src.Photos)
	compare("specs", src.Specs)
	sourcePhotos := len(src.Photos)
	sourceFields := len(expected["specs"]) * len(expected["specs"][0])
	for _, c := range []int64{50, 28536, 29631} {
		cohort, err := repo.Source(ctx, a, c, 0)
		if err != nil {
			t.Fatal("cohort source", c, err)
		}
		compare(fmt.Sprintf("photos_%d", c), cohort.Photos)
		compare(fmt.Sprintf("specs_%d", c), cohort.Specs)
		sourcePhotos += len(cohort.Photos)
		if len(expected[fmt.Sprintf("specs_%d", c)]) > 0 {
			sourceFields += len(expected[fmt.Sprintf("specs_%d", c)]) * len(expected[fmt.Sprintf("specs_%d", c)][0])
		}
	}

	files, e := storage.NewDownloadLocal(os.Getenv("CAMPAIGN_DOWNLOAD_ROOT"))
	if e != nil {
		t.Fatal(e)
	}
	defer files.Close()
	img := image.NewRGBA(image.Rect(0, 0, 32, 16))
	img.Set(1, 1, color.RGBA{0, 120, 160, 255})
	var pngBytes bytes.Buffer
	_ = png.Encode(&pngBytes, img)
	original := &downloadOriginals{raw: pngBytes.Bytes(), key: src.Photos[0].Key}
	renderer := &storage.CampaignLocalRenderer{Files: &storage.DownloadDocuments{Store: files}}
	specs := &storage.DownloadSpecs{Files: files}
	svc := services.NewCampaignDownloadService(repo, original, files, specs, renderer)
	option := func(key, kind string) models.DownloadOptions {
		return models.DownloadOptions{Kind: kind, Format: "both", MapStyle: "overview", Draft: true, RequestKey: key, Selections: []models.DownloadSelection{{MarketID: src.Specs[0].MarketID, Types: []string{"specs", "shipping", "campaign"}}}}
	}
	request := func(o models.DownloadOptions) models.DownloadJob {
		t.Helper()
		j, e := svc.Request(ctx, a, 29624, o)
		if e != nil {
			t.Fatal("request", e)
		}
		return j
	}
	finish := func(j models.DownloadJob) models.DownloadJob {
		t.Helper()
		if e = svc.ProcessOne(ctx); e != nil {
			t.Fatal("process", e)
		}
		j, e = svc.Job(ctx, a, 29624, j.ID)
		if e != nil || j.State != "ready" {
			t.Fatal("not ready", j.State, j.Error, e)
		}
		return j
	}
	photoOptions := option("download-photos-original-verification-001", "photos")
	photo := request(photoOptions)
	dedup := option("download-photos-dedup-verification-0001", "photos")
	dedup.Format = "id"
	same := request(dedup)
	if same.ID != photo.ID {
		t.Fatal("photo active deduplication failed")
	}
	photo = finish(photo)
	same = request(dedup)
	if same.ID != photo.ID {
		t.Fatal("deduplicated receipt lost after completion")
	}
	_, stream, _, e := svc.Download(ctx, a, 29624, photo.ID)
	if e != nil {
		t.Fatal(e)
	}
	zipBytes, e := io.ReadAll(stream)
	stream.Close()
	if e != nil {
		t.Fatal(e)
	}
	archive, e := zip.NewReader(bytes.NewReader(zipBytes), int64(len(zipBytes)))
	if e != nil || len(archive.File) != len(src.Photos) {
		t.Fatal("photo archive entries", e)
	}
	foundPhoto, missing := false, 0
	for _, member := range archive.File {
		f, _ := member.Open()
		body, _ := io.ReadAll(f)
		f.Close()
		if strings.HasSuffix(member.Name, ".missing.txt") {
			missing++
			if !bytes.Contains(body, []byte("unavailable")) {
				t.Fatal("missing notice")
			}
		} else {
			foundPhoto = bytes.Equal(body, pngBytes.Bytes())
		}
		if strings.Contains(member.Name, "..") || strings.Contains(string(body), "/Users/") {
			t.Fatal("private source path exposed")
		}
	}
	if !foundPhoto || missing == 0 {
		t.Fatal("original photo / missing notices not retained")
	}
	// Freeze is observable: changes to the source adapter cannot change queued bytes.
	frozen := request(option("download-photos-freeze-verification-0001", "photos"))
	original.raw = []byte("changed after capture")
	frozen = finish(frozen)
	if frozen.Asset.Digest != photo.Asset.Digest {
		t.Fatal("queued original bytes changed")
	}
	original.raw = pngBytes.Bytes()
	packageJob := finish(request(option("download-package-main-verification-0001", "package")))
	_, stream, _, e = svc.Download(ctx, a, 29624, packageJob.ID)
	if e != nil {
		t.Fatal(e)
	}
	zipBytes, _ = io.ReadAll(stream)
	stream.Close()
	archive, e = zip.NewReader(bytes.NewReader(zipBytes), int64(len(zipBytes)))
	if e != nil || len(archive.File) != 3 {
		t.Fatal("package entries", e)
	}
	output := "output/pdf"
	_ = os.MkdirAll(output, 0700)
	for _, member := range archive.File {
		f, _ := member.Open()
		body, _ := io.ReadAll(f)
		f.Close()
		if !bytes.HasPrefix(body, []byte("%PDF-")) {
			t.Fatal("non-PDF in package")
		}
		if e = os.WriteFile(filepath.Join(output, "download-"+filepath.Base(member.Name)), body, 0600); e != nil {
			t.Fatal(e)
		}
	}
	// Direct individual spec and byte-preserved custom PDF use the same renderer.
	direct := option("download-direct-spec-verification-00001", "pdf")
	direct.EntryID = src.Specs[0].EntryID
	direct.Selections[0].Types = []string{"specs"}
	single := finish(request(direct))
	_, f, _, e := svc.Download(ctx, a, 29624, single.ID)
	if e != nil {
		t.Fatal(e)
	}
	custom, _ := io.ReadAll(f)
	f.Close()
	asset, e := files.Put(ctx, "original-custom.pdf", bytes.NewReader(custom))
	if e != nil {
		t.Fatal(e)
	}
	customSpec := src.Specs[0]
	customSpec.CustomKey = asset.StorageKey
	p := models.DownloadPayload{Source: src, Options: direct}
	p.Source.Specs = []models.DownloadSpec{customSpec}
	out, notes, e := specs.RenderSpecs(ctx, p, models.DownloadMember{MarketID: customSpec.MarketID, EntryID: customSpec.EntryID, Kind: "specs"})
	if e != nil || len(notes) != 0 || !bytes.Equal(out, custom) {
		t.Fatal("original custom PDF changed", e)
	}
	badCustom, err := files.Put(ctx, "invalid-original.pdf", strings.NewReader("%PDF-1.7 invalid %%EOF"))
	if err != nil {
		t.Fatal(err)
	}
	fallbackSpec := customSpec
	fallbackSpec.CustomKey = badCustom.StorageKey
	p.Source.Specs = []models.DownloadSpec{customSpec, fallbackSpec}
	combined, notices, err := specs.RenderSpecs(ctx, p, models.DownloadMember{MarketID: customSpec.MarketID, Kind: "specs", Label: "Custom and standard specifications"})
	if err != nil || len(notices) != 1 || !bytes.HasPrefix(combined, []byte("%PDF-")) {
		t.Fatal("custom append / explicit standard fallback", err, notices)
	}
	_ = os.WriteFile(filepath.Join(output, "download-custom-and-fallback-example.pdf"), combined, 0600)
	customSpec.CustomKey = ""
	customSpec.Digital = false
	customSpec.Type = "Static Bulletin"
	customSpec.Height = "168"
	customSpec.Width = "576"
	customSpec.BleedHeight = "174"
	customSpec.BleedWidth = "582"
	customSpec.Shipping = "Production warehouse\n123 Sample Road\nHartford, CT 06103"
	p.Source.Specs = []models.DownloadSpec{customSpec}
	out, _, e = specs.RenderSpecs(ctx, p, models.DownloadMember{MarketID: customSpec.MarketID, Kind: "shipping", Label: "Static production example"})
	if e != nil {
		t.Fatal(e)
	}
	_ = os.WriteFile(filepath.Join(output, "download-static-shipping-example.pdf"), out, 0600)
	// Failed document prevents a partial ZIP; retry keeps frozen inputs.
	failing := services.NewCampaignDownloadService(repo, original, files, failingDownloadSpecs{}, renderer)
	bad := option("download-failed-package-verification-01", "package")
	bad.Selections[0].Types = []string{"shipping"}
	job := request(bad)
	if e = failing.ProcessOne(ctx); e == nil {
		t.Fatal("renderer failure accepted")
	}
	job, e = svc.Job(ctx, a, 29624, job.ID)
	if e != nil || job.State != "failed" || job.Key != "" {
		t.Fatal("failed package published", e)
	}
	retried, e := svc.Retry(ctx, a, 29624, job.ID, "download-retry-package-verification-01")
	if e != nil {
		t.Fatal(e)
	}
	retried = finish(retried)
	if retried.RetryOf != job.ID {
		t.Fatal("retry provenance")
	}
	// Same request key races, shared active limit, explicit cancellation.
	raceOptions := option("download-race-receipt-verification-001", "photos")
	var wg sync.WaitGroup
	ids := make(chan int64, 4)
	errs := make(chan error, 4)
	for range 4 {
		wg.Add(1)
		go func() { defer wg.Done(); j, e := svc.Request(ctx, a, 29624, raceOptions); ids <- j.ID; errs <- e }()
	}
	wg.Wait()
	close(ids)
	close(errs)
	var raceID int64
	for id := range ids {
		if raceID == 0 {
			raceID = id
		}
		if raceID != id {
			t.Fatal("duplicate raced request")
		}
	}
	for e := range errs {
		if e != nil {
			t.Fatal(e)
		}
	}
	o := option("download-limit-second-verification-001", "package")
	o.Selections[0].Types = []string{"specs"}
	second := request(o)
	o.RequestKey = "download-limit-third-verification-0001"
	o.Selections[0].Types = []string{"shipping"}
	third := request(o)
	o.RequestKey = "download-limit-fourth-verification-001"
	o.Selections[0].Types = []string{"campaign"}
	if _, e = svc.Request(ctx, a, 29624, o); e == nil {
		t.Fatal("shared three-job limit")
	}
	for _, id := range []int64{raceID, second.ID, third.ID} {
		if e = svc.Cancel(ctx, a, 29624, id); e != nil {
			t.Fatal(e)
		}
	}
	if e = svc.Cancel(ctx, a, 29624, raceID); !errors.Is(e, services.ErrConflict) {
		t.Fatal("terminal cancel accepted", e)
	}
	// Lease fencing and recoverable checkpoints; audit errors roll back ready.
	recoverable := request(option("download-recovery-verification-0000001", "package"))
	old, e := repo.Claim(ctx)
	if e != nil || old.ID != recoverable.ID {
		t.Fatal(e)
	}
	if _, e = db.Exec(`UPDATE downloads.jobs SET lease_until=clock_timestamp()-interval '1 second' WHERE id=$1`, old.ID); e != nil {
		t.Fatal(e)
	}
	if e = repo.Progress(ctx, old, 0, 20, "stale worker"); !errors.Is(e, services.ErrConflict) {
		t.Fatal("expired lease wrote progress", e)
	}
	if _, e = db.Exec(`CREATE FUNCTION downloads.qa_reject_ready() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN IF NEW.action='ready' THEN RAISE EXCEPTION 'verification audit failure';END IF;RETURN NEW;END $$;CREATE TRIGGER qa_reject_ready BEFORE INSERT ON downloads.events FOR EACH ROW EXECUTE FUNCTION downloads.qa_reject_ready()`); e != nil {
		t.Fatal(e)
	}
	if e = svc.ProcessOne(ctx); e == nil {
		t.Fatal("audit failure published ready")
	}
	current, _ := svc.Job(ctx, a, 29624, recoverable.ID)
	if current.State != "running" || current.Key != "" {
		t.Fatal("ready audit rollback")
	}
	parts, _ := repo.Parts(ctx, current)
	if len(parts) != 3 {
		t.Fatal("PDF checkpoints not durable")
	}
	if _, e = db.Exec(`UPDATE downloads.jobs SET lease_until=clock_timestamp()-interval '1 second' WHERE id=$1`, current.ID); e != nil {
		t.Fatal(e)
	}
	_, _ = db.Exec(`DROP TRIGGER qa_reject_ready ON downloads.events`)
	recoverable = finish(recoverable)
	if e = repo.Finish(ctx, old, models.FlightAsset{}, nil, nil, "stale"); !errors.Is(e, services.ErrConflict) {
		t.Fatal("stale worker overwrote ready", e)
	}
	other := models.StaffProfile{Role: "admin"}
	if e = db.QueryRow(`INSERT INTO users(firstname,lastname,email,password_hash,role_id) VALUES('Other','Staff','downloads-other@example.invalid','unused-test-hash',(SELECT id FROM roles WHERE name='admin')) RETURNING id,auth_version`).Scan(&other.ID, &other.AuthVersion); e != nil {
		t.Fatal(e)
	}
	if _, e = svc.Job(ctx, other, 29624, photo.ID); !errors.Is(e, services.ErrNotFound) {
		t.Fatal("other actor read job", e)
	}
	if _, e = svc.Job(ctx, a, 29631, photo.ID); !errors.Is(e, services.ErrNotFound) {
		t.Fatal("cross campaign read job", e)
	}
	vendor := a
	vendor.Role = "vendor"
	if _, e = svc.Job(ctx, vendor, 29624, photo.ID); !errors.Is(e, services.ErrForbidden) {
		t.Fatal("vendor access", e)
	}
	revokedJob := request(option("download-revoked-worker-verification-01", "photos"))
	if _, e = db.Exec(`UPDATE users SET auth_version=auth_version+1 WHERE id=$1`, a.ID); e != nil {
		t.Fatal(e)
	}
	if _, e = svc.Job(ctx, a, 29624, photo.ID); !errors.Is(e, services.ErrForbidden) {
		t.Fatal("revoked session", e)
	}
	if e = svc.ProcessOne(ctx); !errors.Is(e, services.ErrForbidden) {
		t.Fatal("revoked worker ran", e)
	}
	var revokedState string
	_ = db.QueryRow(`SELECT state FROM downloads.jobs WHERE id=$1`, revokedJob.ID).Scan(&revokedState)
	if revokedState != "failed" {
		t.Fatal("revoked worker published", revokedState)
	}
	_, _ = db.Exec(`UPDATE users SET auth_version=auth_version-1 WHERE id=$1`, a.ID)
	// Ready rows are immutable, expired downloads are denied, corrupt blobs fail checks.
	if _, e = db.Exec(`UPDATE downloads.jobs SET name='changed' WHERE id=$1`, photo.ID); e == nil {
		t.Fatal("ready history mutable")
	}
	_, _ = db.Exec(`ALTER TABLE downloads.jobs DISABLE TRIGGER download_job_immutable`)
	if _, e = db.Exec(`UPDATE downloads.jobs SET expires_at=clock_timestamp()-interval '1 second' WHERE id=$1`, single.ID); e != nil {
		t.Fatal(e)
	}
	_, _ = db.Exec(`ALTER TABLE downloads.jobs ENABLE TRIGGER download_job_immutable`)
	if _, _, _, e = svc.Download(ctx, a, 29624, single.ID); !errors.Is(e, services.ErrDownloadExpired) {
		t.Fatal("expired download served", e)
	}
	if e = os.WriteFile(filepath.Join(os.Getenv("CAMPAIGN_DOWNLOAD_ROOT"), photo.Key), []byte("corrupted"), 0600); e != nil {
		t.Fatal(e)
	}
	if _, _, _, e = svc.Download(ctx, a, 29624, photo.ID); !errors.Is(e, services.ErrNotFound) {
		t.Fatal("corrupt artifact served", e)
	}
	var after string
	_ = db.QueryRow(`SELECT md5(string_agg(data::text,'' ORDER BY source_table,source_id)) FROM legacy.records`).Scan(&after)
	if before != after {
		t.Fatal("source records changed")
	}
	public, _ := json.Marshal(recoverable)
	if bytes.Contains(public, []byte("storage_key")) || bytes.Contains(public, []byte("payload")) || bytes.Contains(public, []byte("lease_token")) {
		t.Fatal("private fields serialized")
	}
	report := map[string]any{"source_photos_compared": sourcePhotos, "source_spec_fields_compared": sourceFields, "photo_original_bytes": true, "missing_notices": missing, "frozen_inputs": true, "package_pdf_types": 3, "custom_pdf_bytes_preserved": true, "failed_package_and_retry": true, "concurrent_receipts": true, "shared_active_limit": true, "lease_fencing_and_checkpoints": true, "audit_rollback": true, "owner_campaign_and_auth": true, "terminal_immutability": true, "expiry_and_integrity": true, "source_preserved": true}
	raw, _ = json.MarshalIndent(report, "", "  ")
	if e = os.WriteFile(os.Getenv("DOA_DOWNLOAD_EVIDENCE_FILE"), raw, 0600); e != nil {
		t.Fatal(e)
	}
}
