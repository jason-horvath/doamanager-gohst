package services

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"gohst/app/downloads"
	"gohst/app/models"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"time"
)

var ErrDownloadExpired = errors.New("This download expired. Request a fresh package from the campaign.")

type DownloadRepository interface {
	Source(context.Context, models.StaffProfile, int64, int64) (models.DownloadSource, error)
	Jobs(context.Context, models.StaffProfile, int64, int) ([]models.DownloadJob, int64, error)
	Job(context.Context, models.StaffProfile, int64, int64) (models.DownloadJob, error)
	Enqueue(context.Context, models.StaffProfile, models.DownloadPayload) (models.DownloadJob, error)
	Cancel(context.Context, models.StaffProfile, int64, int64) error
	Claim(context.Context) (models.DownloadJob, error)
	Alive(context.Context, models.DownloadJob) error
	Progress(context.Context, models.DownloadJob, int, int, string) error
	Parts(context.Context, models.DownloadJob) (map[int]models.DownloadFile, error)
	Checkpoint(context.Context, models.DownloadJob, int, models.DownloadFile) error
	Finish(context.Context, models.DownloadJob, models.FlightAsset, []models.DownloadMember, []string, string) error
	LiveKeys(context.Context) (map[string]bool, error)
}
type DownloadSpecRenderer interface {
	RenderSpecs(context.Context, models.DownloadPayload, models.DownloadMember) ([]byte, []string, error)
}
type downloadPruner interface {
	Prune(context.Context, map[string]bool) error
}
type CampaignDownloadService struct {
	productionPhone string
	repo            DownloadRepository
	originals       DocumentFiles
	files           FlightFiles
	specs           DownloadSpecRenderer
	campaign        CampaignPDFRenderer
}

