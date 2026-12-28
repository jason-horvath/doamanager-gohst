package services

import (
	"context"
	"gohst/app/media"
	"gohst/app/models"
	"strings"
	"unicode/utf8"
)

type CampaignMediaRepository interface {
	History(context.Context, models.StaffProfile, int64, int) (models.MediaWorkspace, error)
	Browse(context.Context, models.StaffProfile, int64, models.MediaQuery) (models.MediaWorkspace, error)
	Candidates(context.Context, models.StaffProfile, int64, models.MediaQuery) (models.MediaWorkspace, error)
	Detail(context.Context, models.StaffProfile, int64, int64, int, int) (models.MediaWorkspace, error)
	Preview(context.Context, models.StaffProfile, int64, models.MediaCommand) (models.MediaPreview, error)
	Apply(context.Context, models.StaffProfile, int64, models.MediaCommand) (models.MediaResult, error)
}
type CampaignMediaService struct{ repository CampaignMediaRepository }

func NewCampaignMediaService(r CampaignMediaRepository) *CampaignMediaService {
	return &CampaignMediaService{r}
}
func mediaQuery(q models.MediaQuery) (models.MediaQuery, error) {
	var e error
	q.Query, q.Page, q.PageSize, e = normalizeCampaignPage(q.Query, q.Page, q.PageSize)
	if e != nil {
		return q, e
	}
	if strings.ContainsRune(q.Query, 0) {
		return q, ErrInvalidFilter
	}
	if q.State == "" {
		q.State = "selected"
	}
	if q.Sort == "" {
		q.Sort = "line"
	}
	if q.Source == "" {
		q.Source = "inventory"
	}
	if !oneOf(q.State, "selected", "removed", "deleted", "all", "excluded") || !oneOf(q.Sort, "line", "vendor", "market", "unit", "client_rate", "vendor_quote") || !oneOf(q.Source, "inventory", "responses") || !oneOf(q.Target, "", "outside_zip", "outside_county", "outside_radius") || q.VendorID < 0 || q.FormatID < 0 || q.MarketID != nil && *q.MarketID < 0 {
		return q, ErrInvalidFilter
	}
	return q, nil
}
func (s *CampaignMediaService) Browse(ctx context.Context, a models.StaffProfile, id int64, q models.MediaQuery) (models.MediaWorkspace, error) {
	if !canBrowse(a) {
		return models.MediaWorkspace{}, ErrForbidden
	}
	if id <= 0 {
		return models.MediaWorkspace{}, ErrNotFound
	}
	q, e := mediaQuery(q)
	if e != nil {
		return models.MediaWorkspace{}, e
	}
	if q.State == "excluded" && (q.Target != "" || oneOf(q.Sort, "client_rate", "vendor_quote")) {
		return models.MediaWorkspace{}, ErrInvalidFilter
	}
	d, e := s.repository.Browse(ctx, a, id, q)
	return d, notFound(e)
}
func (s *CampaignMediaService) Candidates(ctx context.Context, a models.StaffProfile, id int64, q models.MediaQuery) (models.MediaWorkspace, error) {
	if !canBrowse(a) {
		return models.MediaWorkspace{}, ErrForbidden
	}
	if id <= 0 {
		return models.MediaWorkspace{}, ErrNotFound
	}
	q, e := mediaQuery(q)
	if e != nil {
		return models.MediaWorkspace{}, e
	}
	if q.Target != "" || q.Sort == "client_rate" {
		return models.MediaWorkspace{}, ErrInvalidFilter
	}
	d, e := s.repository.Candidates(ctx, a, id, q)
	return d, notFound(e)
}
func (s *CampaignMediaService) Detail(ctx context.Context, a models.StaffProfile, id, entry int64, page, purchases int) (models.MediaWorkspace, error) {
	if !canBrowse(a) {
		return models.MediaWorkspace{}, ErrForbidden
	}
	if id <= 0 || entry <= 0 {
		return models.MediaWorkspace{}, ErrNotFound
	}
	if page < 1 || page > 1000000 || purchases < 1 || purchases > 1000000 {
		return models.MediaWorkspace{}, ErrInvalidFilter
	}
	d, e := s.repository.Detail(ctx, a, id, entry, page, purchases)
	return d, notFound(e)
}
func validateMediaCommand(c *models.MediaCommand) error {
	if !oneOf(c.Action, "add", "update", "price", "remove", "select", "delete", "restore", "exclude", "unexclude") {
		return ErrInvalidFilter
	}
	if !noteRequestKey.MatchString(c.RequestKey) {
		return rfpProblem("Reload this form before saving media.")
	}
	c.Reason = strings.TrimSpace(c.Reason)
	if strings.ContainsRune(c.Reason, 0) || !utf8.ValidString(c.Reason) || utf8.RuneCountInString(c.Reason) > 1000 {
		return rfpProblem("Use a reason of at most 1,000 characters.")
	}
	if len(c.Choices) < 1 || len(c.Choices) > 250 {
		return rfpProblem("Choose between 1 and 250 entries for one command.")
	}
	seen := map[int64]bool{}
	for _, v := range c.Choices {
		if v.ID <= 0 || v.Revision < 0 || seen[v.ID] {
			return ErrInvalidFilter
		}
		seen[v.ID] = true
		if c.Action == "update" {
			if len(v.Fields) == 0 {
				return rfpProblem("Enter the fields to save.")
			}
			if p := media.ValidateFields(v.Fields); len(p) > 0 {
				return &ValidationError{Fields: p}
			}
		} else if len(v.Fields) > 0 {
			return ErrInvalidFilter
		}
	}
	p := c.Pricing
	if !oneOf(p.Rule, "", "standard", "discount-agency") {
		return ErrInvalidFilter
	}
	for _, v := range []string{p.MediaMargin, p.ProductionMargin, p.InstallMargin} {
		if v != "" {
			n, e := media.Number(v)
			if e != nil || n.Sign() < 0 || n.Cmp(media.Zero("100")) >= 0 {
				return rfpProblem("Margins must be decimal percentages from 0 up to, but excluding, 100.")
			}
		}
	}
	if p.Commission != "" {
		if x := media.ValidateFields(map[string]string{"agencyCommission": p.Commission}); len(x) > 0 {
			return &ValidationError{Fields: x}
		}
	}
	if c.Action == "price" && p.MediaMargin == "" && p.ProductionMargin == "" && p.InstallMargin == "" && p.Commission == "" {
		return rfpProblem("Enter at least one margin or commission to apply.")
	}
	if c.Action == "add" && !oneOf(c.Source, "inventory", "responses") {
		return ErrInvalidFilter
	}
	return nil
}
func (s *CampaignMediaService) Preview(ctx context.Context, a models.StaffProfile, id int64, c models.MediaCommand) (models.MediaPreview, error) {
	if !canBrowse(a) {
		return models.MediaPreview{}, ErrForbidden
	}
	if id <= 0 {
		return models.MediaPreview{}, ErrNotFound
	}
	if e := validateMediaCommand(&c); e != nil {
		return models.MediaPreview{}, e
	}
	if !oneOf(c.Action, "update", "price") {
		return models.MediaPreview{}, ErrInvalidFilter
	}
	d, e := s.repository.Preview(ctx, a, id, c)
	return d, notFound(e)
}
func (s *CampaignMediaService) Apply(ctx context.Context, a models.StaffProfile, id int64, c models.MediaCommand) (models.MediaResult, error) {
	if !canBrowse(a) {
		return models.MediaResult{}, ErrForbidden
	}
	if id <= 0 {
		return models.MediaResult{}, ErrNotFound
	}
	if e := validateMediaCommand(&c); e != nil {
		return models.MediaResult{}, e
	}
	d, e := s.repository.Apply(ctx, a, id, c)
	return d, notFound(e)
}

func (s *CampaignMediaService) History(ctx context.Context, a models.StaffProfile, c int64, page int) (models.MediaWorkspace, error) {
	if !canBrowse(a) {
		return models.MediaWorkspace{}, ErrForbidden
	}
	if c <= 0 {
		return models.MediaWorkspace{}, ErrNotFound
	}
	if page < 1 || page > 1000000 {
		return models.MediaWorkspace{}, ErrInvalidFilter
	}
	d, e := s.repository.History(ctx, a, c, page)
	return d, notFound(e)
}
