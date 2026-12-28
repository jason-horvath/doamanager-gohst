package storage

import (
	"bytes"
	"context"
	"encoding/base64"
	"gohst/app/campaignpdf"
	"gohst/app/models"
	"gohst/app/services"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type pdfRoundTrip func(*http.Request) (*http.Response, error)

func (f pdfRoundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func TestCampaignMapProviderBoundary(t *testing.T) {
	png, _ := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVQIHWP4z8DwHwAFgAI/ScLbtAAAAABJRU5ErkJggg==")
	provider := &GoogleCampaignMap{Key: "verification-only", Client: &http.Client{Transport: pdfRoundTrip(func(r *http.Request) (*http.Response, error) {
		if r.URL.Scheme != "https" || r.URL.Host != "maps.googleapis.com" || r.URL.Query().Get("center") != "40.0000000,-75.0000000" || r.URL.Query().Get("key") != "verification-only" {
			t.Fatal("map destination or view changed")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(string(png)))}, nil
	})}}
	if image, e := provider.Background(context.Background(), campaignpdf.View{Latitude: 40, Longitude: -75, Zoom: 9}); e != nil || !strings.HasPrefix(image, "data:image/png;base64,") {
		t.Fatal(e)
	}
	provider.Client.Transport = pdfRoundTrip(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 403, Body: io.NopCloser(strings.NewReader("secret provider detail"))}, nil
	})
	if _, e := provider.Background(context.Background(), campaignpdf.View{}); e == nil || strings.Contains(e.Error(), "secret") {
		t.Fatal("provider failure leaked details")
	}
	renderer := &CampaignLocalRenderer{}
	if _, e := renderer.mapSVG(context.Background(), models.CampaignPDFOptions{MapStyle: "street"}, []campaignpdf.Point{{Latitude: 40, Longitude: -75}}, false, &[]map[string]any{}); e == nil {
		t.Fatal("missing map configuration accepted")
	}
}
func TestCampaignArtifactAtomicPublication(t *testing.T) {
	f, e := NewCampaignPDFLocal(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	defer f.Close()
	body := []byte("%PDF-1.7\n" + strings.Repeat("verification", 100000))
	var group sync.WaitGroup
	for range 8 {
		group.Add(1)
		go func() {
			defer group.Done()
			a, e := f.Put(context.Background(), "test.pdf", body)
			if e != nil {
				t.Error(e)
				return
			}
			r, info, e := f.Open(context.Background(), a.StorageKey)
			if e != nil {
				t.Error(e)
				return
			}
			defer r.Close()
			actual, e := io.ReadAll(r)
			if e != nil || len(actual) != len(body) || info.Size != int64(len(body)) {
				t.Error("partially published artifact", e)
			}
		}()
	}
	group.Wait()
	if _, _, e = f.Open(context.Background(), "../../secret"); e == nil {
		t.Fatal("unsafe storage key accepted")
	}
}

// Explicit adapter verification: real Chromium, real image decoding and the
// multi-part PDF merge. Its colored portrait fixture is not campaign content.
func TestCampaignPDFRendererIntegration(t *testing.T) {
	if os.Getenv("DOA_PDF_RENDER_TEST") != "1" {
		t.Skip("set DOA_PDF_RENDER_TEST=1 for offline browser integration")
	}
	root, e := filepath.Abs("../..")
	if e != nil {
		t.Fatal(e)
	}
	t.Chdir(root)
	files, e := NewFlightLocal(t.TempDir(), nil)
	if e != nil {
		t.Fatal(e)
	}
	defer files.Close()
	documents := &DocumentLocal{FlightLocal: files}
	var imageBytes bytes.Buffer
	picture := image.NewRGBA(image.Rect(0, 0, 320, 480))
	for y := 0; y < 480; y++ {
		for x := 0; x < 320; x++ {
			colors := []color.RGBA{{255, 0, 0, 255}, {0, 200, 0, 255}, {0, 0, 255, 255}, {255, 200, 0, 255}}
			picture.SetRGBA(x, y, colors[(y/240)*2+x/160])
		}
	}
	if e = png.Encode(&imageBytes, picture); e != nil {
		t.Fatal(e)
	}
	imageAsset, e := documents.Put(context.Background(), "portrait-fixture.png", bytes.NewReader(imageBytes.Bytes()))
	if e != nil {
		t.Fatal(e)
	}
	lat, lon := 40., -75.
	d := models.CampaignPDFSnapshot{Campaign: models.Campaign{ID: 1, Name: "Document layout verification only", AgencyName: "Verification agency", StartRaw: "2026-12-01", EndRaw: "2026-12-31"}, Options: models.CampaignPDFOptions{Cover: true, Key: true, Format: "both", MapStyle: "overview", Draft: true}, CapturedAt: time.Now().UTC(), Markets: []models.CampaignPDFMarket{{ID: 1, Name: "Verification market"}}}
	for i := int64(1); i <= 26; i++ {
		d.Markets[0].Boards = append(d.Markets[0].Boards, models.CampaignPDFBoard{EntryID: i, ID: i, Found: true, Selected: true, ShowMap: true, Name: "Portrait image - all four corners must remain visible", Format: "Digital bulletin", Height: "168", Width: "576", Digital: true, Latitude: &lat, Longitude: &lon, Photo: models.CampaignPDFImage{Key: imageAsset.StorageKey}, Description: "Ordinary short description."})
	}
	d.Markets[0].Boards[0].Description = "<p><strong>" + strings.Repeat("Detailed campaign copy retained in full. ", 120) + "END OF LONG COPY</strong></p>"
	d.Selected = 26
	services.PlanPDFPins(&d)
	renderer := &CampaignLocalRenderer{Files: documents}
	pdf, manifest, e := renderer.Render(context.Background(), d)
	if e != nil {
		t.Fatal(e)
	}
	if !bytes.Contains(manifest, []byte(imageAsset.Digest)) {
		t.Fatal("image digest missing from manifest")
	}
	os.MkdirAll("tmp/pdfs", 0700)
	if e = os.WriteFile("tmp/pdfs/renderer-verification.pdf", pdf, 0600); e != nil {
		t.Fatal(e)
	}
	// Final mode rejects missing photos instead of publishing partial success.
	d.Options.Draft = false
	d.Options.MapStyle = "street"
	d.Markets[0].Boards[0].Photo.Key = "native/" + strings.Repeat("0", 64)
	if _, _, e = renderer.Render(context.Background(), d); e == nil {
		t.Fatal("missing required final photograph accepted")
	}
}
