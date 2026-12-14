package services

import (
	"context"
	"gohst/app/models"
	"io"
	"strings"
	"time"
	"unicode/utf8"
)

// Consumers own these ports; PostgreSQL and rooted local files are replaceable
// adapters. Event/recipient writes use the business unit of work.
type ActivityRepository interface {
	List(context.Context, models.ActivityFilter, int64) (models.ActivityPage, error)
	Event(context.Context, int64) (models.ActivityEvent, error)
	Catalog(context.Context) (models.ActivityCatalog, error)
	Counts(context.Context, int64) (models.NotificationInbox, error)
	Inbox(context.Context, int64, int64, int) (models.NotificationInbox, error)
	Settings(context.Context, int64) (models.NotificationSettings, error)
	SaveSettings(context.Context, int64, models.NotificationChanges) (models.NotificationSettings, error)
	MarkRead(context.Context, int64, []int64, int64) (int64, error)
	Share(context.Context, int64, int64, []int64) error
	Users(context.Context) ([]models.ActivityUser, error)
}
type ActivityAsset interface {
	io.Reader
	io.Seeker
	io.Closer
}
type ActivityAssetInfo struct {
	Name     string
	Size     int64
	Modified time.Time
	MIME     string
}
type ActivityAssets interface {
	Available(context.Context, []string) map[string]bool
	Open(context.Context, string) (ActivityAsset, ActivityAssetInfo, error)
}
type ActivityService struct {
	repository ActivityRepository
	assets     ActivityAssets
}

func NewActivityService(repository ActivityRepository, assets ActivityAssets) *ActivityService {
	return &ActivityService{repository, assets}
}
func (s *ActivityService) List(ctx context.Context, actor models.StaffProfile, f models.ActivityFilter) (models.ActivityPage, error) {
	if !canBrowse(actor) {
		return models.ActivityPage{}, ErrForbidden
	}
	if f.Limit == 0 {
		f.Limit = 20
	}
	if f.Limit < 1 || f.Limit > 50 || f.BeforeID < 0 || f.CampaignID < 0 || !utf8.ValidString(f.Query) || len(f.Query) > 240 {
		return models.ActivityPage{}, ErrInvalidFilter
	}
	for _, v := range []string{f.EventType, f.Category, f.EntityKind, f.Actor, f.ActorType, f.Context} {
		if !utf8.ValidString(v) || len(v) > 64 {
			return models.ActivityPage{}, ErrInvalidFilter
		}
	}
	if f.ActorType != "" && f.ActorType != "user" && f.ActorType != "contact" && f.ActorType != "system" {
		return models.ActivityPage{}, ErrInvalidFilter
	}
	if f.Date != "" {
		if _, err := time.Parse("2006-01-02", f.Date); err != nil {
			return models.ActivityPage{}, ErrInvalidFilter
		}
	}
	if f.Context != "" && f.Context != "rfp" && f.Context != "contracts" {
		return models.ActivityPage{}, ErrInvalidFilter
	}
	f.Query = strings.TrimSpace(f.Query)
	p, err := s.repository.List(ctx, f, actor.ID)
	if err != nil {
		return p, err
	}
	s.present(ctx, p.Items)
	return p, nil
}
func (s *ActivityService) Event(ctx context.Context, actor models.StaffProfile, id int64) (models.ActivityEvent, error) {
	if !canBrowse(actor) {
		return models.ActivityEvent{}, ErrForbidden
	}
	if id <= 0 {
		return models.ActivityEvent{}, ErrNotFound
	}
	e, err := s.repository.Event(ctx, id)
	if err != nil {
		return e, notFound(err)
	}
	items := []models.ActivityEvent{e}
	s.present(ctx, items)
	return items[0], nil
}
func (s *ActivityService) Catalog(ctx context.Context, actor models.StaffProfile) (models.ActivityCatalog, error) {
	if !canBrowse(actor) {
		return models.ActivityCatalog{}, ErrForbidden
	}
	return s.repository.Catalog(ctx)
}
func (s *ActivityService) Inbox(ctx context.Context, actor models.StaffProfile, before int64, limit int) (models.NotificationInbox, error) {
	if !canBrowse(actor) {
		return models.NotificationInbox{}, ErrForbidden
	}
	if limit == 0 {
		limit = 20
	}
	if before < 0 || limit < 1 || limit > 50 {
		return models.NotificationInbox{}, ErrInvalidFilter
	}
	p, err := s.repository.Inbox(ctx, actor.ID, before, limit)
	if err != nil {
		return p, err
	}
	s.present(ctx, p.Items)
	return p, nil
}
func (s *ActivityService) Settings(ctx context.Context, actor models.StaffProfile) (models.NotificationSettings, error) {
	if !canBrowse(actor) {
		return models.NotificationSettings{}, ErrForbidden
	}
	return s.repository.Settings(ctx, actor.ID)
}
func (s *ActivityService) SaveSettings(ctx context.Context, actor models.StaffProfile, c models.NotificationChanges) (models.NotificationSettings, error) {
	if !canBrowse(actor) {
		return models.NotificationSettings{}, ErrForbidden
	}
	if c.Revision <= 0 {
		return models.NotificationSettings{}, ErrConflict
	}
	valid := func(v string) bool { return v == "all" || v == "related" || v == "none" }
	if !valid(c.DefaultScope) || len(c.Overrides) > 500 {
		return models.NotificationSettings{}, &ValidationError{map[string]string{"_form": "Choose valid notification scopes."}}
	}
	for key, v := range c.Overrides {
		if len(key) > 64 || (v != nil && !valid(*v)) {
			return models.NotificationSettings{}, &ValidationError{map[string]string{"_form": "Choose valid notification scopes."}}
		}
	}
	return s.repository.SaveSettings(ctx, actor.ID, c)
}
func (s *ActivityService) MarkRead(ctx context.Context, actor models.StaffProfile, ids []int64, through int64) (int64, error) {
	if !canBrowse(actor) {
		return 0, ErrForbidden
	}
	if len(ids) > 100 || through < 0 {
		return 0, ErrInvalidFilter
	}
	seen := map[int64]bool{}
	unique := []int64{}
	for _, id := range ids {
		if id <= 0 {
			return 0, ErrInvalidFilter
		}
		if !seen[id] {
			seen[id] = true
			unique = append(unique, id)
		}
	}
	return s.repository.MarkRead(ctx, actor.ID, unique, through)
}
func (s *ActivityService) Share(ctx context.Context, actor models.StaffProfile, id int64, users []int64) error {
	if !canBrowse(actor) {
		return ErrForbidden
	}
	if id <= 0 || len(users) == 0 || len(users) > 30 {
		return ErrInvalidFilter
	}
	for _, id := range users {
		if id <= 0 || id == actor.ID {
			return ErrInvalidFilter
		}
	}
	return s.repository.Share(ctx, actor.ID, id, users)
}
func (s *ActivityService) Users(ctx context.Context, actor models.StaffProfile) ([]models.ActivityUser, error) {
	if !canBrowse(actor) {
		return nil, ErrForbidden
	}
	return s.repository.Users(ctx)
}

func (s *ActivityService) Counts(ctx context.Context, actor models.StaffProfile) (models.NotificationInbox, error) {
	if !canBrowse(actor) {
		return models.NotificationInbox{}, ErrForbidden
	}
	return s.repository.Counts(ctx, actor.ID)
}
