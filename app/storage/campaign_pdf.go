package storage

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"gohst/app/campaignpdf"
	"gohst/app/models"
	"gohst/app/services"
	"gohst/views/pages"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

type CampaignPDFLocal struct{ root *os.Root }

func NewCampaignPDFLocal(path string) (*CampaignPDFLocal, error) {
	if e := os.MkdirAll(path, 0700); e != nil {
		return nil, e
	}
	r, e := os.OpenRoot(path)
	return &CampaignPDFLocal{r}, e
}
func (s *CampaignPDFLocal) Close() error { return s.root.Close() }
func (s *CampaignPDFLocal) Put(ctx context.Context, name string, pdf []byte) (models.FlightAsset, error) {
	var a models.FlightAsset
	if ctx.Err() != nil {
		return a, ctx.Err()
	}
	if len(pdf) > 128<<20 || !bytes.HasPrefix(pdf, []byte("%PDF-")) {
		return a, errors.New("invalid or oversized PDF")
	}
	hash := sha256.Sum256(pdf)
	key := hex.EncodeToString(hash[:])
	var nonce [16]byte
	if _, e := rand.Read(nonce[:]); e != nil {
		return a, e
	}
	temp := "pending-" + hex.EncodeToString(nonce[:])
	f, e := s.root.OpenFile(temp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return a, e
	}
	defer s.root.Remove(temp)
	_, e = f.Write(pdf)
	if e == nil {
		e = f.Sync()
	}
	ce := f.Close()
	if e == nil {
		e = ce
	}
	if e != nil {
		return a, e
	}
	if ctx.Err() != nil {
		return a, ctx.Err()
	}
	if e = s.root.Rename(temp, key); e != nil {
		return a, e
	}
	return models.FlightAsset{Name: name, MIME: "application/pdf", Digest: key, StorageKey: key, Size: int64(len(pdf))}, nil
}
func (s *CampaignPDFLocal) Open(ctx context.Context, key string) (services.ActivityAsset, services.ActivityAssetInfo, error) {
	var info services.ActivityAssetInfo
	if len(key) != 64 || strings.Trim(key, "0123456789abcdef") != "" {
		return nil, info, os.ErrNotExist
	}
	f, e := s.root.Open(key)
	if e != nil {
		return nil, info, e
	}
	st, e := f.Stat()
	if e != nil || !st.Mode().IsRegular() {
		f.Close()
		return nil, info, os.ErrNotExist
	}
	return f, services.ActivityAssetInfo{Name: key, Size: st.Size(), MIME: "application/pdf", Modified: st.ModTime()}, nil
}

type CampaignMapBackground interface {
	Ready() bool
	Background(context.Context, campaignpdf.View) (string, error)
}
type GoogleCampaignMap struct {
	Settings interface {
		Value(context.Context, string) (string, error)
	}
	Key    string
	Client *http.Client
}

func (s *GoogleCampaignMap) Ready() bool {
	if s == nil {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	key, _ := s.mapKey(ctx)
	return key != ""
}
func (s *GoogleCampaignMap) mapKey(ctx context.Context) (string, error) {
	if s.Key != "" || s.Settings == nil {
		return s.Key, nil
	}
	return s.Settings.Value(ctx, "maps_static_key")
}

func (s *GoogleCampaignMap) Background(ctx context.Context, v campaignpdf.View) (string, error) {
	if !s.Ready() {
		return "", errors.New("street map adapter unavailable")
	}
	key, e := s.mapKey(ctx)
	if e != nil || key == "" {
		return "", errors.New("static map credentials unavailable")
	}
	q := url.Values{"key": {key}, "center": {fmt.Sprintf("%.7f,%.7f", v.Latitude, v.Longitude)}, "zoom": {strconv.Itoa(v.Zoom)}, "size": {"640x400"}, "scale": {"2"}, "maptype": {"roadmap"}}
	req, e := http.NewRequestWithContext(ctx, http.MethodGet, "https://maps.googleapis.com/maps/api/staticmap?"+q.Encode(), nil)
	if e != nil {
		return "", errors.New("map request unavailable")
	}
	client := s.Client
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	}
	response, e := client.Do(req)
	if e != nil {
		return "", errors.New("street map provider could not be reached")
	}
	defer response.Body.Close()
	if response.StatusCode != 200 {
		return "", errors.New("street map provider returned an error")
	}
	data, e := io.ReadAll(io.LimitReader(response.Body, (8<<20)+1))
	if e != nil || len(data) > 8<<20 {
		return "", errors.New("street map image could not be read")
	}
	kind := http.DetectContentType(data)
	if kind != "image/png" && kind != "image/jpeg" {
		return "", errors.New("street map provider returned an invalid image")
	}
	return "data:" + kind + ";base64," + base64.StdEncoding.EncodeToString(data), nil
}

