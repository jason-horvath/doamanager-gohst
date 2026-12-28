package services

import (
	"context"
	"gohst/app/maildelivery"
	"gohst/app/models"
	"gohst/app/proposalmail"
	"time"
)

type ProposalMailRepository interface {
	Archive(context.Context, models.StaffProfile, int64, int64) (proposalmail.Archive, error)
	Page(context.Context, models.StaffProfile, int64, proposalmail.Query, bool) (proposalmail.Page, error)
}
type ProposalMailService struct{ repo ProposalMailRepository }

func NewProposalMailService(r ProposalMailRepository) *ProposalMailService {
	return &ProposalMailService{r}
}
func (s *ProposalMailService) Page(ctx context.Context, a models.StaffProfile, c int64, q proposalmail.Query, export bool) (proposalmail.Page, error) {
	if !canBrowse(a) {
		return proposalmail.Page{}, ErrForbidden
	}
	if c <= 0 {
		return proposalmail.Page{}, ErrNotFound
	}
	if q.Page == 0 {
		q.Page = 1
	}
	if q.Source == "" {
		q.Source = "all"
	}
	if q.Purpose == "" {
		q.Purpose = "all"
	}
	if q.State == "" {
		q.State = "all"
	}
	if q.View == "" {
		q.View = "all"
	}
	if q.Sort == "" {
		q.Sort = "newest"
	}
	if q.Page < 1 || q.Page > 100000 || q.Vendor < 0 || q.TypeID < 0 || !maildelivery.Text(q.Search, 160) || !oneOf(q.Source, "all", "confirmation", "rfp", "staff", "legacy") || !oneOf(q.Purpose, "all", "hold", "reconfirm", "rfp", "staff_copy", "historical") || !oneOf(q.View, "all", "attention", "active", "accepted") || !oneOf(q.State, "all", "prepared", "held", "pending", "queued", "scheduled", "checking", "sending", "accepted", "failed", "blocked", "uncertain", "cancelled", "closed", "source_sent", "legacy_sent", "legacy_pending", "legacy_failed", "legacy_deleted") || !oneOf(q.Sort, "newest", "oldest", "next", "updated") {
		return proposalmail.Page{}, ErrInvalidFilter
	}
	for _, v := range []string{q.From, q.To} {
		if v != "" {
			if d, e := time.Parse("2006-01-02", v); e != nil || d.Year() < 1 {
				return proposalmail.Page{}, ErrInvalidFilter
			}
		}
	}
	if q.From != "" && q.To != "" && q.To < q.From {
		return proposalmail.Page{}, ErrInvalidFilter
	}
	out, e := s.repo.Page(ctx, a, c, q, export)
	return out, notFound(e)
}

func (s *ProposalMailService) Archive(ctx context.Context, a models.StaffProfile, c, id int64) (proposalmail.Archive, error) {
	if !canBrowse(a) {
		return proposalmail.Archive{}, ErrForbidden
	}
	if c < 1 || id < 1 {
		return proposalmail.Archive{}, ErrNotFound
	}
	out, e := s.repo.Archive(ctx, a, c, id)
	return out, notFound(e)
}
