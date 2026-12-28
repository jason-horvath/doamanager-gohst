package services

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"gohst/app/imagerepair"
	"gohst/app/models"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"strings"
)

type ImageRepairRepository interface {
	ImagePreviewRepository
	Page(context.Context, models.StaffProfile, int64, models.ImageRepairQuery, int) (models.ImageRepairPage, error)
	Save(context.Context, models.StaffProfile, int64, int64, models.ImageRepairCommand) (models.ImageRepairResult, error)
	Source(context.Context, models.StaffProfile, int64, int64, string, int64) (string, error)
}
type ImageRepairService struct {
	repository ImageRepairRepository
	files      FlightFiles
	processor  ImageProcessor
}

func NewImageRepairService(r ImageRepairRepository, f FlightFiles) *ImageRepairService {
	return &ImageRepairService{repository: r, files: f}
}
func (s *ImageRepairService) Page(ctx context.Context, a models.StaffProfile, c int64, q models.ImageRepairQuery, history int) (models.ImageRepairPage, error) {
	if !canBrowse(a) {
		return models.ImageRepairPage{}, ErrForbidden
	}
	if c <= 0 {
		return models.ImageRepairPage{}, ErrNotFound
	}
	if q.Scope == "" {
		q.Scope = "images"
	}
	if q.Page == 0 {
		q.Page = 1
	}
	if history == 0 {
		history = 1
	}
	if !oneOf(q.Scope, "images", "data", "all", "files") || len(q.Query) > 200 || strings.ContainsRune(q.Query, 0) || q.Page < 1 || q.Page > 100000 || history < 1 || history > 100000 {
		return models.ImageRepairPage{}, ErrInvalidFilter
	}
	d, e := s.repository.Page(ctx, a, c, q, history)
	d.Capabilities = map[string]bool{}
	if s.processor != nil {
		d.Capabilities = s.processor.Capabilities()
	}
	if e != nil {
		return d, notFound(e)
	}
	if q.Scope == "files" {
		if len(d.AllItems) > 2000 {
			return d, rfpProblem("File-availability review is limited to 2,000 selected units per campaign.")
		}
		d.Items = []models.ImageRepairItem{}
		d.QueueIDs = []int64{}
		d.Total = 0
		for _, item := range d.AllItems {
			s.available(ctx, &item)
			if !item.MissingImage && !item.UnavailableImage {
				continue
			}
			d.QueueIDs = append(d.QueueIDs, item.ID)
			d.Total++
			if d.Total > int64((q.Page-1)*25) && len(d.Items) < 25 {
				d.Items = append(d.Items, item)
			}
		}
		if len(d.QueueIDs) > 0 {
			d.PreviousID = d.QueueIDs[len(d.QueueIDs)-1]
			d.NextID = d.QueueIDs[0]
			for index, id := range d.QueueIDs {
				if id == q.UnitID {
					d.PreviousID = d.QueueIDs[(index+len(d.QueueIDs)-1)%len(d.QueueIDs)]
					d.NextID = d.QueueIDs[(index+1)%len(d.QueueIDs)]
				}
			}
		}
	}
	for idx := range d.Items {
		s.available(ctx, &d.Items[idx])
	}
	if d.Current != nil {
		s.available(ctx, d.Current)
	}
	return d, nil
}
func (s *ImageRepairService) available(ctx context.Context, i *models.ImageRepairItem) {
	hasCurrent := false
	for _, src := range i.Sources {
		if src.Type == "current" {
			hasCurrent = true
		}
	}
	if !i.MissingImage && !hasCurrent {
		i.UnavailableImage = true
	}
	for j := range i.Sources {
		v := &i.Sources[j]
		f, info, e := s.files.Open(ctx, v.Key)
		if e == nil {
			v.Available = info.Size > 0 && info.Size <= 16<<20 && strings.HasPrefix(info.MIME, "image/")
			f.Close()
		}
		if v.Type == "current" && !v.Available {
			i.UnavailableImage = true
		}
	}
}
func (s *ImageRepairService) Source(ctx context.Context, a models.StaffProfile, c, u int64, kind string, version int64) (ActivityAsset, ActivityAssetInfo, error) {
	if !canBrowse(a) {
		return nil, ActivityAssetInfo{}, ErrForbidden
	}
	key, e := s.repository.Source(ctx, a, c, u, kind, version)
	if e != nil {
		return nil, ActivityAssetInfo{}, notFound(e)
	}
	return s.openChecked(ctx, key)
}
func (s *ImageRepairService) openChecked(ctx context.Context, key string) (ActivityAsset, ActivityAssetInfo, error) {
	f, info, e := s.files.Open(ctx, key)
	if e != nil {
		return nil, info, e
	}
	if strings.HasPrefix(key, "native/") {
		defer f.Close()
		raw, err := io.ReadAll(io.LimitReader(f, (16<<20)+1))
		sum := sha256.Sum256(raw)
		if err != nil || len(raw) > 16<<20 || hex.EncodeToString(sum[:]) != strings.TrimPrefix(key, "native/") {
			return nil, info, ErrNotFound
		}
		return &repairFile{bytes.NewReader(raw)}, info, nil
	}
	return f, info, nil
}
func imageBytes(reader io.Reader) ([]byte, error) {
	raw, e := io.ReadAll(io.LimitReader(reader, (16<<20)+1))
	if e != nil {
		return nil, e
	}
	if len(raw) == 0 || len(raw) > 16<<20 {
		return nil, errors.New("Upload a nonempty JPEG or PNG up to 16 MB.")
	}
	cfg, format, e := image.DecodeConfig(bytes.NewReader(raw))
	if e != nil || !oneOf(format, "jpeg", "png") {
		return nil, errors.New("Use a valid JPEG or PNG photograph.")
	}
	if e = imagerepair.CheckImageSize(cfg.Width, cfg.Height); e != nil {
		return nil, e
	}
	if _, _, e = image.Decode(bytes.NewReader(raw)); e != nil {
		return nil, errors.New("The image is damaged or incomplete.")
	}
	return raw, nil
}
func (s *ImageRepairService) Save(ctx context.Context, a models.StaffProfile, c, u int64, cmd models.ImageRepairCommand, name string, reader io.Reader, originalReader ...io.Reader) (models.ImageRepairResult, error) {
	var result models.ImageRepairResult
	if !canBrowse(a) {
		return result, ErrForbidden
	}
	if c <= 0 || u <= 0 {
		return result, ErrNotFound
	}
	if !oneOf(cmd.Action, "save", "review", "specs", "restore") || !noteRequestKey.MatchString(cmd.RequestKey) || cmd.Revision < 0 {
		return result, ErrInvalidFilter
	}
	if p := imagerepair.Validate(cmd); len(p) > 0 {
		return result, &ValidationError{Fields: p}
	}
	if !oneOf(cmd.Source, "", "current", "vendor", "upload", "streetview", "version") {
		return result, ErrInvalidFilter
	}
	if cmd.Action != "specs" && len(cmd.Fields) > 0 {
		return result, ErrInvalidFilter
	}
	// Authorize before any file materialization; transactional receipts precede revision checks.
	d, e := s.Page(ctx, a, c, models.ImageRepairQuery{UnitID: u, Scope: "all"}, 1)
	if e != nil {
		return result, e
	}
	if d.Current == nil {
		return result, ErrNotFound
	}

	if cmd.Action == "restore" {
		f, _, err := s.Source(ctx, a, c, u, "version", cmd.VersionID)
		if err != nil {
			return result, rfpProblem("The retained version file is unavailable or failed its checksum check.")
		}
		f.Close()
	}
	if cmd.Action == "save" {
		if reader == nil {
			return result, rfpProblem("Choose an image or prepare an editor preview before saving.")
		}
		raw, err := imageBytes(reader)
		if err != nil {
			return result, rfpProblem(err.Error())
		}
		cmd.Asset, err = s.files.Put(ctx, name, bytes.NewReader(raw))
		if err != nil {
			return result, err
		}
		if cmd.PreviewID > 0 {
			preview, err := s.Preview(ctx, a, c, u, cmd.PreviewID)
			if err != nil || preview.State != "ready" || preview.Revision != cmd.Revision {
				return result, ErrConflict
			}
			cmd.Suggestions = preview.Result
		}
		if len(originalReader) > 0 && originalReader[0] != nil {
			raw, err := io.ReadAll(io.LimitReader(originalReader[0], (16<<20)+1))
			if err != nil || len(raw) == 0 || len(raw) > 16<<20 || !oneOf(http.DetectContentType(raw), "image/jpeg", "image/png", "image/webp", "image/gif") {
				return result, rfpProblem("The starting photograph could not be retained. Upload or reload its source image.")
			}
			original, err := s.files.Put(ctx, "starting-photograph", bytes.NewReader(raw))
			if err != nil {
				return result, err
			}
			cmd.InputOriginal = &original
			if cmd.Source == "current" || cmd.Source == "vendor" {
				cmd.SourceStale = true
				for _, src := range d.Current.Sources {
					if src.Type == cmd.Source {
						f, _, err := s.openChecked(ctx, src.Key)
						if err != nil {
							continue
						}
						sum := sha256.New()
						_, err = io.Copy(sum, io.LimitReader(f, (16<<20)+1))
						f.Close()
						if err == nil && hex.EncodeToString(sum.Sum(nil)) == original.Digest {
							cmd.SourceStale = false
						}
					}
				}
			}
		}
		for _, src := range d.Current.Sources {
			if src.Type == "current" && src.Available {
				f, _, err := s.openChecked(ctx, src.Key)
				if err != nil {
					return result, err
				}
				old, err := io.ReadAll(io.LimitReader(f, (16<<20)+1))
				f.Close()
				if err != nil || len(old) > 16<<20 || !strings.HasPrefix(http.DetectContentType(old), "image/") {
					return result, rfpProblem("The existing image cannot be retained. Restore its original file before replacing it.")
				}
				copy, err := s.files.Put(ctx, "retained-original", bytes.NewReader(old))
				if err != nil {
					return result, err
				}
				cmd.Original = &copy
			}
		}
	}
	for _, src := range d.Current.Sources {
		if src.Type == cmd.Source {
			cmd.SourceKey = src.Key
		}
	}
	if cmd.Source == "upload" {
		cmd.SourceKey = cmd.Asset.StorageKey
	}

	result, e = s.repository.Save(ctx, a, c, u, cmd)
	return result, notFound(e)
}

type repairFile struct{ *bytes.Reader }

func (f *repairFile) Close() error { return nil }

func (s *ImageRepairService) Report(ctx context.Context, a models.StaffProfile, c int64) ([]models.ImageRepairItem, error) {
	if !canBrowse(a) {
		return nil, ErrForbidden
	}
	d, e := s.repository.Page(ctx, a, c, models.ImageRepairQuery{Scope: "data", Page: 1, Export: true}, 1)
	return d.AllItems, notFound(e)
}