type CampaignLocalRenderer struct {
	Files services.DocumentFiles
	Maps  CampaignMapBackground
	slots chan struct{}
	once  sync.Once
}

func (s *CampaignLocalRenderer) StreetMapsReady() bool { return s.Maps != nil && s.Maps.Ready() }

// Inspect checks each distinct source reference without reading the full image bundle.
func (s *CampaignLocalRenderer) Inspect(ctx context.Context, d *models.CampaignPDFSnapshot) {
	checked := map[string]bool{}
	available := map[string]bool{}
	for _, m := range d.Markets {
		for _, b := range m.Boards {
			if !services.ValidCoverageCoordinate(b.Latitude, b.Longitude) && !b.Archived {
				d.Warnings = append(d.Warnings, "Board "+b.Identifier(d.Options.Format)+" has no usable map coordinates.")
			}
			if !b.Selected {
				continue
			}
			refs := []struct {
				image models.CampaignPDFImage
				name  string
			}{{b.Photo, "photo"}}
			if b.LocationImage {
				refs = append(refs, struct {
					image models.CampaignPDFImage
					name  string
				}{b.Location, "location image"})
			}
			if b.DetailImage {
				refs = append(refs, struct {
					image models.CampaignPDFImage
					name  string
				}{b.Detail, "detail image"})
			}
			for _, ref := range refs {
				key := ref.image.Key
				if !checked[key] {
					checked[key] = true
					if key != "" && s.Files != nil {
						f, info, e := s.Files.Open(ctx, key)
						if e == nil {
							var head [512]byte
							n, _ := f.Read(head[:])
							f.Close()
							kind := http.DetectContentType(head[:n])
							available[key] = info.Size > 0 && info.Size <= 16<<20 && strings.HasPrefix(kind, "image/") && kind != "image/svg+xml"
						}
					}
				}
				if !available[key] {
					d.Warnings = append(d.Warnings, "Board "+b.Identifier(d.Options.Format)+" "+ref.name+" is unavailable or unsupported. Final generation requires this image.")
				}
			}
		}
	}
}
func (s *CampaignLocalRenderer) Render(ctx context.Context, d models.CampaignPDFSnapshot) ([]byte, []byte, error) {
	s.once.Do(func() { s.slots = make(chan struct{}, 1) })
	select {
	case s.slots <- struct{}{}:
		defer func() { <-s.slots }()
	case <-ctx.Done():
		return nil, nil, ctx.Err()
	}
	if d.SourceIncomplete && !d.Options.Draft {
		return nil, nil, &services.CampaignPDFError{Message: "Required campaign source data is unavailable. Refresh the import or generate a labelled layout draft."}
	}
	manifest := []map[string]any{}
	cache := map[string]models.CampaignPDFImage{}
	total := 0
	load := func(ref models.CampaignPDFImage, label string, required bool) (models.CampaignPDFImage, error) {
		if found, ok := cache[ref.Key]; ok && ref.Key != "" {
			return found, nil
		}
		ref.Missing = true
		if ref.Key != "" && s.Files != nil {
			f, info, e := s.Files.Open(ctx, ref.Key)
			if e == nil {
				data, readErr := io.ReadAll(io.LimitReader(f, (16<<20)+1))
				f.Close()
				kind := http.DetectContentType(data)
				if readErr == nil && len(data) > 0 && len(data) <= 16<<20 && strings.HasPrefix(kind, "image/") && kind != "image/svg+xml" {
					total += len(data)
					if total > 240<<20 {
						return ref, &services.CampaignPDFError{Message: "This PDF exceeds the image bundle limit. Generate individual market PDFs."}
					}
					hash := sha256.Sum256(data)
					ref.Digest = hex.EncodeToString(hash[:])
					ref.Data = "data:" + kind + ";base64," + base64.StdEncoding.EncodeToString(data)
					ref.Missing = false
					manifest = append(manifest, map[string]any{"label": label, "digest": ref.Digest, "size": len(data), "mime": info.MIME})
				}
			}
		}
		if ref.Missing {
			if required && !d.Options.Draft {
				return ref, &services.CampaignPDFError{Message: label + " is unavailable. Restore the source image or generate a labelled layout draft."}
			}
			d.Warnings = append(d.Warnings, label+" is unavailable.")
		}
		if ref.Key != "" {
			cache[ref.Key] = ref
		}
		return ref, nil
	}
	maps := map[string]string{}
	for mi := range d.Markets {
		m := &d.Markets[mi]
		points := []campaignpdf.Point{}
		seen := map[string]bool{}
		for bi := range m.Boards {
			b := &m.Boards[bi]
			var e error
			if b.Selected {
				if b.Logo.Key != "" {
					b.Logo, e = load(b.Logo, "Board "+b.Identifier(d.Options.Format)+" vendor logo", false)
					if e != nil {
						return nil, nil, e
					}
				}
				b.Photo, e = load(b.Photo, "Board "+b.Identifier(d.Options.Format)+" photo", true)
				if e != nil {
					return nil, nil, e
				}
				if b.LocationImage {
					b.Location, e = load(b.Location, "Board "+b.Identifier(d.Options.Format)+" location image", true)
					if e != nil {
						return nil, nil, e
					}
				}
				if b.DetailImage {
					b.Detail, e = load(b.Detail, "Board "+b.Identifier(d.Options.Format)+" detail image", true)
					if e != nil {
						return nil, nil, e
					}
				}
			}
			if b.Pin != "" && !seen[b.Pin] {
				color := "#146a9d"
				if b.Digital {
					color = "#d62645"
				}
				points = append(points, campaignpdf.Point{Latitude: *b.Latitude, Longitude: *b.Longitude, Label: b.Pin, Color: color})
				seen[b.Pin] = true
			}
			if b.Selected && !b.LocationImage {
				lat, lon := b.Latitude, b.Longitude
				if !b.ShowMap {
					lat, lon = b.MarketLatitude, b.MarketLongitude
				}
				detailPoints := []campaignpdf.Point{}
				if services.ValidCoverageCoordinate(lat, lon) {
					detailPoints = append(detailPoints, campaignpdf.Point{Latitude: *lat, Longitude: *lon, Label: "Location", Color: "#146a9d", Hidden: !b.ShowMap})
				}
				svg, e := s.mapSVG(ctx, d.Options, detailPoints, true, &manifest)
				if e != nil {
					return nil, nil, e
				}
				maps[fmt.Sprintf("board:%d", b.EntryID)] = svg
			}
		}
		if d.Options.EntryID > 0 {
			continue
		}
		for _, t := range m.Targets {
			if services.ValidCoverageCoordinate(t.Latitude, t.Longitude) {
				points = append(points, campaignpdf.Point{Latitude: *t.Latitude, Longitude: *t.Longitude, Label: t.Pin, Color: "#b77909"})
			}
		}
		svg, e := s.mapSVG(ctx, d.Options, points, false, &manifest)
		if e != nil {
			return nil, nil, e
		}
		maps[fmt.Sprintf("market:%d", m.ID)] = svg
	}
	logo, e := os.ReadFile("public/brand/doa-logo-light.png")
	if e != nil {
		return nil, nil, e
	}
	logoData := "data:image/png;base64," + base64.StdEncoding.EncodeToString(logo)
	css, e := campaignPrintCSS()
	if e != nil {
		return nil, nil, e
	}
	chunks, e := pages.CampaignPDFHTML(ctx, d, maps, logoData, css)
	if e != nil {
		return nil, nil, e
	}
	payload, e := json.Marshal(map[string]any{"chunks": chunks})
	if e != nil {
		return nil, nil, e
	}
	cmd := exec.CommandContext(ctx, "node", "scripts/campaign-pdf/render.mjs")
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
	cmd.WaitDelay = 5 * time.Second
	cmd.Stdin = bytes.NewReader(payload)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	pdf, e := cmd.Output()
	if e != nil {
		slog.Warn("campaign PDF renderer failed", "details", string(stderr.Bytes()[:min(stderr.Len(), 2500)]))
		return nil, nil, &services.CampaignPDFError{Message: "The PDF renderer could not fit or load all document pages. Review long descriptions and unavailable images, then retry."}
	}
	if len(pdf) > 128<<20 || !bytes.HasPrefix(pdf, []byte("%PDF-")) {
		return nil, nil, errors.New("invalid campaign PDF output")
	}
	index, _ := json.Marshal(map[string]any{"assets": manifest, "warnings": d.Warnings, "layout": "doa-campaign-v1", "base_snapshot_id": d.BaseSnapshotID, "base_captured_at": d.BaseCapturedAt, "direction_digest": d.DirectionDigest, "captured_at": d.CapturedAt, "options": d.Options})
	return pdf, index, nil
}
func (s *CampaignLocalRenderer) mapSVG(ctx context.Context, o models.CampaignPDFOptions, points []campaignpdf.Point, detail bool, manifest *[]map[string]any) (string, error) {
	v := campaignpdf.Viewport(points, detail)
	if detail && len(points) == 1 && points[0].Hidden {
		v.Zoom = 15
	}
	background := ""
	if len(points) == 0 {
		if !o.Draft {
			return "", &services.CampaignPDFError{Message: "A required map has no usable coordinates. Correct the inventory or generate a labelled layout draft."}
		}
		return campaignpdf.SVG(points, v, ""), nil
	}
	if o.MapStyle == "street" {
		if !s.StreetMapsReady() {
			return "", &services.CampaignPDFError{Message: "Street-map rendering is not configured for this application."}
		}
		var e error
		background, e = s.Maps.Background(ctx, v)
		if e != nil {
			return "", &services.CampaignPDFError{Message: "A street-map background could not be generated. Retry or choose coordinate overview draft."}
		}
	}
	hash := sha256.Sum256([]byte(background))
	*manifest = append(*manifest, map[string]any{"map_style": o.MapStyle, "latitude": v.Latitude, "longitude": v.Longitude, "zoom": v.Zoom, "background_digest": hex.EncodeToString(hash[:])})
	return campaignpdf.SVG(points, v, background), nil
}
func campaignPrintCSS() (string, error) {
	raw, e := os.ReadFile("static/dist/.vite/manifest.json")
	if e != nil {
		return "", e
	}
	var manifest map[string]struct {
		File string `json:"file"`
	}
	if e = json.Unmarshal(raw, &manifest); e != nil {
		return "", e
	}
	name := manifest["assets/css/entry.css"].File
	if !strings.HasPrefix(name, "assets/") || filepath.Clean(name) != name {
		return "", errors.New("compiled document styles unavailable")
	}
	data, e := os.ReadFile(filepath.Join("static/dist", name))
	return string(data), e
}
