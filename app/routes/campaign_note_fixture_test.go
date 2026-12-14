package routes

import (
	"context"
	"database/sql"
	"gohst/app/models"
	"gohst/app/services"
)

type fixtureNotes struct{}

func (fixtureNotes) List(_ context.Context, id int64, f models.NoteFilter) (models.CampaignNotes, error) {
	if id != 101 {
		return models.CampaignNotes{}, sql.ErrNoRows
	}
	return models.CampaignNotes{Campaign: models.Campaign{ID: 101, Name: "Fixture campaign", RowStatus: 1}, Filter: f, Items: []models.CampaignNote{{ID: 501, CampaignID: 101, Body: "Fixture note", Author: "Fixture author", Revision: 1}}, Total: 1}, nil
}
func (fixtureNotes) Get(_ context.Context, campaign, id int64) (models.CampaignNote, error) {
	if campaign != 101 || id != 501 {
		return models.CampaignNote{}, sql.ErrNoRows
	}
	return models.CampaignNote{ID: 501, CampaignID: 101, Body: "Fixture note", Author: "Fixture author", Revision: 1}, nil
}
func (fixtureNotes) Change(context.Context, int64, int64, int64, string, models.NoteChange) (models.CampaignNote, error) {
	return models.CampaignNote{}, services.ErrConflict
}
func (fixtureNotes) History(_ context.Context, campaign, id int64, page int) (models.AuditHistory, error) {
	if campaign != 101 || id != 501 {
		return models.AuditHistory{}, sql.ErrNoRows
	}
	return models.AuditHistory{Items: []models.AuditEvent{}, Page: page, PageSize: 50}, nil
}
