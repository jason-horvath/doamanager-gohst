package services

import (
	"context"
	"gohst/app/models"
	"strings"
	"unicode/utf8"
)

type DocumentLibraryRepository interface {
	Access(context.Context, models.StaffProfile) error
	Page(context.Context, models.StaffProfile, models.LibraryFilter, int64) (models.DocumentLibrary, error)
	Change(context.Context, models.StaffProfile, int64, string, []models.LibraryCommand) ([]int64, error)
	File(context.Context, models.StaffProfile, int64, int64) (models.FlightAsset, error)
	Owners(context.Context, models.StaffProfile, string, string) ([]models.FlightOption, error)
}
type DocumentLibraryService struct {
	repo  DocumentLibraryRepository
	files DocumentFiles
}

func NewDocumentLibraryService(r DocumentLibraryRepository, f DocumentFiles) *DocumentLibraryService {
	return &DocumentLibraryService{r, f}
}
func librarySafe(d *models.CampaignDocument) {
	safe := map[string]string{}
	for _, k := range []string{"title", "documentTypeId", "companyId", "includeInProposal", "documentLocation", "datetime", "originalFileName"} {
		safe[k] = d.Value(k)
	}
	d.Values = safe
	d.Data = nil
}
func (s *DocumentLibraryService) availability(ctx context.Context, d *models.CampaignDocument) {
	if s.files != nil {
		if f, info, e := s.files.Open(ctx, d.File.StorageKey); e == nil {
			d.Available = info.Size > 0
			f.Close()
		}
	}
	librarySafe(d)
}
func (s *DocumentLibraryService) Page(ctx context.Context, a models.StaffProfile, f models.LibraryFilter, id int64) (models.DocumentLibrary, error) {
	if !canBrowse(a) {
		return models.DocumentLibrary{}, ErrForbidden
	}
	if id < 0 || f.OwnerID < 0 || f.TypeID < 0 || f.CompanyID < 0 {
		return models.DocumentLibrary{}, ErrInvalidFilter
	}
	var e error
	f.Query, f.Page, f.PageSize, e = normalizeCampaignPage(f.Query, f.Page, f.PageSize)
	if e != nil || strings.ContainsRune(f.Query, 0) {
		return models.DocumentLibrary{}, ErrInvalidFilter
	}
	if f.State == "" {
		f.State = "current"
	}
	if f.Sort == "" {
		f.Sort = "newest"
	}
	if !oneOf(f.Direction, "", "asc", "desc") || !oneOf(f.Included, "", "yes", "no") {
		return models.DocumentLibrary{}, ErrInvalidFilter
	}
	if !oneOf(f.State, "current", "deleted", "all") || !oneOf(f.Sort, "newest", "oldest", "title", "filename", "size", "type", "company", "author", "included", "position") || !oneOf(f.Owner, "", "company", "campaign", "inventory", "mail", "mass-mail", "vendor", "unlinked") || f.OwnerID > 0 && oneOf(f.Owner, "", "unlinked") {
		return models.DocumentLibrary{}, ErrInvalidFilter
	}
	d, e := s.repo.Page(ctx, a, f, id)
	if e != nil {
		return d, notFound(e)
	}
	for i := range d.Items {
		s.availability(ctx, &d.Items[i])
	}
	if id > 0 {
		s.availability(ctx, &d.Detail)
	}
	return d, nil
}
func (s *DocumentLibraryService) Change(ctx context.Context, a models.StaffProfile, id int64, action string, c models.LibraryCommand, uploads []DocumentUpload) ([]int64, error) {
	if !canBrowse(a) {
		return nil, ErrForbidden
	}
	if !oneOf(action, "create", "update", "delete", "restore", "link", "remove-link", "restore-link") || !noteRequestKey.MatchString(c.RequestKey) || id < 0 {
		return nil, ErrInvalidFilter
	}
	if action == "create" && id != 0 || action != "create" && (id <= 0 || c.Revision <= 0) {
		return nil, ErrConflict
	}
	c.Title = strings.TrimSpace(c.Title)
	c.Reason = strings.TrimSpace(c.Reason)
	if len(c.Reason) > 1000 || !utf8.ValidString(c.Reason) || strings.ContainsRune(c.Reason, 0) || len(c.Reason) < 5 && action != "create" {
		return nil, documentErrorService("reason", "Explain the change using 5–1000 characters.")
	}
	if action == "create" && c.Reason == "" {
		c.Reason = "Uploaded to the document library"
	}
	if c.TypeID < 0 || c.CompanyID < 0 || c.Position < 0 || c.Position > 2147483627 || c.OwnerID < 0 || c.LinkID < 0 {
		return nil, ErrInvalidFilter
	}
	if action == "link" || action == "create" && c.Owner != "" {
		if !oneOf(c.Owner, "company", "campaign", "inventory") || c.OwnerID <= 0 {
			return nil, documentErrorService("owner_id", "Choose an existing company, campaign or inventory owner.")
		}
	}
	if oneOf(action, "remove-link", "restore-link") && c.LinkID <= 0 {
		return nil, ErrInvalidFilter
	}
	if action == "create" && (len(uploads) == 0 || len(uploads) > 20) || action == "update" && len(uploads) > 1 || !oneOf(action, "create", "update") && len(uploads) > 0 {
		return nil, ErrInvalidFilter
	}
	if oneOf(action, "create", "update") && (!utf8.ValidString(c.Title) || strings.ContainsRune(c.Title, 0) || utf8.RuneCountInString(c.Title) > 128) {
		return nil, documentErrorService("title", "Use up to 128 characters.")
	}
	if e := s.repo.Access(ctx, a); e != nil {
		return nil, e
	}
	changes := []models.LibraryCommand{}
	var total int64
	for _, u := range uploads {
		next := c
		if action == "create" {
			next.Title = strings.TrimSpace(u.Title)
			if next.Title == "" {
				next.Title = c.Title
			}
			if next.Title == "" {
				next.Title = u.Name
			}
			if !utf8.ValidString(next.Title) || strings.ContainsRune(next.Title, 0) || utf8.RuneCountInString(next.Title) > 128 {
				return nil, documentErrorService("title", "Each file title must fit within 128 characters.")
			}
		}
		if s.files == nil || u.Body == nil {
			return nil, ErrNotFound
		}
		file, e := s.files.Put(ctx, u.Name, u.Body)
		if e != nil {
			return nil, documentErrorService("document", e.Error())
		}
		total += file.Size
		if total > 32<<20 {
			return nil, documentErrorService("document", "Keep one upload within 32 MB.")
		}
		next.File = &file
		changes = append(changes, next)
	}
	if len(changes) == 0 {
		changes = append(changes, c)
	}
	out, e := s.repo.Change(ctx, a, id, action, changes)
	return out, notFound(e)
}
func documentErrorService(field, message string) error {
	return &ValidationError{Fields: map[string]string{field: message}}
}
func (s *DocumentLibraryService) File(ctx context.Context, a models.StaffProfile, id, version int64) (models.FlightAsset, ActivityAsset, ActivityAssetInfo, error) {
	var asset models.FlightAsset
	if !canBrowse(a) {
		return asset, nil, ActivityAssetInfo{}, ErrForbidden
	}
	if id <= 0 || version < 0 {
		return asset, nil, ActivityAssetInfo{}, ErrInvalidFilter
	}
	asset, e := s.repo.File(ctx, a, id, version)
	if e != nil {
		return asset, nil, ActivityAssetInfo{}, notFound(e)
	}
	if s.files == nil {
		return asset, nil, ActivityAssetInfo{}, ErrNotFound
	}
	f, info, e := s.files.Open(ctx, asset.StorageKey)
	if e != nil || info.Size <= 0 {
		if f != nil {
			f.Close()
		}
		return asset, nil, info, ErrNotFound
	}
	return asset, f, info, nil
}

func (s *DocumentLibraryService) Owners(ctx context.Context, a models.StaffProfile, kind, q string) ([]models.FlightOption, error) {
	if !canBrowse(a) {
		return nil, ErrForbidden
	}
	if !oneOf(kind, "company", "campaign", "inventory") || len(q) > 160 || strings.ContainsRune(q, 0) {
		return nil, ErrInvalidFilter
	}
	return s.repo.Owners(ctx, a, kind, strings.TrimSpace(q))
}
