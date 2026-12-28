package services

import (
	"context"
	"gohst/app/models"
	"strings"
	"unicode/utf8"
)

type CampaignContactRepository interface {
	List(context.Context, int64, models.CampaignContactFilter) (models.CampaignContactsPage, error)
	Update(context.Context, int64, int64, []models.CampaignContactChange) ([]models.CampaignContact, error)
	Create(context.Context, int64, int64, models.CampaignContactCreate) (models.CampaignContact, error)
	Vendors(context.Context, string, int64) ([]models.CampaignVendorOption, error)
	History(context.Context, int64, int) (models.CampaignContactHistory, error)
}
type CampaignContactService struct{ repository CampaignContactRepository }

func NewCampaignContactService(r CampaignContactRepository) *CampaignContactService {
	return &CampaignContactService{r}
}
func (s *CampaignContactService) List(ctx context.Context, a models.StaffProfile, id int64, f models.CampaignContactFilter) (models.CampaignContactsPage, error) {
	if !canBrowse(a) {
		return models.CampaignContactsPage{}, ErrForbidden
	}
	if id <= 0 {
		return models.CampaignContactsPage{}, ErrNotFound
	}
	var err error
	f.Query, f.Page, f.PageSize, err = normalizeCampaignPage(f.Query, f.Page, f.PageSize)
	if err != nil || strings.ContainsRune(f.Query, '\x00') {
		return models.CampaignContactsPage{}, ErrInvalidFilter
	}
	if f.Scope != "" && f.Scope != "eligible" && f.Scope != "media" && f.Scope != "assigned" && f.Scope != "all" {
		return models.CampaignContactsPage{}, ErrInvalidFilter
	}
	out, err := s.repository.List(ctx, id, f)
	return out, notFound(err)
}
func (s *CampaignContactService) Update(ctx context.Context, a models.StaffProfile, id int64, c models.CampaignContactChanges) ([]models.CampaignContact, error) {
	if !canBrowse(a) {
		return nil, ErrForbidden
	}
	if id <= 0 {
		return nil, ErrNotFound
	}
	if len(c.Items) == 0 || len(c.Items) > 500 {
		return nil, &ValidationError{Fields: map[string]string{"_form": "Choose between 1 and 500 contact rows to save."}}
	}
	seen := map[int64]bool{}
	for _, v := range c.Items {
		if v.ContactID <= 0 || v.Revision < 0 || seen[v.ContactID] {
			return nil, ErrInvalidFilter
		}
		seen[v.ContactID] = true
	}
	out, err := s.repository.Update(ctx, id, a.ID, c.Items)
	return out, notFound(err)
}
func (s *CampaignContactService) Create(ctx context.Context, a models.StaffProfile, id int64, c models.CampaignContactCreate) (models.CampaignContact, error) {
	if !canBrowse(a) {
		return models.CampaignContact{}, ErrForbidden
	}
	if id <= 0 {
		return models.CampaignContact{}, ErrNotFound
	}
	invalid := map[string]string{}
	for _, field := range []struct {
		key   string
		value *string
		limit int
	}{{"new_company_name", &c.NewCompanyName, 200}, {"first_name", &c.FirstName, 100}, {"last_name", &c.LastName, 100}, {"email", &c.Email, 254}, {"office_phone", &c.OfficePhone, 100}, {"mobile_phone", &c.MobilePhone, 100}} {
		*field.value = strings.TrimSpace(*field.value)
		if !utf8.ValidString(*field.value) || utf8.RuneCountInString(*field.value) > field.limit || strings.ContainsRune(*field.value, '\x00') {
			invalid[field.key] = "Enter a valid value within the allowed length."
		}
	}
	validateEmail(invalid, c.Email, "", false)
	if c.Email == "" {
		invalid["email"] = "Enter an email address."
	}
	if c.FirstName == "" && c.LastName == "" {
		invalid["first_name"] = "Enter the contact's name."
	}
	if c.CompanyID < 0 || (c.CompanyID == 0 && c.NewCompanyName == "") || (c.CompanyID > 0 && c.NewCompanyName != "") {
		invalid["company_id"] = "Choose an existing vendor or enter a new vendor name."
	}
	if !noteRequestKey.MatchString(c.RequestKey) {
		invalid["_form"] = "Reload the add-contact form before saving."
	}
	if len(invalid) > 0 {
		return models.CampaignContact{}, &ValidationError{Fields: invalid}
	}
	out, err := s.repository.Create(ctx, id, a.ID, c)
	return out, notFound(err)
}
func (s *CampaignContactService) Vendors(ctx context.Context, a models.StaffProfile, q string, id int64) ([]models.CampaignVendorOption, error) {
	if !canBrowse(a) {
		return nil, ErrForbidden
	}
	if id < 0 || !utf8.ValidString(q) || utf8.RuneCountInString(q) > 120 || strings.ContainsRune(q, '\x00') {
		return nil, ErrInvalidFilter
	}
	return s.repository.Vendors(ctx, strings.TrimSpace(q), id)
}
func (s *CampaignContactService) History(ctx context.Context, a models.StaffProfile, id int64, page int) (models.CampaignContactHistory, error) {
	if !canBrowse(a) {
		return models.CampaignContactHistory{}, ErrForbidden
	}
	if id <= 0 {
		return models.CampaignContactHistory{}, ErrNotFound
	}
	if page < 1 || page > 1000000 {
		return models.CampaignContactHistory{}, ErrInvalidFilter
	}
	out, err := s.repository.History(ctx, id, page)
	return out, notFound(err)
}
