package routes

import (
	"context"
	"database/sql"
	"gohst/app/models"
	"gohst/app/services"
)

type fixtureCampaigns struct{}

func (fixtureCampaigns) List(_ context.Context, f models.CampaignFilter) (models.CampaignIndex, error) {
	return models.CampaignIndex{Items: []models.Campaign{{ID: 101, Name: "Fixture campaign", StageID: 2, StageName: "Won", JobStageID: 2, JobStageName: "Completed", RowStatus: 1}}, Total: 1, Filter: f, Stages: []models.CampaignStage{{ID: 1, Label: "Open"}, {ID: 2, Label: "Won"}}}, nil
}
func (fixtureCampaigns) Workspace(_ context.Context, id int64, q models.CampaignSectionQuery) (models.CampaignWorkspace, error) {
	if id != 101 {
		return models.CampaignWorkspace{}, sql.ErrNoRows
	}
	w := models.CampaignWorkspace{Campaign: models.Campaign{ID: 101, Name: "Fixture campaign", StageID: 2, StageName: "Won", JobStageName: "Completed", RowStatus: 1}, Counts: models.CampaignCounts{Selected: 1, Flights: 1}, Query: q, Brief: map[string]string{"campaignObjective": "Fixture objective"}}
	switch q.Section {
	case "flights":
		w.Flights = &models.CampaignSection[models.CampaignFlight]{Items: []models.CampaignFlight{{ID: 201, CampaignID: 101, StartRaw: "2026-01-01", EndRaw: "2026-01-28", RowStatus: 1}}, Total: 1}
	case "media":
		w.Media = &models.CampaignSection[models.CampaignMedia]{Items: []models.CampaignMedia{{ID: 301, CampaignID: 101, UnitID: 9, UnitNumber: "UNIT-001", UnitFound: true, Status: 1, RowStatus: 1}}, Total: 1}
	case "exclusions":
		w.Exclusions = &models.CampaignSection[models.CampaignExclusion]{Items: []models.CampaignExclusion{}, Total: 0}
	}
	return w, nil
}

func (fixtureCampaigns) UpdateBrief(context.Context, int64, int64, int64, map[string]string) error {
	return services.ErrConflict
}
func (fixtureCampaigns) BriefHistory(_ context.Context, _ int64, page int) (models.AuditHistory, error) {
	return models.AuditHistory{Items: []models.AuditEvent{}, Page: page, PageSize: 50}, nil
}
