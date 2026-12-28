package services

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"gohst/app/maildelivery"
	"gohst/app/mailoperations"
	"gohst/app/models"
	"io"
	"log/slog"
	"strconv"
	"strings"
	"time"
)

type ArchiveAssetsRepository interface {
	Page(context.Context, models.StaffProfile) (mailoperations.AssetPage, error)
	Command(context.Context, models.StaffProfile, mailoperations.AssetCommand, string) (mailoperations.Result, error)
	Claim(context.Context) (mailoperations.AssetJob, error)
	Next(context.Context, mailoperations.AssetJob) (mailoperations.AssetTarget, error)
	Record(context.Context, mailoperations.AssetJob, mailoperations.AssetTarget, *models.FlightAsset, string, string) error
	Pause(context.Context, mailoperations.AssetJob, string) error
	Release(context.Context, mailoperations.AssetJob) error
	Target(context.Context, models.StaffProfile, int64, int64, int64, ...int64) (mailoperations.AssetTarget, error)
	Upload(context.Context, models.StaffProfile, mailoperations.AssetTarget, models.FlightAsset, string, string) (int64, error)
}
type ArchiveCopier interface {
	CheckRoot(string) error
	Copy(context.Context, string, mailoperations.AssetTarget) (models.FlightAsset, string, string, error)
}
type ArchiveAssetsService struct {
	repo     ArchiveAssetsRepository
	settings *IntegrationSettingsService
	files    DocumentFiles
	copier   ArchiveCopier
}

