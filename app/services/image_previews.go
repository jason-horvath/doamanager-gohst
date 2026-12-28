package services

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"gohst/app/imagerepair"
	"gohst/app/models"
	"image"
	"image/png"
	"io"
	"math"
	"strconv"
	"time"
)

type ImageProcessor interface {
	Capabilities() map[string]bool
	Process(context.Context, string, []byte, json.RawMessage) (models.ImageProcessResult, error)
}
type ImagePreviewRepository interface {
	EnqueuePreview(context.Context, models.StaffProfile, int64, int64, models.ImagePreview) (models.ImagePreview, error)
	Preview(context.Context, models.StaffProfile, int64, int64, int64) (models.ImagePreview, error)
	CancelPreview(context.Context, models.StaffProfile, int64, int64, int64) error
	ClaimPreview(context.Context) (models.ImagePreview, error)
	FinishPreview(context.Context, models.ImagePreview, json.RawMessage, string, string) error
}

func (s *ImageRepairService) WithProcessor(p ImageProcessor) *ImageRepairService {
	s.processor = p
	return s
}
func (s *ImageRepairService) CreatePreview(ctx context.Context, a models.StaffProfile, c, u int64, p models.ImagePreview, reader io.Reader) (models.ImagePreview, error) {
	if !canBrowse(a) {
		return p, ErrForbidden
	}
	if !noteRequestKey.MatchString(p.RequestKey) || p.Revision < 0 {
		return p, ErrInvalidFilter
	}
	if s.processor == nil || !s.processor.Capabilities()[p.Action] {
		return p, rfpProblem("This image tool is not configured. Manual editing and uploads are available.")
	}
	if len(p.Options) > 256<<10 || !json.Valid(p.Options) {
		return p, ErrInvalidFilter
	}
	d, e := s.Page(ctx, a, c, models.ImageRepairQuery{UnitID: u, Scope: "all"}, 1)
	if e != nil {
		return p, e
	}
	if p.Action == "streetview" {
		var options struct {
			Heading  float64 `json:"heading"`
			Pitch    float64 `json:"pitch"`
			FOV      float64 `json:"fov"`
			Approach string  `json:"approach"`
		}
		if json.Unmarshal(p.Options, &options) != nil || options.Heading < 0 || options.Heading >= 360 || options.Pitch < -90 || options.Pitch > 90 || options.FOV < 10 || options.FOV > 120 || !oneOf(options.Approach, "near", "medium", "far") {
			return p, rfpProblem("Choose a valid Street View heading, pitch, field of view and approach.")
		}
		lat, _ := strconv.ParseFloat(d.Current.Value("latitude"), 64)
		lon, _ := strconv.ParseFloat(d.Current.Value("longitude"), 64)
		if !ValidCoverageCoordinate(&lat, &lon) || math.Abs(lat) > 85 {
			return p, rfpProblem("Set valid inventory coordinates before requesting Street View.")
		}
		p.Options, _ = json.Marshal(map[string]any{"latitude": lat, "longitude": lon, "heading": options.Heading, "pitch": options.Pitch, "fov": options.FOV, "approach": options.Approach})
		var seed bytes.Buffer
		png.Encode(&seed, image.NewRGBA(image.Rect(0, 0, 1, 1)))
		asset, err := s.files.Put(ctx, "streetview-request.png", bytes.NewReader(seed.Bytes()))
		if err != nil {
			return p, err
		}
		p.InputKey = asset.StorageKey
		p.InputDigest = asset.Digest
		fingerprint, _ := json.Marshal(struct {
			Campaign, Unit, Revision int64
			Action                   string
			Options                  json.RawMessage
		}{c, u, p.Revision, p.Action, p.Options})
		sum := sha256.Sum256(fingerprint)
		p.Fingerprint = hex.EncodeToString(sum[:])
		return s.repository.(ImagePreviewRepository).EnqueuePreview(ctx, a, c, u, p)
	}
	if reader == nil {
		return p, rfpProblem("Load an image preview first.")
	}
	raw, e := imageBytes(reader)
	if e != nil {
		return p, rfpProblem(e.Error())
	}
	cfg, _, _ := image.DecodeConfig(bytes.NewReader(raw))
	p.Options, e = imagerepair.ValidateOptions(p.Options, cfg.Width, cfg.Height)
	if e != nil {
		return p, rfpProblem(e.Error())
	}
	asset, e := s.files.Put(ctx, "image-preview-input.png", bytes.NewReader(raw))
	if e != nil {
		return p, e
	}
	p.InputKey = asset.StorageKey
	p.InputDigest = asset.Digest
	hash, _ := json.Marshal(struct {
		Campaign, Unit, Revision int64
		Action, Digest           string
		Options                  json.RawMessage
	}{c, u, p.Revision, p.Action, p.InputDigest, p.Options})
	sum := sha256.Sum256(hash)
	p.Fingerprint = hex.EncodeToString(sum[:])
	return s.repository.(ImagePreviewRepository).EnqueuePreview(ctx, a, c, u, p)
}
func (s *ImageRepairService) Preview(ctx context.Context, a models.StaffProfile, c, u, id int64) (models.ImagePreview, error) {
	if !canBrowse(a) {
		return models.ImagePreview{}, ErrForbidden
	}
	v, e := s.repository.(ImagePreviewRepository).Preview(ctx, a, c, u, id)
	return v, notFound(e)
}
func (s *ImageRepairService) CancelPreview(ctx context.Context, a models.StaffProfile, c, u, id int64) error {
	if !canBrowse(a) {
		return ErrForbidden
	}
	return notFound(s.repository.(ImagePreviewRepository).CancelPreview(ctx, a, c, u, id))
}
func (s *ImageRepairService) PreviewFile(ctx context.Context, a models.StaffProfile, c, u, id int64) (ActivityAsset, ActivityAssetInfo, error) {
	p, e := s.Preview(ctx, a, c, u, id)
	if e != nil || p.State != "ready" || p.OutputKey == "" {
		return nil, ActivityAssetInfo{}, ErrNotFound
	}
	return s.openChecked(ctx, p.OutputKey)
}
func (s *ImageRepairService) RunPreviews(ctx context.Context) {
	repo, ok := s.repository.(ImagePreviewRepository)
	if !ok {
		return
	}
	timer := time.NewTicker(time.Second)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			p, e := repo.ClaimPreview(ctx)
			if e != nil {
				continue
			}
			s.runPreview(ctx, repo, p)
		}
	}
}
func (s *ImageRepairService) runPreview(ctx context.Context, repo ImagePreviewRepository, p models.ImagePreview) {
	run, cancel := context.WithTimeout(ctx, 150*time.Second)
	defer cancel()
	a := models.StaffProfile{ID: p.ActorID, Role: "admin", AuthVersion: p.AuthVersion}
	message := ""
	key := ""
	metadata := json.RawMessage(`{}`)
	d, e := s.Page(run, a, p.CampaignID, models.ImageRepairQuery{UnitID: p.UnitID, Scope: "all"}, 1)
	if e != nil || d.Current == nil || d.Current.Revision != p.Revision {
		message = "Inventory changed or access expired. Reload the current image and retry."
	} else if s.processor == nil {
		message = "Image processing is not configured."
	} else {
		f, _, err := s.files.Open(run, p.InputKey)
		if err != nil {
			message = "The captured source image is unavailable."
		} else {
			raw, err := io.ReadAll(io.LimitReader(f, (16<<20)+1))
			f.Close()
			sum := sha256.Sum256(raw)
			if err != nil || hex.EncodeToString(sum[:]) != p.InputDigest {
				message = "The captured source image failed its checksum check."
			} else {
				result, err := s.processor.Process(run, p.Action, raw, p.Options)
				if err != nil {
					message = "The image tool could not complete this preview. Your saved image is unchanged. Retry, or use the manual editor."
				} else {
					metadata = result.Metadata
					if len(metadata) == 0 {
						metadata = json.RawMessage(`{}`)
					}
					if len(result.Image) > 0 {
						validated, err := imageBytes(bytes.NewReader(result.Image))
						if err != nil {
							message = "The image tool returned invalid or oversized image data."
						} else {
							asset, err := s.files.Put(run, "image-preview-output.png", bytes.NewReader(validated))
							if err != nil {
								message = "The preview image could not be retained."
							} else {
								key = asset.StorageKey
							}
						}
					}
				}
			}
		}
	}
	// Finishing a cancelled or reclaimed attempt is a no-op; it cannot revive a job.
	finish, cancelFinish := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancelFinish()
	_ = repo.FinishPreview(finish, p, metadata, key, message)
}
