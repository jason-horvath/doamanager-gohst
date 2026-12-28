package services

import (
	"context"
	"errors"
	"gohst/app/models"
	"testing"
)

type captureCampaignRepository struct {
	filter models.CampaignFilter
	query  models.CampaignSectionQuery
}

func (r *captureCampaignRepository) List(_ context.Context, f models.CampaignFilter) (models.CampaignIndex, error) {
	r.filter = f
	return models.CampaignIndex{Filter: f}, nil
}
func (r *captureCampaignRepository) Workspace(_ context.Context, _ int64, q models.CampaignSectionQuery) (models.CampaignWorkspace, error) {
	r.query = q
	return models.CampaignWorkspace{Query: q}, nil
}
func TestCampaignPolicyBeforeRepository(t *testing.T) {
	s := NewCampaignService(nil)
	for _, actor := range []models.StaffProfile{{}, {ID: 1, Role: "vendor"}, {ID: 2, Role: "staff"}} {
		if _, err := s.List(context.Background(), actor, models.CampaignFilter{}); !errors.Is(err, ErrForbidden) {
			t.Fatal("list policy bypass")
		}
		if _, err := s.Workspace(context.Background(), actor, 1, models.CampaignSectionQuery{}); !errors.Is(err, ErrForbidden) {
			t.Fatal("workspace policy bypass")
		}
	}
}
func TestCampaignStatesKeepBusinessStatusSeparateFromDeletion(t *testing.T) {
	r := &captureCampaignRepository{}
	s := NewCampaignService(r)
	actor := models.StaffProfile{ID: 1, Role: "admin"}
	ctx := context.Background()
	if _, err := s.List(ctx, actor, models.CampaignFilter{StageID: 2}); err != nil || r.filter.RecordState != "current" || r.filter.StageID != 2 || r.filter.Page != 1 {
		t.Fatalf("won campaigns were conflated with deletion: %+v %v", r.filter, err)
	}
	if _, err := s.Workspace(ctx, actor, 1, models.CampaignSectionQuery{Section: "media", State: "removed"}); err != nil || r.query.State != "removed" {
		t.Fatal("removed media not preserved")
	}
	if _, err := s.Workspace(ctx, actor, 1, models.CampaignSectionQuery{Section: "media", State: "deleted"}); err != nil || r.query.State != "deleted" {
		t.Fatal("soft-deleted media not preserved")
	}
	for _, bad := range []models.CampaignFilter{{Page: -1}, {PageSize: 1000}, {StageID: -1}, {CompanyID: -1}, {RecordState: "inactive"}, {Query: string([]byte{0xff})}} {
		if _, err := s.List(ctx, actor, bad); !errors.Is(err, ErrInvalidFilter) {
			t.Fatalf("accepted filter %+v", bad)
		}
	}
	for _, bad := range []models.CampaignSectionQuery{{Section: "media", State: "active"}, {Section: "flights", State: "removed"}, {Section: "exclusions", State: "deleted"}} {
		if _, err := s.Workspace(ctx, actor, 1, bad); !errors.Is(err, ErrInvalidFilter) {
			t.Fatal("accepted invalid section state")
		}
	}
}

func (*captureCampaignRepository) UpdateBrief(context.Context, int64, int64, int64, map[string]string) error {
	return ErrConflict
}
func (*captureCampaignRepository) BriefHistory(_ context.Context, _ int64, page int) (models.AuditHistory, error) {
	return models.AuditHistory{Items: []models.AuditEvent{}, Page: page, PageSize: 50}, nil
}

func TestMarketScopeIsExplicitAndValidated(t *testing.T) {
	repo := &captureCampaignRepository{}
	s := NewCampaignService(repo)
	actor := models.StaffProfile{ID: 1, Role: "admin"}
	ctx := context.Background()
	zero := int64(0)
	negative := int64(-1)
	if _, err := s.Workspace(ctx, actor, 1, models.CampaignSectionQuery{Section: "media", MarketID: &zero}); err != nil || repo.query.MarketID == nil || *repo.query.MarketID != 0 {
		t.Fatal("unassigned market scope lost", err)
	}
	for _, q := range []models.CampaignSectionQuery{{Section: "media", MarketID: &negative}, {Section: "flights", MarketID: &zero}, {Section: "markets", State: "removed"}} {
		if _, err := s.Workspace(ctx, actor, 1, q); !errors.Is(err, ErrInvalidFilter) {
			t.Fatal("invalid market scope accepted")
		}
	}
	if _, err := s.Workspace(ctx, actor, 1, models.CampaignSectionQuery{Section: "markets"}); err != nil || repo.query.State != "selected" {
		t.Fatal("market default scope changed", err)
	}
}

func (*captureCampaignRepository) Formats(context.Context, models.StaffProfile, int64) (models.CampaignFormats, error) {
	return models.CampaignFormats{}, nil
}
func (*captureCampaignRepository) ChangeFormats(context.Context, models.StaffProfile, int64, models.CampaignFormatCommand) (models.CampaignFormats, error) {
	return models.CampaignFormats{}, nil
}
