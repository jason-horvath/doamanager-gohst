package services

import (
	"context"
	"gohst/app/models"
	"gohst/app/richtext"
	"html"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/microcosm-cc/bluemonday"
)

type NoteRepository interface {
	List(context.Context, int64, models.NoteFilter) (models.CampaignNotes, error)
	Get(context.Context, int64, int64) (models.CampaignNote, error)
	Change(context.Context, int64, int64, int64, string, models.NoteChange) (models.CampaignNote, error)
	History(context.Context, int64, int64, int) (models.AuditHistory, error)
}
type NoteService struct{ repository NoteRepository }

func NewNoteService(r NoteRepository) *NoteService { return &NoteService{r} }

func (s *NoteService) List(ctx context.Context, actor models.StaffProfile, campaign int64, f models.NoteFilter) (models.CampaignNotes, error) {
	if !canBrowse(actor) {
		return models.CampaignNotes{}, ErrForbidden
	}
	if campaign <= 0 {
		return models.CampaignNotes{}, ErrNotFound
	}
	var err error
	f.Query, f.Page, f.PageSize, err = normalizeCampaignPage(f.Query, f.Page, f.PageSize)
	if err != nil || strings.ContainsRune(f.Query, '\x00') {
		return models.CampaignNotes{}, ErrInvalidFilter
	}
	if f.State == "" {
		f.State = "current"
	}
	if f.Sort == "" {
		f.Sort = "oldest"
	}
	if f.State != "current" && f.State != "deleted" && f.State != "all" {
		return models.CampaignNotes{}, ErrInvalidFilter
	}
	if f.Sort != "oldest" && f.Sort != "newest" && f.Sort != "author" {
		return models.CampaignNotes{}, ErrInvalidFilter
	}
	result, err := s.repository.List(ctx, campaign, f)
	return result, notFound(err)
}
func (s *NoteService) Get(ctx context.Context, actor models.StaffProfile, campaign, id int64) (models.CampaignNote, error) {
	if !canBrowse(actor) {
		return models.CampaignNote{}, ErrForbidden
	}
	if campaign <= 0 || id <= 0 {
		return models.CampaignNote{}, ErrNotFound
	}
	result, err := s.repository.Get(ctx, campaign, id)
	return result, notFound(err)
}

var noteRequestKey = regexp.MustCompile(`^[A-Za-z0-9_-]{24,100}$`)

func (s *NoteService) Change(ctx context.Context, actor models.StaffProfile, campaign, id int64, action string, c models.NoteChange) (models.CampaignNote, error) {
	if !canBrowse(actor) {
		return models.CampaignNote{}, ErrForbidden
	}
	if campaign <= 0 || id < 0 {
		return models.CampaignNote{}, ErrNotFound
	}
	switch action {
	case "created":
		if id != 0 || !noteRequestKey.MatchString(c.RequestKey) {
			return models.CampaignNote{}, &ValidationError{Fields: map[string]string{"_form": "Reload the new note form before saving."}}
		}
	case "updated", "deleted", "restored":
		if id == 0 {
			return models.CampaignNote{}, ErrNotFound
		}
		if c.Revision <= 0 {
			return models.CampaignNote{}, ErrConflict
		}
	default:
		return models.CampaignNote{}, ErrInvalidFilter
	}
	if action == "created" || action == "updated" {
		if !utf8.ValidString(c.Body) || strings.ContainsRune(c.Body, '\x00') || len(c.Body) > 100000 {
			return models.CampaignNote{}, &ValidationError{Fields: map[string]string{"body": "Keep the note within 100,000 bytes of valid text."}}
		}
		// Preserve unchanged imported text exactly, including legacy typography.
		unchanged := false
		if action == "updated" {
			old, err := s.Get(ctx, actor, campaign, id)
			if err != nil {
				return old, err
			}
			unchanged = old.Body == c.Body
		}
		if !unchanged {
			c.Body = richtext.CleanHTML(c.Body)
			plain := html.UnescapeString(bluemonday.StrictPolicy().Sanitize(c.Body))
			if strings.TrimSpace(plain) == "" {
				return models.CampaignNote{}, &ValidationError{Fields: map[string]string{"body": "Enter a note before saving."}}
			}
		}
	}
	result, err := s.repository.Change(ctx, campaign, id, actor.ID, action, c)
	return result, notFound(err)
}
func (s *NoteService) History(ctx context.Context, actor models.StaffProfile, campaign, id int64, page int) (models.AuditHistory, error) {
	if !canBrowse(actor) {
		return models.AuditHistory{}, ErrForbidden
	}
	if campaign <= 0 || id <= 0 {
		return models.AuditHistory{}, ErrNotFound
	}
	if page < 1 || page > 1000000 {
		return models.AuditHistory{}, ErrInvalidFilter
	}
	result, err := s.repository.History(ctx, campaign, id, page)
	return result, notFound(err)
}
