package services

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"gohst/app/models"
	"io"
	"path"
	"strings"
	"unicode/utf8"
)

type DocumentRepository interface {
	CreateBatch(context.Context, models.StaffProfile, int64, int64, string, []models.DocumentChange) ([]models.CampaignDocument, error)
	Access(context.Context, models.StaffProfile, int64, int64, bool) (bool, error)
	List(context.Context, models.StaffProfile, int64, int64, models.DocumentFilter) (models.CampaignDocuments, error)
	Detail(context.Context, models.StaffProfile, int64, int64, int64, int) (models.CampaignDocuments, error)
	Change(context.Context, models.StaffProfile, int64, int64, int64, string, models.DocumentChange) (models.CampaignDocument, error)
	File(context.Context, models.StaffProfile, int64, int64, int64, int64) (models.FlightAsset, error)
	Included(context.Context, models.StaffProfile, int64) ([]models.CampaignDocument, error)
}
type DocumentFiles interface {
	Put(context.Context, string, io.Reader) (models.FlightAsset, error)
	Open(context.Context, string) (ActivityAsset, ActivityAssetInfo, error)
}
type DocumentService struct {
	repository DocumentRepository
	files      DocumentFiles
}

func NewDocumentService(r DocumentRepository, f DocumentFiles) *DocumentService {
	return &DocumentService{r, f}
}
func documentActor(a models.StaffProfile, company int64) bool {
	return company == 0 && canBrowse(a) || company > 0 && a.Role == "vendor"
}
func (s *DocumentService) List(ctx context.Context, a models.StaffProfile, campaign, company int64, f models.DocumentFilter) (models.CampaignDocuments, error) {
	if !documentActor(a, company) {
		return models.CampaignDocuments{}, ErrForbidden
	}
	if campaign <= 0 || company < 0 {
		return models.CampaignDocuments{}, ErrNotFound
	}
	var e error
	f.Query, f.Page, f.PageSize, e = normalizeCampaignPage(f.Query, f.Page, f.PageSize)
	if e != nil || strings.ContainsRune(f.Query, 0) {
		return models.CampaignDocuments{}, ErrInvalidFilter
	}
	if f.State == "" {
		f.State = "current"
	}
	if f.Sort == "" {
		f.Sort = "newest"
	}
	if f.Scope == "" {
		f.Scope = "all"
	}
	if !oneOf(f.State, "current", "deleted", "all") || !oneOf(f.Sort, "newest", "oldest", "title", "filename", "company", "type", "included", "size", "author", "position") || !oneOf(f.Scope, "all", "campaign", "vendor") || !oneOf(f.Included, "", "yes", "no") || f.TypeID < 0 || f.CompanyID < 0 {
		return models.CampaignDocuments{}, ErrInvalidFilter
	}
	if company > 0 {
		f.State = "current"
		f.CompanyID = 0
		f.Included = ""
		f.TypeID = 0
	}
	d, e := s.repository.List(ctx, a, campaign, company, f)
	if e == nil {
		for i := range d.Items {
			s.availability(ctx, &d.Items[i])
			if company > 0 {
				scrubDocument(&d.Items[i])
			}
		}
	}
	return d, notFound(e)
}
func oneOf(s string, values ...string) bool {
	for _, v := range values {
		if s == v {
			return true
		}
	}
	return false
}
func (s *DocumentService) availability(ctx context.Context, d *models.CampaignDocument) {
	if s.files == nil {
		return
	}
	f, info, e := s.files.Open(ctx, d.File.StorageKey)
	if e == nil {
		d.Available = info.Size > 0
		f.Close()
	}
}
func scrubDocument(d *models.CampaignDocument) {
	d.Values = map[string]string{"title": d.Name(), "datetime": d.Value("datetime")}
	d.Author = ""
	d.Contact = ""
	d.Shared = false
	d.HasCampaignLink = false
	d.CampaignLinkDeleted = false
	d.LegacyID = nil
	d.Data = nil
}
func (s *DocumentService) Detail(ctx context.Context, a models.StaffProfile, campaign, company, id int64, page int) (models.CampaignDocuments, error) {
	if !documentActor(a, company) {
		return models.CampaignDocuments{}, ErrForbidden
	}
	if id <= 0 || campaign <= 0 || page < 1 || page > 1000000 {
		return models.CampaignDocuments{}, ErrNotFound
	}
	d, e := s.repository.Detail(ctx, a, campaign, company, id, page)
	if e == nil {
		s.availability(ctx, &d.Detail)
		if company > 0 {
			scrubDocument(&d.Detail)
			d.Versions = nil
			d.Links = nil
			d.History = models.AuditHistory{}
		}
	}
	return d, notFound(e)
}
func (s *DocumentService) Change(ctx context.Context, a models.StaffProfile, campaign, company, id int64, action string, c models.DocumentChange, name string, body io.Reader) (models.CampaignDocument, error) {
	var d models.CampaignDocument
	if !documentActor(a, company) {
		return d, ErrForbidden
	}
	if campaign <= 0 || company < 0 || id < 0 {
		return d, ErrNotFound
	}
	if !oneOf(action, "create", "update", "remove", "restore", "attach-contract", "link-campaign") {
		return d, ErrInvalidFilter
	}
	if company > 0 && action != "create" {
		return d, ErrForbidden
	}
	if !noteRequestKey.MatchString(c.RequestKey) {
		return d, &ValidationError{Fields: map[string]string{"_form": "Reload this form before saving."}}
	}
	if action == "create" && id != 0 || action != "create" && (id <= 0 || c.Revision <= 0) {
		return d, ErrConflict
	}
	if action == "create" || action == "update" {
		problems := map[string]string{}
		c.Title = strings.TrimSpace(c.Title)
		if !utf8.ValidString(c.Title) || strings.ContainsRune(c.Title, 0) || utf8.RuneCountInString(c.Title) > 128 {
			problems["title"] = "Use up to 128 characters."
		}
		if c.TypeID < 0 || c.CompanyID < 0 || c.Position < 0 || c.Position > 2147483647 {
			problems["_form"] = "Choose valid document settings."
		}
		if action == "create" && body == nil {
			problems["document"] = "Select a file."
		}
		if len(problems) > 0 {
			return d, &ValidationError{Fields: problems}
		}
		if company > 0 {
			c.TypeID = 0
			c.CompanyID = company
			c.Include = false
			c.Position = 0
			c.SharedConsent = false
		}
	}
	if _, e := s.repository.Access(ctx, a, campaign, company, true); e != nil {
		return d, notFound(e)
	}
	if body != nil {
		if action != "create" && action != "update" {
			return d, ErrInvalidFilter
		}
		if s.files == nil {
			return d, ErrNotFound
		}
		file, e := s.files.Put(ctx, name, body)
		if e != nil {
			return d, &ValidationError{Fields: map[string]string{"document": e.Error()}}
		}
		c.File = &file
	}
	if action == "attach-contract" {
		if s.files == nil {
			return d, ErrNotFound
		}
		asset, e := s.repository.File(ctx, a, campaign, company, id, 0)
		if e != nil {
			return d, notFound(e)
		}
		f, info, e := s.files.Open(ctx, asset.StorageKey)
		if e != nil {
			return d, &ValidationError{Fields: map[string]string{"_form": "The original file is unavailable. Upload a replacement before adding it to a contract."}}
		}
		defer f.Close()
		if !oneOf(info.MIME, "application/pdf", "image/png", "image/jpeg", "image/gif", "image/webp", "image/tiff") {
			return d, &ValidationError{Fields: map[string]string{"_form": "Contract bundles accept PDF or image documents."}}
		}
		if info.Size > 16<<20 {
			return d, &ValidationError{Fields: map[string]string{"_form": "Contract attachments must be at most 16 MB."}}
		}
		captured, e := s.files.Put(ctx, asset.Name, f)
		if e != nil {
			return d, e
		}
		c.File = &captured
	}
	d, e := s.repository.Change(ctx, a, campaign, company, id, action, c)
	if company > 0 && e == nil {
		scrubDocument(&d)
	}
	return d, notFound(e)
}
func (s *DocumentService) File(ctx context.Context, a models.StaffProfile, campaign, company, id, version int64) (models.FlightAsset, ActivityAsset, ActivityAssetInfo, error) {
	var v models.FlightAsset
	var info ActivityAssetInfo
	if !documentActor(a, company) {
		return v, nil, info, ErrForbidden
	}
	if campaign <= 0 || id <= 0 || version < 0 {
		return v, nil, info, ErrNotFound
	}
	v, e := s.repository.File(ctx, a, campaign, company, id, version)
	if e != nil {
		return v, nil, info, notFound(e)
	}
	if s.files == nil {
		return v, nil, info, ErrNotFound
	}
	f, info, e := s.files.Open(ctx, v.StorageKey)
	if e != nil || info.Size <= 0 {
		if f != nil {
			f.Close()
		}
		return v, nil, info, fmt.Errorf("%w: document file unavailable", ErrNotFound)
	}
	return v, f, info, nil
}
func (s *DocumentService) Included(ctx context.Context, a models.StaffProfile, campaign int64) ([]models.CampaignDocument, error) {
	if !canBrowse(a) {
		return nil, ErrForbidden
	}
	d, e := s.repository.Included(ctx, a, campaign)
	for i := range d {
		s.availability(ctx, &d[i])
	}
	return d, notFound(e)
}
func (s *DocumentService) Package(ctx context.Context, a models.StaffProfile, campaign int64) ([]byte, error) {
	docs, e := s.Included(ctx, a, campaign)
	if e != nil {
		return nil, e
	}
	if len(docs) > 500 {
		return nil, &ValidationError{Fields: map[string]string{"_form": "Download at most 500 included documents in one package."}}
	}
	var output bytes.Buffer
	z := zip.NewWriter(&output)
	var total int64
	entries := []map[string]any{}
	for i, d := range docs {
		if !d.Available {
			return nil, &ValidationError{Fields: map[string]string{"_form": fmt.Sprintf("%s is unavailable. Supply the missing file before downloading this package.", d.Name())}}
		}
		_, f, info, e := s.File(ctx, a, campaign, 0, d.ID, d.File.ID)
		if e != nil {
			return nil, e
		}
		if info.Size > 128<<20-total {
			f.Close()
			return nil, &ValidationError{Fields: map[string]string{"_form": "The package exceeds 128 MB. Download the files individually."}}
		}
		archiveName := fmt.Sprintf("%03d-%s", i+1, path.Base(strings.ReplaceAll(d.File.Name, "\\", "/")))
		digest := sha256.New()
		w, e := z.Create(archiveName)
		if e == nil {
			var n int64
			n, e = io.Copy(io.MultiWriter(w, digest), io.LimitReader(f, info.Size+1))
			total += n
			if e == nil && n != info.Size {
				e = fmt.Errorf("document changed during download")
			}
		}
		f.Close()
		if e != nil {
			return nil, e
		}
		entries = append(entries, map[string]any{"title": d.Name(), "file": archiveName, "original_filename": d.File.Name, "size": info.Size, "sha256": hex.EncodeToString(digest.Sum(nil))})
	}
	// A package may be forwarded to the client: source paths, ownership,
	// staff/contact IDs and internal record metadata are never included.
	manifest, e := json.MarshalIndent(entries, "", "  ")
	if e != nil {
		return nil, e
	}
	w, e := z.Create("manifest.json")
	if e != nil {
		return nil, e
	}
	if _, e = w.Write(manifest); e != nil {
		return nil, e
	}
	if e = z.Close(); e != nil {
		return nil, e
	}
	return output.Bytes(), nil
}

