package services

import (
	"context"
	"errors"
	"gohst/app/confirmation"
	"gohst/app/models"
	"strings"
)

type ConfirmationRepository interface {
	Tasks(context.Context, models.StaffProfile, int64, int) ([]confirmation.Task, error)
	Workspace(context.Context, models.StaffProfile, int64, confirmation.Query) (confirmation.Workspace, error)
	Command(context.Context, models.StaffProfile, int64, int64, confirmation.Command) (confirmation.Response, error)
}
type ConfirmationService struct{ repo ConfirmationRepository }

func NewConfirmationService(r ConfirmationRepository) *ConfirmationService {
	return &ConfirmationService{r}
}
func (s *ConfirmationService) Workspace(ctx context.Context, a models.StaffProfile, id int64, q confirmation.Query) (confirmation.Workspace, error) {
	if !canBrowse(a) && !vendorActor(a) {
		return confirmation.Workspace{}, ErrForbidden
	}
	if id <= 0 || q.CompanyID < 0 || q.RespondentID < 0 {
		return confirmation.Workspace{}, ErrNotFound
	}
	if q.HistoryPage == 0 {
		q.HistoryPage = 1
	}
	if q.HistoryPage < 1 || q.HistoryPage > 100000 {
		return confirmation.Workspace{}, ErrInvalidFilter
	}
	if q.Page == 0 {
		q.Page = 1
	}
	if q.Kind == "" {
		q.Kind = "hold"
	}
	if q.State == "" {
		q.State = "all"
	}
	q.Search = strings.TrimSpace(q.Search)
	if q.Page < 1 || q.Page > 100000 || !confirmation.Text(q.Search, 160) || !oneOf(q.Kind, "hold", "reconfirm") || !oneOf(q.State, "all", "unrequested", "pending", "accepted", "declined", "backup", "expired", "withdrawn") {
		return confirmation.Workspace{}, ErrInvalidFilter
	}
	if vendorActor(a) && q.CompanyID == 0 {
		return confirmation.Workspace{}, ErrForbidden
	}
	v, e := s.repo.Workspace(ctx, a, id, q)
	return v, notFound(e)
}
func (s *ConfirmationService) Command(ctx context.Context, a models.StaffProfile, c, v int64, cmd confirmation.Command) (confirmation.Response, error) {
	if !canBrowse(a) && !vendorActor(a) {
		return confirmation.Response{}, ErrForbidden
	}
	if c <= 0 || v <= 0 {
		return confirmation.Response{}, ErrNotFound
	}
	if vendorActor(a) && !oneOf(cmd.Action, "respond", "details", "address") || canBrowse(a) && oneOf(cmd.Action, "respond", "details") {
		return confirmation.Response{}, ErrForbidden
	}
	normalized, e := confirmation.Normalize(cmd)
	if e == nil {
		var out confirmation.Response
		out, e = s.repo.Command(ctx, a, c, v, normalized)
		if e == nil {
			return out, nil
		}
	}
	var invalid *confirmation.Invalid
	if errors.As(e, &invalid) {
		return confirmation.Response{}, &ValidationError{Fields: invalid.Fields}
	}
	return confirmation.Response{}, notFound(e)
}

func (s *ConfirmationService) Tasks(ctx context.Context, a models.StaffProfile, v int64, page int) ([]confirmation.Task, error) {
	if !vendorActor(a) {
		return nil, ErrForbidden
	}
	if v <= 0 || page < 1 || page > 100000 {
		return nil, ErrInvalidFilter
	}
	return s.repo.Tasks(ctx, a, v, page)
}
