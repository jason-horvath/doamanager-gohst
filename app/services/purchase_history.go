package services

import (
	"context"
	"gohst/app/models"
	"gohst/app/purchases"
	"strings"
	"time"
)

type PurchaseHistoryRepository interface {
	Inspect(context.Context, models.StaffProfile, int64, purchases.Query) (purchases.Report, error)
	Page(context.Context, models.StaffProfile, int64, int, string, string, int64) (purchases.Workspace, error)
}
type PurchaseHistoryService struct{ repo PurchaseHistoryRepository }

func NewPurchaseHistoryService(r PurchaseHistoryRepository) *PurchaseHistoryService {
	return &PurchaseHistoryService{repo: r}
}
func (s *PurchaseHistoryService) Inspect(ctx context.Context, a models.StaffProfile, c int64, q purchases.Query) (purchases.Report, error) {
	if !canBrowse(a) {
		return purchases.Report{}, ErrForbidden
	}
	if q.Page == 0 {
		q.Page = 1
	}
	if q.Party == "" {
		q.Party = "either"
	}
	if q.State == "" {
		q.State = "qualified"
	}
	if q.Sort == "" {
		q.Sort = "date"
	}
	if q.Scope == "" {
		q.Scope = "exact"
	}
	if q.RelationshipState == "" {
		q.RelationshipState = "active"
	}
	q.Search = strings.TrimSpace(q.Search)
	if !oneOf(q.Scope, "exact", "siblings") || !oneOf(q.RelationshipState, "active", "all") || q.AgencyParentID < 0 || q.ClientParentID < 0 || c <= 0 || q.BoardID <= 0 || q.RunID < 0 || q.Page < 1 || q.Page > 10000 || len(q.Search) > 150 || q.Fingerprint != "" && len(q.Fingerprint) != 64 || !oneOf(q.Party, "either", "client", "agency", "both") || !oneOf(q.State, "qualified", "context", "all") || !oneOf(q.Sort, "date", "client_rate", "vendor_rate") {
		return purchases.Report{}, ErrInvalidFilter
	}
	for _, date := range []string{q.From, q.To} {
		if date != "" {
			if _, e := time.Parse("2006-01-02", date); e != nil {
				return purchases.Report{}, ErrInvalidFilter
			}
		}
	}
	if q.From != "" && q.To != "" && q.From > q.To {
		return purchases.Report{}, ErrInvalidFilter
	}
	v, e := s.repo.Inspect(ctx, a, c, q)
	return v, notFound(e)
}
func (s *PurchaseHistoryService) Page(ctx context.Context, a models.StaffProfile, c int64, page int, search, state string, board int64) (purchases.Workspace, error) {
	if !canBrowse(a) {
		return purchases.Workspace{}, ErrForbidden
	}
	if page == 0 {
		page = 1
	}
	if state == "" {
		state = "active"
	}
	search = strings.TrimSpace(search)
	if c <= 0 || page < 1 || page > 10000 || len(search) > 150 || board < 0 || !oneOf(state, "active", "all") {
		return purchases.Workspace{}, ErrInvalidFilter
	}
	v, e := s.repo.Page(ctx, a, c, page, search, state, board)
	return v, notFound(e)
}
