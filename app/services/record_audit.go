package services

import (
	"context"
	"encoding/json"
	"gohst/app/models"
	"strings"
)

type AuditRepository interface {
	List(context.Context, models.AuditFilter) (models.AuditPage, error)
	Event(context.Context, int64) (models.RecordAuditEvent, error)
	RecordAction(context.Context, models.AuditAction) error
}
type AuditService struct{ repo AuditRepository }

func NewAuditService(r AuditRepository) *AuditService { return &AuditService{r} }
func validateAuditActor(a models.StaffProfile) error {
	if a.ID <= 0 || a.Role != "admin" {
		return ErrForbidden
	}
	return nil
}
func (s *AuditService) List(ctx context.Context, a models.StaffProfile, f models.AuditFilter) (models.AuditPage, error) {
	if e := validateAuditActor(a); e != nil {
		return models.AuditPage{}, e
	}
	if f.View == "" {
		f.View = "changes"
	}
	if f.View != "changes" && f.View != "actions" || f.DocumentID < 0 || f.BeforeID < 0 || f.ActorID < 0 || f.CampaignID < 0 || len(f.Relation) > 100 || len(f.Key) > 2048 || len(f.Action) > 40 || len(f.RequestID) > 128 {
		return models.AuditPage{}, ErrInvalidFilter
	}
	if len(f.Key) > 0 {
		var k map[string]json.RawMessage
		if f.Relation == "" || json.Unmarshal(f.Key, &k) != nil || len(k) == 0 {
			return models.AuditPage{}, ErrInvalidFilter
		}
		for _, v := range k {
			if len(v) == 0 || v[0] == '{' || v[0] == '[' || string(v) == "null" {
				return models.AuditPage{}, ErrInvalidFilter
			}
		}
	}
	if f.From != nil && f.Until != nil && !f.Until.After(*f.From) {
		return models.AuditPage{}, ErrInvalidFilter
	}
	f.Action = strings.TrimSpace(f.Action)
	return s.repo.List(ctx, f)
}
func (s *AuditService) Event(ctx context.Context, a models.StaffProfile, id int64) (models.RecordAuditEvent, error) {
	if e := validateAuditActor(a); e != nil {
		return models.RecordAuditEvent{}, e
	}
	if id <= 0 {
		return models.RecordAuditEvent{}, ErrInvalidFilter
	}
	return s.repo.Event(ctx, id)
}

// RecordAction accepts only server-authenticated attribution supplied by the request middleware.
func (s *AuditService) RecordAction(ctx context.Context, a models.AuditAction) error {
	return s.repo.RecordAction(ctx, a)
}