// Stage every file first, then commit every document/link/audit together. A
// failed file or field never leaves a partly published upload batch.
type DocumentUpload struct {
	Name, Title string
	Body        io.Reader
}

func (s *DocumentService) UploadBatch(ctx context.Context, a models.StaffProfile, campaign, company int64, c models.DocumentChange, uploads []DocumentUpload) ([]models.CampaignDocument, error) {
	if !documentActor(a, company) {
		return nil, ErrForbidden
	}
	if campaign <= 0 || company < 0 {
		return nil, ErrNotFound
	}
	if len(uploads) < 2 || len(uploads) > 20 || !noteRequestKey.MatchString(c.RequestKey) || len(c.RequestKey) > 90 {
		return nil, ErrInvalidFilter
	}
	if c.TypeID < 0 || c.CompanyID < 0 || c.Position < 0 || c.Position > 2147483627 {
		return nil, ErrInvalidFilter
	}
	if _, e := s.repository.Access(ctx, a, campaign, company, true); e != nil {
		return nil, notFound(e)
	}
	if company > 0 {
		c.TypeID = 0
		c.CompanyID = company
		c.Include = false
		c.Position = 0
		c.SharedConsent = false
	}
	if s.files == nil {
		return nil, ErrNotFound
	}
	changes := []models.DocumentChange{}
	var total int64
	for i, u := range uploads {
		change := c
		change.Title = strings.TrimSpace(u.Title)
		if change.Title == "" {
			change.Title = u.Name
		}
		if !utf8.ValidString(change.Title) || strings.ContainsRune(change.Title, 0) || utf8.RuneCountInString(change.Title) > 128 {
			return nil, &ValidationError{Fields: map[string]string{"document": "Each file title must fit within 128 characters."}}
		}
		change.RequestKey = c.RequestKey + fmt.Sprintf("-%d", i)
		change.Position = c.Position + int64(i)
		f, e := s.files.Put(ctx, u.Name, u.Body)
		if e != nil {
			return nil, &ValidationError{Fields: map[string]string{"document": e.Error()}}
		}
		total += f.Size
		if total > 32<<20 {
			return nil, &ValidationError{Fields: map[string]string{"document": "Keep one upload batch within 32 MB."}}
		}
		change.File = &f
		changes = append(changes, change)
	}
	out, e := s.repository.CreateBatch(ctx, a, campaign, company, c.RequestKey, changes)
	if company > 0 && e == nil {
		for i := range out {
			scrubDocument(&out[i])
		}
	}
	return out, notFound(e)
}
