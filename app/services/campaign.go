package services

import (
	"context"
	"database/sql"
	"errors"
	"gohst/app/models"
	"strings"
	"unicode/utf8"
)

type CampaignRepository interface {
	Formats(context.Context, models.StaffProfile, int64) (models.CampaignFormats, error)
	ChangeFormats(context.Context, models.StaffProfile, int64, models.CampaignFormatCommand) (models.CampaignFormats, error)
	UpdateBrief(context.Context, int64, int64, int64, map[string]string) error
	BriefHistory(context.Context, int64, int) (models.AuditHistory, error)
	List(context.Context, models.CampaignFilter) (models.CampaignIndex, error)
	Workspace(context.Context, int64, models.CampaignSectionQuery) (models.CampaignWorkspace, error)
}
type CampaignService struct{ repository CampaignRepository }

func NewCampaignService(repository CampaignRepository) *CampaignService {
	return &CampaignService{repository: repository}
}
func normalizeCampaignPage(query string, page, size int) (string, int, int, error) {
	query = strings.TrimSpace(query)
	if !utf8.ValidString(query) || utf8.RuneCountInString(query) > 120 || page < 0 || page > 1000000 {
		return "", 0, 0, ErrInvalidFilter
	}
	if page == 0 {
		page = 1
	}
	if size == 0 {
		size = 25
	}
	if size != 25 && size != 50 && size != 100 {
		return "", 0, 0, ErrInvalidFilter
	}
	return query, page, size, nil
}
func (s *CampaignService) List(ctx context.Context, actor models.StaffProfile, f models.CampaignFilter) (models.CampaignIndex, error) {
	if !canBrowse(actor) {
		return models.CampaignIndex{}, ErrForbidden
	}
	var err error
	f.Query, f.Page, f.PageSize, err = normalizeCampaignPage(f.Query, f.Page, f.PageSize)
	if err != nil {
		return models.CampaignIndex{}, err
	}
	if f.RecordState == "" {
		f.RecordState = "current"
	}
	if (f.RecordState != "current" && f.RecordState != "deleted" && f.RecordState != "all") || f.StageID < 0 || f.StageID > 1000 || f.CompanyID < 0 {
		return models.CampaignIndex{}, ErrInvalidFilter
	}
	return s.repository.List(ctx, f)
}
func (s *CampaignService) Workspace(ctx context.Context, actor models.StaffProfile, id int64, q models.CampaignSectionQuery) (models.CampaignWorkspace, error) {
	if !canBrowse(actor) {
		return models.CampaignWorkspace{}, ErrForbidden
	}
	if id <= 0 {
		return models.CampaignWorkspace{}, ErrNotFound
	}
	var err error
	q.Query, q.Page, q.PageSize, err = normalizeCampaignPage(q.Query, q.Page, q.PageSize)
	if err != nil {
		return models.CampaignWorkspace{}, err
	}
	if q.Section == "" {
		q.Section = "overview"
	}
	if q.MarketID != nil && (*q.MarketID < 0 || q.Section != "media") {
		return models.CampaignWorkspace{}, ErrInvalidFilter
	}
	switch q.Section {
	case "overview":
		if q.State != "" {
			return models.CampaignWorkspace{}, ErrInvalidFilter
		}
	case "flights":
		if q.State == "" {
			q.State = "current"
		}
		if q.State != "current" && q.State != "deleted" && q.State != "all" {
			return models.CampaignWorkspace{}, ErrInvalidFilter
		}
	case "markets":
		if q.State == "" {
			q.State = "selected"
		}
		if q.State != "selected" && q.State != "all" {
			return models.CampaignWorkspace{}, ErrInvalidFilter
		}
	case "media":
		if q.State == "" {
			q.State = "selected"
		}
		if q.State != "selected" && q.State != "removed" && q.State != "deleted" && q.State != "all" {
			return models.CampaignWorkspace{}, ErrInvalidFilter
		}
	case "exclusions":
		if q.State != "" && q.State != "all" {
			return models.CampaignWorkspace{}, ErrInvalidFilter
		}
		q.State = "all"
	default:
		return models.CampaignWorkspace{}, ErrNotFound
	}
	result, err := s.repository.Workspace(ctx, id, q)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	return result, err
}
