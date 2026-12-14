package routes

import (
	"context"
	"gohst/app/models"
	"gohst/app/services"
)

type fixtureCRM struct{}

func (fixtureCRM) InTransaction(context.Context, func(context.Context, services.CRMTransaction) error) error {
	return services.ErrConflict
}
func (fixtureCRM) States(context.Context) ([]models.StateOption, error) {
	return []models.StateOption{{ID: 1, Name: "New York", Code: "NY"}}, nil
}
func (fixtureCRM) History(_ context.Context, _ string, _ int64, page int) (models.AuditHistory, error) {
	return models.AuditHistory{Items: []models.AuditEvent{}, Page: page, PageSize: 50}, nil
}
