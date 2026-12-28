package services

import (
	"context"
	"gohst/app/maildelivery"
	"gohst/app/models"
	"strings"
)

type MailCoordinationRepository interface {
	CoordinationPage(context.Context, models.StaffProfile, int64, int64, maildelivery.CoordinationQuery) (maildelivery.CoordinationPage, error)
	PrepareCoordination(context.Context, models.StaffProfile, int64, int64, maildelivery.CoordinationCommand) (maildelivery.CoordinationResult, error)
}

func (s *MailDeliveryService) WithCoordination(r MailCoordinationRepository) *MailDeliveryService {
	s.coordination = r
	return s
}
func (s *MailDeliveryService) CoordinationPage(ctx context.Context, a models.StaffProfile, c, id int64, q maildelivery.CoordinationQuery) (maildelivery.CoordinationPage, error) {
	if !canBrowse(a) {
		return maildelivery.CoordinationPage{}, ErrForbidden
	}
	if c < 1 || id < 1 || s.coordination == nil {
		return maildelivery.CoordinationPage{}, ErrNotFound
	}
	if q.Page == 0 {
		q.Page = 1
	}
	if q.HistoryPage == 0 {
		q.HistoryPage = 1
	}
	q.Search = strings.TrimSpace(q.Search)
	if q.Page < 1 || q.Page > 100000 || q.HistoryPage < 1 || q.HistoryPage > 100000 || !maildelivery.Text(q.Search, 160) {
		return maildelivery.CoordinationPage{}, ErrInvalidFilter
	}
	return s.coordination.CoordinationPage(ctx, a, c, id, q)
}
func (s *MailDeliveryService) PrepareCoordination(ctx context.Context, a models.StaffProfile, c, id int64, cmd maildelivery.CoordinationCommand) (maildelivery.CoordinationResult, error) {
	if !canBrowse(a) {
		return maildelivery.CoordinationResult{}, ErrForbidden
	}
	if c < 1 || id < 1 || s.coordination == nil {
		return maildelivery.CoordinationResult{}, ErrNotFound
	}
	if !noteRequestKey.MatchString(cmd.RequestKey) || len(cmd.ParentDigest) != 64 || !cmd.Acknowledged || !maildelivery.Text(cmd.Note, 2000) || !maildelivery.Text(cmd.Reason, 1000) || strings.TrimSpace(cmd.Reason) == "" || len(cmd.Recipients) < 1 || len(cmd.Recipients) > 10 {
		return maildelivery.CoordinationResult{}, rfpProblem("Select one to ten staff accounts, provide a reason and acknowledge separate preparation and delivery review.")
	}
	seen := map[int64]bool{}
	for _, r := range cmd.Recipients {
		if r.ID < 1 || len(r.Proof) != 64 || seen[r.ID] {
			return maildelivery.CoordinationResult{}, ErrInvalidFilter
		}
		seen[r.ID] = true
	}
	return s.coordination.PrepareCoordination(ctx, a, c, id, cmd)
}