func NewArchiveAssetsService(r ArchiveAssetsRepository, s *IntegrationSettingsService, f DocumentFiles, c ArchiveCopier) *ArchiveAssetsService {
	return &ArchiveAssetsService{r, s, f, c}
}
func (s *ArchiveAssetsService) Page(ctx context.Context, a models.StaffProfile) (mailoperations.AssetPage, error) {
	if a.Role != "admin" {
		return mailoperations.AssetPage{}, ErrForbidden
	}
	return s.repo.Page(ctx, a)
}
func (s *ArchiveAssetsService) config(ctx context.Context) (string, int, string, error) {
	v, _, e := s.settings.Snapshot(ctx, []string{"mail_archive_source_root", "mail_archive_batch_size"})
	if e != nil {
		return "", 0, "", e
	}
	batch, _ := strconv.Atoi(v["mail_archive_batch_size"])
	if batch < 1 || batch > 25 {
		batch = 5
	}
	root := v["mail_archive_source_root"]
	return root, batch, s.settings.Signature([]string{"archive-source-root-v1", root}), nil
}
func (s *ArchiveAssetsService) Command(ctx context.Context, a models.StaffProfile, c mailoperations.AssetCommand) (mailoperations.Result, error) {
	if a.Role != "admin" {
		return mailoperations.Result{}, ErrForbidden
	}
	if !noteRequestKey.MatchString(c.RequestKey) || !maildelivery.Text(c.Reason, 1000) || strings.TrimSpace(c.Reason) == "" || !c.Acknowledged || !oneOf(c.Action, "start", "resume", "cancel") {
		return mailoperations.Result{}, rfpProblem("Provide a transfer action, reason and acknowledgment.")
	}
	if c.Action != "start" && (c.ID < 1 || c.Revision < 1) {
		return mailoperations.Result{}, ErrInvalidFilter
	}
	root, _, signature, e := s.config(ctx)
	if e != nil {
		return mailoperations.Result{}, e
	}
	if c.Action != "cancel" {
		if signature == "" || root == "" || s.copier.CheckRoot(root) != nil {
			return mailoperations.Result{}, rfpProblem("Save an accessible historical attachment source folder in the admin email settings first.")
		}
	}
	return s.repo.Command(ctx, a, c, signature)
}
func (s *ArchiveAssetsService) Upload(ctx context.Context, a models.StaffProfile, campaign, mail, doc, version int64, key, reason string, ack bool, name string, reader io.Reader) (int64, error) {
	if a.Role != "admin" {
		return 0, ErrForbidden
	}
	if !noteRequestKey.MatchString(key) || !maildelivery.Text(reason, 1000) || strings.TrimSpace(reason) == "" || !ack {
		return 0, rfpProblem("Provide an upload reason and acknowledge that this is a retained approved copy.")
	}
	target, e := s.repo.Target(ctx, a, campaign, mail, doc)
	if e != nil {
		return 0, e
	}
	target.Version = version
	file, e := s.files.Put(ctx, name, reader)
	if e != nil {
		return 0, e
	}
	return s.repo.Upload(ctx, a, target, file, key, reason)
}
func (s *ArchiveAssetsService) Download(ctx context.Context, a models.StaffProfile, campaign, mail, doc int64) (ActivityAsset, ActivityAssetInfo, error) {
	return s.DownloadVersion(ctx, a, campaign, mail, doc, 0)
}
func (s *ArchiveAssetsService) DownloadVersion(ctx context.Context, a models.StaffProfile, campaign, mail, doc, version int64) (ActivityAsset, ActivityAssetInfo, error) {
	if version < 0 {
		return nil, ActivityAssetInfo{}, ErrInvalidFilter
	}
	if !canBrowse(a) {
		return nil, ActivityAssetInfo{}, ErrForbidden
	}
	target, e := s.repo.Target(ctx, a, campaign, mail, doc, version)
	if e != nil {
		return nil, ActivityAssetInfo{}, e
	}
	if target.File == nil {
		return nil, ActivityAssetInfo{}, ErrNotFound
	}
	f, info, e := s.files.Open(ctx, target.File.StorageKey)
	if e != nil {
		return nil, info, ErrNotFound
	}
	if info.Size != target.File.Size {
		f.Close()
		return nil, info, errors.New("Retained file size differs from its verified catalog")
	}
	h := sha256.New()
	if _, e = io.Copy(h, f); e != nil {
		f.Close()
		return nil, info, e
	}
	if hex.EncodeToString(h.Sum(nil)) != target.File.Digest {
		f.Close()
		return nil, info, errors.New("Retained file checksum differs from verified evidence")
	}
	if _, e = f.Seek(0, io.SeekStart); e != nil {
		f.Close()
		return nil, info, e
	}
	info.Name = target.File.Name
	info.MIME = target.File.MIME
	return f, info, nil
}
func (s *ArchiveAssetsService) ProcessOne(ctx context.Context) error {
	job, e := s.repo.Claim(ctx)
	if e != nil || job.ID == 0 {
		return e
	}
	root, batch, signature, e := s.config(ctx)
	if e != nil || signature != job.Signature || root == "" || s.copier.CheckRoot(root) != nil {
		return s.repo.Pause(ctx, job, "Source configuration changed or is unavailable; review before resuming.")
	}
	for i := 0; i < batch; i++ {
		target, e := s.repo.Next(ctx, job)
		if e != nil {
			return e
		}
		if target.ID == 0 {
			return nil
		}
		if target.File != nil {
			f, info, err := s.files.Open(ctx, target.File.StorageKey)
			if err == nil {
				hash := sha256.New()
				_, readErr := io.Copy(hash, f)
				f.Close()
				if readErr == nil && info.Size == target.File.Size && hex.EncodeToString(hash.Sum(nil)) == target.File.Digest {
					if e = s.repo.Record(ctx, job, target, nil, "skipped", "A retained verified file already exists."); e != nil {
						return e
					}
					job.LastID = target.ID
					continue
				}
			}
		}
		file, state, detail, copyError := s.copier.Copy(ctx, root, target)
		if copyError != nil {
			state = "error"
			detail = "File copy failed; the original source was not changed."
		}
		var captured *models.FlightAsset
		if state == "copied" {
			captured = &file
		}
		if e = s.repo.Record(ctx, job, target, captured, state, detail); e != nil {
			return e
		}
		job.LastID = target.ID
	}
	return s.repo.Release(ctx, job)
}
func (s *ArchiveAssetsService) Run(ctx context.Context) {
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			if e := s.ProcessOne(ctx); e != nil {
				slog.Warn("Archive file transfer requires review", "error", e)
			}
		}
	}
}