func NewCampaignDownloadService(r DownloadRepository, o DocumentFiles, f FlightFiles, s DownloadSpecRenderer, c CampaignPDFRenderer) *CampaignDownloadService {
	return &CampaignDownloadService{repo: r, originals: o, files: f, specs: s, campaign: c}
}
func (s *CampaignDownloadService) WithProductionPhone(phone string) *CampaignDownloadService {
	s.productionPhone = strings.TrimSpace(phone)
	return s
}
func downloadProblem(s string) error { return &ValidationError{Fields: map[string]string{"_form": s}} }
func (s *CampaignDownloadService) Page(ctx context.Context, a models.StaffProfile, c, entry int64, page int) (models.DownloadPage, error) {
	d := models.DownloadPage{Page: page, EntryID: entry, MapReady: s.campaign.StreetMapsReady()}
	if !canBrowse(a) {
		return d, ErrForbidden
	}
	if page < 1 || page > 1000000 || entry < 0 || c < 0 {
		return d, ErrInvalidFilter
	}
	if c > 0 {
		src, e := s.repo.Source(ctx, a, c, entry)
		if e != nil {
			return d, notFound(e)
		}
		d.Campaign = &src.PDF.Document.Campaign
		d.Format = src.PDF.Document.DefaultFormat
		d.Warnings = src.Warnings
		d.Markets = src.Markets
		for _, p := range src.Photos {
			if p.Assigned {
				d.PhotoCount++
			} else {
				d.OmittedPhotos++
			}
		}
	}
	var e error
	d.Jobs, d.Total, e = s.repo.Jobs(ctx, a, c, page)
	return d, notFound(e)
}
func (s *CampaignDownloadService) Job(ctx context.Context, a models.StaffProfile, c, id int64) (models.DownloadJob, error) {
	if !canBrowse(a) {
		return models.DownloadJob{}, ErrForbidden
	}
	j, e := s.repo.Job(ctx, a, c, id)
	return j, notFound(e)
}
func (s *CampaignDownloadService) Request(ctx context.Context, a models.StaffProfile, c int64, o models.DownloadOptions) (models.DownloadJob, error) {
	var j models.DownloadJob
	if !canBrowse(a) {
		return j, ErrForbidden
	}
	if !noteRequestKey.MatchString(o.RequestKey) || o.EntryID < 0 {
		return j, ErrInvalidFilter
	}
	src, e := s.repo.Source(ctx, a, c, o.EntryID)
	if e != nil {
		return j, notFound(e)
	}
	if src.PDF.Document.Campaign.RowStatus != 1 {
		return j, ErrDeleted
	}
	if o.Format == "" {
		o.Format = src.PDF.Document.DefaultFormat
	}
	if o.MapStyle == "" {
		o.MapStyle = "street"
	}
	src.ProductionPhone = s.productionPhone
	p, e := downloads.Plan(src, o)
	if e != nil {
		return j, downloadProblem(e.Error())
	}
	hasCampaign := false
	for _, m := range p.Members {
		hasCampaign = hasCampaign || m.Kind == "campaign"
	}
	if hasCampaign && (!oneOf(o.MapStyle, "street", "overview") || o.MapStyle == "overview" && !o.Draft) {
		return j, downloadProblem("Coordinate overview is available only for labelled drafts.")
	}
	if hasCampaign && o.MapStyle == "street" && !s.campaign.StreetMapsReady() {
		return j, downloadProblem("Final campaign PDFs require configured street maps. Select a labelled layout draft or omit campaign PDFs.")
	}
	if hasCampaign {
		count := map[int64]int{}
		for _, spec := range src.Specs {
			count[spec.MarketID]++
		}
		for _, m := range p.Members {
			if m.Kind == "campaign" && count[m.MarketID] > 1500 {
				return j, downloadProblem("A campaign PDF supports up to 1,500 entries per market.")
			}
		}
	}
	if e = s.freeze(ctx, &p); e != nil {
		return j, e
	}
	return s.repo.Enqueue(ctx, a, p)
}
func (s *CampaignDownloadService) freeze(ctx context.Context, p *models.DownloadPayload) error {
	var total int64
	capture := func(key, name string) (models.DownloadFile, error) {
		if f, ok := p.Files[key]; ok {
			return f, nil
		}
		missing := models.DownloadFile{Name: name, Missing: true}
		if key == "" {
			return missing, nil
		}
		f, info, e := s.originals.Open(ctx, key)
		if e != nil {
			if ctx.Err() != nil {
				return missing, ctx.Err()
			}
			p.Files[key] = missing
			return missing, nil
		}
		defer f.Close()
		if info.Size > 16<<20 || total+info.Size > 240<<20 {
			return missing, downloadProblem("Source files exceed 16 MB per file or 240 MB per package. Choose fewer markets.")
		}
		raw, e := io.ReadAll(io.LimitReader(f, (16<<20)+1))
		if e != nil {
			return missing, e
		}
		if len(raw) > 16<<20 || total+int64(len(raw)) > 240<<20 {
			return missing, downloadProblem("Source files exceed the package size limit. Choose fewer markets.")
		}
		if len(raw) == 0 {
			p.Files[key] = missing
			return missing, nil
		}
		asset, e := s.files.Put(ctx, name, bytes.NewReader(raw))
		if e != nil {
			return missing, e
		}
		total += asset.Size
		v := models.DownloadFile{Key: asset.StorageKey, Digest: asset.Digest, Size: asset.Size, MIME: asset.MIME, Name: name}
		p.Files[key] = v
		return v, nil
	}
	wanted := map[int64]map[string]bool{}
	for _, m := range p.Members {
		if wanted[m.MarketID] == nil {
			wanted[m.MarketID] = map[string]bool{}
		}
		wanted[m.MarketID][m.Kind] = true
	}
	used := map[string]bool{}
	for i, m := range p.Members {
		if m.Kind != "photo" {
			continue
		}
		f, e := capture(m.Key, m.Label)
		if e != nil {
			return e
		}
		ext := map[string]string{"image/jpeg": ".jpg", "image/png": ".png", "image/gif": ".gif", "image/webp": ".webp", "image/bmp": ".bmp", "image/tiff": ".tiff"}[f.MIME]
		if f.Missing {
			ext = ".missing.txt"
			m.Missing = true
			p.Source.Warnings = append(p.Source.Warnings, "Photo unavailable for "+m.Label+"; a notice will be included.")
		} else if ext == "" {
			ext = strings.ToLower(filepath.Ext(m.Key))
			if len(ext) > 10 || strings.Trim(ext, ".abcdefghijklmnopqrstuvwxyz0123456789") != "" || ext == "" {
				ext = ".bin"
			}
		}
		m.Name = downloads.Unique(used, m.Name+ext)
		m.Key = f.Key
		m.Digest = f.Digest
		m.Size = f.Size
		p.Members[i] = m
	}
	for i, b := range p.Source.Specs {
		if !(wanted[b.MarketID]["specs"] || wanted[b.MarketID]["shipping"]) || b.CustomID <= 0 {
			continue
		}
		f, e := capture(b.CustomKey, "custom-spec.pdf")
		if e != nil {
			return e
		}
		if f.Missing || f.MIME != "application/pdf" {
			p.Source.Specs[i].CustomKey = ""
			p.Source.Warnings = append(p.Source.Warnings, fmt.Sprintf("Custom specifications unavailable for %d; standard specifications will be generated.", b.BoardID))
		} else {
			p.Source.Specs[i].CustomKey = f.Key
		}
	}
	for k, img := range p.Source.PDF.Images {
		var entry int64
		_, _ = fmt.Sscanf(k, "%d:", &entry)
		market := int64(0)
		for _, m := range p.Source.PDF.Document.Markets {
			for _, b := range m.Boards {
				if b.EntryID == entry {
					market = m.ID
				}
			}
		}
		if !wanted[market]["campaign"] {
			delete(p.Source.PDF.Images, k)
			continue
		}
		f, e := capture(img.Key, "campaign-image")
		if e != nil {
			return e
		}
		img.Key = ""
		if !f.Missing {
			img.Key = "download/" + f.Key
			img.Digest = f.Digest
		}
		p.Source.PDF.Images[k] = img
	}
	return nil
}
func (s *CampaignDownloadService) Cancel(ctx context.Context, a models.StaffProfile, c, id int64) error {
	if !canBrowse(a) {
		return ErrForbidden
	}
	return notFound(s.repo.Cancel(ctx, a, c, id))
}
func (s *CampaignDownloadService) Retry(ctx context.Context, a models.StaffProfile, c, id int64, key string) (models.DownloadJob, error) {
	j, e := s.Job(ctx, a, c, id)
	if e != nil {
		return j, e
	}
	if j.Expired {
		return j, ErrDownloadExpired
	}
	if !oneOf(j.State, "failed", "cancelled") || !noteRequestKey.MatchString(key) {
		return j, ErrConflict
	}
	var p models.DownloadPayload
	if e = json.Unmarshal(j.Payload, &p); e != nil {
		return j, e
	}
	p.Options.RequestKey = key
	p.RetryOf = j.ID
	return s.repo.Enqueue(ctx, a, p)
}
func (s *CampaignDownloadService) verified(ctx context.Context, key, digest string) (ActivityAsset, ActivityAssetInfo, error) {
	f, info, e := s.files.Open(ctx, key)
	if e != nil {
		return nil, info, ErrNotFound
	}
	h := sha256.New()
	if _, e = io.Copy(h, f); e != nil || hex.EncodeToString(h.Sum(nil)) != digest {
		f.Close()
		return nil, info, ErrNotFound
	}
	if _, e = f.Seek(0, 0); e != nil {
		f.Close()
		return nil, info, e
	}
	return f, info, nil
}
func (s *CampaignDownloadService) Download(ctx context.Context, a models.StaffProfile, c, id int64) (models.DownloadJob, ActivityAsset, ActivityAssetInfo, error) {
	j, e := s.Job(ctx, a, c, id)
	if e != nil {
		return j, nil, ActivityAssetInfo{}, e
	}
	if j.Expired {
		return j, nil, ActivityAssetInfo{}, ErrDownloadExpired
	}
	if j.State != "ready" {
		return j, nil, ActivityAssetInfo{}, ErrConflict
	}
	f, info, e := s.verified(ctx, j.Key, j.Asset.Digest)
	return j, f, info, e
}
func (s *CampaignDownloadService) Run(ctx context.Context) {
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	n := 0
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			_ = s.ProcessOne(ctx)
			n++
			if n%300 == 0 {
				if p, ok := s.files.(downloadPruner); ok {
					if keys, e := s.repo.LiveKeys(ctx); e == nil {
						_ = p.Prune(ctx, keys)
					}
				}
			}
		}
	}
}
func (s *CampaignDownloadService) ProcessOne(ctx context.Context) (result error) {
	j, e := s.repo.Claim(ctx)
	if e != nil {
		return e
	}
	var p models.DownloadPayload
	if e = json.Unmarshal(j.Payload, &p); e != nil {
		return e
	}
	warnings := append([]string{}, p.Source.Warnings...)
	manifest := []models.DownloadMember{}
	fail := func(msg string) error { return s.repo.Finish(ctx, j, models.FlightAsset{}, manifest, warnings, msg) }
	defer func() {
		if recover() != nil {
			_ = fail("Download processing stopped. Retry the captured request.")
			result = errors.New("download worker panic")
		}
	}()
	work, cancel := context.WithTimeout(ctx, 30*time.Minute)
	defer cancel()
	if e = s.repo.Alive(work, j); e != nil {
		_ = fail("The requesting account is no longer authorized.")
		return e
	}
	done := make(chan struct{})
	defer close(done)
	go func() {
		t := time.NewTicker(5 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-done:
				return
			case <-work.Done():
				return
			case <-t.C:
				if s.repo.Alive(work, j) != nil {
					cancel()
					return
				}
			}
		}
	}()
	for _, f := range p.Files {
		if f.Missing {
			continue
		}
		input, _, err := s.verified(work, f.Key, f.Digest)
		if err != nil {
			_ = fail("A captured source file is unavailable or changed. Request a fresh package.")
			return err
		}
		input.Close()
	}
	parts, e := s.repo.Parts(work, j)
	if e != nil {
		return e
	}
	for i, m := range p.Members {
		if e = s.repo.Progress(work, j, i, max(1, i*80/len(p.Members)), m.Label); e != nil {
			return e
		}
		if m.Kind != "photo" {
			part, ok := parts[i]
			if ok {
				f, _, err := s.verified(work, part.Key, part.Digest)
				if err != nil {
					_ = fail("A completed document failed its integrity check. Request a fresh package.")
					return err
				}
				f.Close()
			} else {
				var raw []byte
				var notes []string
				if m.Kind == "campaign" {
					doc := p.Source.PDF
					doc.RestoreImages()
					d := doc.Document
					d.Markets = nil
					d.Selected = 0
					for _, market := range doc.Document.Markets {
						if market.ID != m.MarketID {
							continue
						}
						boards := []models.CampaignPDFBoard{}
						for _, b := range market.Boards {
							if b.Selected && b.Found && (!b.Archived || m.EntryID > 0) {
								boards = append(boards, b)
								d.Selected++
							}
						}
						market.Boards = boards
						d.Markets = append(d.Markets, market)
					}
					d.Options = models.CampaignPDFOptions{MarketID: m.MarketID, EntryID: m.EntryID, Format: p.Options.Format, Draft: p.Options.Draft, MapStyle: p.Options.MapStyle, Key: true}
					raw, _, e = s.campaign.Render(work, d)
				} else {
					raw, notes, e = s.specs.RenderSpecs(work, p, m)
					warnings = append(warnings, notes...)
				}
				if e != nil || len(raw) > 128<<20 || !bytes.HasPrefix(raw, []byte("%PDF-")) || !bytes.HasSuffix(bytes.TrimSpace(raw), []byte("%%EOF")) {
					slog.Warn("campaign download document failed", "job_id", j.ID, "kind", m.Kind, "market_id", m.MarketID, "error", e)
					_ = fail(m.Label + " could not be generated. No partial package was published.")
					if e == nil {
						e = errors.New("invalid PDF")
					}
					return e
				}
				var asset models.FlightAsset
				asset, e = s.files.Put(work, filepath.Base(m.Name), bytes.NewReader(raw))
				if e != nil {
					_ = fail("The generated document could not be saved.")
					return e
				}
				part = models.DownloadFile{Key: asset.StorageKey, Digest: asset.Digest, Size: asset.Size, Name: asset.Name, MIME: "application/pdf"}
				if e = s.repo.Checkpoint(work, j, i, part); e != nil {
					return e
				}
			}
			m.Key = part.Key
			m.Digest = part.Digest
			m.Size = part.Size
		}
		manifest = append(manifest, m)
	}
	if e = s.repo.Progress(work, j, len(manifest), 80, "Building download"); e != nil {
		return e
	}
	var asset models.FlightAsset
	if p.Options.Kind == "pdf" {
		m := manifest[0]
		f, _, err := s.verified(work, m.Key, m.Digest)
		if err != nil {
			_ = fail("The generated PDF failed its integrity check.")
			return err
		}
		asset, e = s.files.Put(work, p.Name, f)
		f.Close()
	} else {
		pr, pw := io.Pipe()
		go func() {
			zw := zip.NewWriter(pw)
			var err error
			for i, m := range manifest {
				if work.Err() != nil {
					err = work.Err()
					break
				}
				var out io.Writer
				out, err = zw.Create(m.Name)
				if err != nil {
					break
				}
				if m.Missing {
					_, err = fmt.Fprintf(out, "Photo unavailable for %s. The assigned source file could not be read when this request was captured.\n", m.Label)
				} else {
					var f ActivityAsset
					f, _, err = s.verified(work, m.Key, m.Digest)
					if err == nil {
						_, err = io.Copy(out, f)
						f.Close()
					}
				}
				if err != nil {
					break
				}
				err = s.repo.Progress(work, j, len(manifest), 80+(i+1)*19/len(manifest), "Adding "+m.Label)
				if err != nil {
					break
				}
			}
			ce := zw.Close()
			if err == nil {
				err = ce
			}
			pw.CloseWithError(err)
		}()
		asset, e = s.files.Put(work, p.Name, pr)
		pr.CloseWithError(e)
	}
	if e != nil {
		_ = fail("The download could not be completed. Retry the captured request.")
		return e
	}
	if e = s.repo.Alive(work, j); e != nil {
		_ = fail("Download processing was interrupted or authorization changed.")
		return e
	}
	// Output manifests contain logical paths and hashes, never private storage references.
	for i := range manifest {
		manifest[i].Key = ""
	}
	return s.repo.Finish(work, j, asset, manifest, warnings, "")
}
