package services

import (
	"context"
	"gohst/app/grid"
	"gohst/app/models"
	"testing"
)

type gridAdviceRepo struct {
	CampaignGridRepository
	page  models.GridPage
	saved *models.GridCommand
}

func (r *gridAdviceRepo) Page(context.Context, models.StaffProfile, int64, int64, int) (models.GridPage, error) {
	return r.page, nil
}
func (r *gridAdviceRepo) Apply(_ context.Context, _ models.StaffProfile, _, _ int64, c models.GridCommand) (int64, error) {
	r.saved = &c
	return 1, nil
}

type fakeGridAdvisor struct {
	result GridAdvice
	t      *testing.T
}

func (*fakeGridAdvisor) Ready() bool { return true }
func (a *fakeGridAdvisor) Suggest(_ context.Context, s, d grid.Sheet) (GridAdvice, error) {
	if len(s.Rows) > 3 || len(d.Rows) > 3 {
		a.t.Fatal("business service sent unbounded rows")
	}
	return a.result, nil
}
func TestMappingAdvisorCannotApproveOrInventColumns(t *testing.T) {
	r := &gridAdviceRepo{page: models.GridPage{Run: &models.GridRun{Revision: 1, Source: grid.Book{Sheets: []grid.Sheet{{Headers: []string{"Vendor unit"}, Rows: [][]string{{"1"}, {"2"}, {"3"}, {"4"}}}}}, Destination: grid.Book{Sheets: []grid.Sheet{{Headers: []string{"Asset ID"}}}}}}}
	advice := &fakeGridAdvisor{t: t, result: GridAdvice{Mappings: []grid.Mapping{{Source: "Vendor unit", Destination: "Asset ID", Canonical: "unit_number", Approved: true}}}}
	s := NewCampaignGridService(r, nil, nil).WithAdvisor(advice)
	cmd := models.GridCommand{Action: "suggest", Revision: 1, RequestKey: "grid-advice-test-verification-0001", Settings: grid.Settings{Format: "xlsx"}}
	a := models.StaffProfile{ID: 1, Role: "admin"}
	if _, e := s.Apply(context.Background(), a, 1, 1, cmd); e != nil {
		t.Fatal(e)
	}
	if r.saved == nil || r.saved.Settings.Mappings[0].Approved || r.saved.Settings.Mappings[0].Origin != "assisted_suggestion" {
		t.Fatal("adviser approved its own suggestion")
	}
	r.saved = nil
	advice.result.Mappings[0].Source = "Invented column"
	if _, e := s.Apply(context.Background(), a, 1, 1, cmd); e == nil || r.saved != nil {
		t.Fatal("invented source column saved")
	}
}
