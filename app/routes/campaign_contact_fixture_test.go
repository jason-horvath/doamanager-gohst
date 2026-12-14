package routes

import (
	"context"
	"database/sql"
	"gohst/app/models"
	"gohst/app/services"
)

type fixtureCampaignContacts struct{}

func (fixtureCampaignContacts) List(_ context.Context, id int64, f models.CampaignContactFilter) (models.CampaignContactsPage, error) {
	if id != 101 {
		return models.CampaignContactsPage{}, sql.ErrNoRows
	}
	if f.Scope == "" {
		f.Scope = "eligible"
	}
	return models.CampaignContactsPage{Campaign: models.Campaign{ID: 101, Name: "Fixture campaign", RowStatus: 1}, Filter: f, Vendors: []models.CampaignContactVendor{{ID: 7, Name: "Fixture vendor", Active: true, Contacts: []models.CampaignContact{{ID: 4, CompanyID: 7, Name: "Fixture contact", Email: "fixture@example.invalid", Active: true, Revision: 1}}}}, Total: 1}, nil
}
func (fixtureCampaignContacts) Update(context.Context, int64, int64, []models.CampaignContactChange) ([]models.CampaignContact, error) {
	return nil, services.ErrConflict
}
func (fixtureCampaignContacts) Create(context.Context, int64, int64, models.CampaignContactCreate) (models.CampaignContact, error) {
	return models.CampaignContact{}, services.ErrConflict
}
func (fixtureCampaignContacts) Vendors(context.Context, string, int64) ([]models.CampaignVendorOption, error) {
	return []models.CampaignVendorOption{{ID: 7, Name: "Fixture vendor"}}, nil
}
func (fixtureCampaignContacts) History(_ context.Context, id int64, page int) (models.CampaignContactHistory, error) {
	return models.CampaignContactHistory{Campaign: models.Campaign{ID: id, Name: "Fixture campaign", RowStatus: 1}, Items: []models.CampaignContactAudit{}, Page: page}, nil
}
