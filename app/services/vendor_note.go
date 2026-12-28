package services

import (
	"context"
	"github.com/microcosm-cc/bluemonday"
	"gohst/app/models"
	"gohst/app/richtext"
	"html"
	"strings"
	"unicode/utf8"
)

type VendorNoteRepository interface {
	List(context.Context, models.StaffProfile, int64, int64, models.VendorNoteFilter) (models.VendorNotes, error)
	Detail(context.Context, models.StaffProfile, int64, int64, int64, int) (models.VendorNotes, error)
	Change(context.Context, models.StaffProfile, int64, int64, string, models.VendorNoteChange) (models.VendorNote, error)
}
type VendorNoteService struct{ repository VendorNoteRepository }

func NewVendorNoteService(r VendorNoteRepository) *VendorNoteService { return &VendorNoteService{r} }
func (s *VendorNoteService) List(ctx context.Context, a models.StaffProfile, campaign, company int64, f models.VendorNoteFilter) (models.VendorNotes, error) {
	if !documentActor(a, company) {
		return models.VendorNotes{}, ErrForbidden
	}
	if campaign <= 0 || company < 0 {
		return models.VendorNotes{}, ErrNotFound
	}
	var e error
	f.Query, f.Page, f.PageSize, e = normalizeCampaignPage(f.Query, f.Page, f.PageSize)
	if e != nil || strings.ContainsRune(f.Query, 0) || f.VendorID < 0 {
		return models.VendorNotes{}, ErrInvalidFilter
	}
	if f.State == "" {
		f.State = "current"
	}
	if f.Sort == "" {
		f.Sort = "newest"
	}
	if !oneOf(f.State, "current", "archived", "all") || !oneOf(f.Sort, "oldest", "newest", "vendor", "text") {
		return models.VendorNotes{}, ErrInvalidFilter
	}
	if company > 0 {
		f.VendorID = company
		f.State = "all"
	}
	d, e := s.repository.List(ctx, a, campaign, company, f)
	if company > 0 && e == nil {
		for i := range d.Items {
			scrubVendorNote(&d.Items[i])
		}
	}
	return d, notFound(e)
}
func scrubVendorNote(n *models.VendorNote) {
	n.LegacyID = nil
	n.SourceUserID = nil
	n.Source = nil
	n.Archived = false
	n.VendorMissing = false
	n.VendorDeleted = false
}
func (s *VendorNoteService) Detail(ctx context.Context, a models.StaffProfile, campaign, company, id int64, page int) (models.VendorNotes, error) {
	if !documentActor(a, company) {
		return models.VendorNotes{}, ErrForbidden
	}
	if campaign <= 0 || id <= 0 || page < 1 || page > 1000000 {
		return models.VendorNotes{}, ErrNotFound
	}
	d, e := s.repository.Detail(ctx, a, campaign, company, id, page)
	if company > 0 && e == nil {
		scrubVendorNote(&d.Detail)
		d.History = models.AuditHistory{}
	}
	return d, notFound(e)
}
func (s *VendorNoteService) Change(ctx context.Context, a models.StaffProfile, campaign, id int64, action string, c models.VendorNoteChange) (models.VendorNote, error) {
	var n models.VendorNote
	if !canBrowse(a) {
		return n, ErrForbidden
	}
	if campaign <= 0 || id < 0 {
		return n, ErrNotFound
	}
	if !oneOf(action, "create", "correct", "archive", "restore") {
		return n, ErrInvalidFilter
	}
	if !noteRequestKey.MatchString(c.RequestKey) {
		return n, &ValidationError{Fields: map[string]string{"_form": "Reload this form before saving."}}
	}
	if action == "create" && id != 0 || action != "create" && (id <= 0 || c.Revision <= 0) {
		return n, ErrConflict
	}
	problems := map[string]string{}
	if action == "create" || action == "correct" {
		if !utf8.ValidString(c.Body) || strings.ContainsRune(c.Body, 0) || len(c.Body) > 100000 {
			problems["body"] = "Use up to 100,000 bytes of valid text."
		} else {
			unchanged := false
			if action == "correct" {
				d, e := s.Detail(ctx, a, campaign, 0, id, 1)
				if e != nil {
					return n, e
				}
				unchanged = d.Detail.Body == c.Body
			}
			if !unchanged {
				c.Body = richtext.CleanHTML(c.Body)
			}
			if strings.TrimSpace(html.UnescapeString(bluemonday.StrictPolicy().Sanitize(c.Body))) == "" {
				problems["body"] = "Enter a note."
			}
		}
	}
	if action == "create" && c.VendorID <= 0 {
		problems["vendor_id"] = "Choose the vendor this internal note concerns."
	}
	c.Reason = strings.TrimSpace(c.Reason)
	if !utf8.ValidString(c.Reason) || strings.ContainsRune(c.Reason, 0) || len(c.Reason) > 4000 {
		problems["reason"] = "Use up to 4,000 bytes of valid text."
	} else if action != "create" && c.Reason == "" {
		problems["reason"] = "Record why this note is being changed."
	}
	if len(problems) > 0 {
		return n, &ValidationError{Fields: problems}
	}
	n, e := s.repository.Change(ctx, a, campaign, id, action, c)
	return n, notFound(e)
}
