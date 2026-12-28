package services

import (
	"context"
	"gohst/app/models"
	"gohst/app/richtext"
	"strings"
	"unicode/utf8"
)

// BriefFields is the editable presentation content, independent from commercial
// pricing, targeting identifiers and campaign lifecycle commands.
var BriefFields = []struct{ Key, Label string }{
	{"rfpSpecifics", "RFP specifics"}, {"campaignObjective", "Campaign objective"}, {"campaignGoal", "Campaign goal"}, {"targetAudienceDetails", "Target audience"}, {"reachGoals", "Reach goals"}, {"otherMedia", "Other media"}, {"restrictedMedia", "Restricted media"}, {"addedValueRequirement", "Added-value requirements"}, {"creativeDetails", "Creative details"}, {"specialNotes", "Special notes"}, {"specialInstructions", "Special instructions"}, {"additionalComments", "Additional comments"}, {"lostReason", "Lost reason"},
}

func (s *CampaignService) UpdateBrief(ctx context.Context, actor models.StaffProfile, id int64, change models.CampaignBriefChanges) (models.CampaignWorkspace, error) {
	if !canBrowse(actor) {
		return models.CampaignWorkspace{}, ErrForbidden
	}
	if change.Revision <= 0 {
		return models.CampaignWorkspace{}, ErrConflict
	}
	current, err := s.Workspace(ctx, actor, id, models.CampaignSectionQuery{})
	if err != nil {
		return current, err
	}
	if current.Campaign.RowStatus != 1 {
		return current, ErrDeleted
	}
	if current.BriefRevision != change.Revision {
		return current, ErrConflict
	}
	allowed := map[string]bool{}
	for _, field := range BriefFields {
		allowed[field.Key] = true
	}
	fields := map[string]string{}
	invalid := map[string]string{}
	for key, value := range change.Fields {
		if !allowed[key] {
			return current, ErrInvalidFilter
		}
		if value == current.Brief[key] {
			continue
		}
		if len(value) > 100000 || !utf8.ValidString(value) || strings.ContainsRune(value, '\x00') {
			invalid[key] = "Keep this field within 100,000 bytes of valid text."
			continue
		}
		fields[key] = richtext.CleanHTML(value)
	}
	if len(invalid) > 0 {
		return current, &ValidationError{invalid}
	}
	if err = s.repository.UpdateBrief(ctx, id, change.Revision, actor.ID, fields); err != nil {
		return current, notFound(err)
	}
	return s.Workspace(ctx, actor, id, models.CampaignSectionQuery{})
}
func (s *CampaignService) BriefHistory(ctx context.Context, actor models.StaffProfile, id int64, page int) (models.AuditHistory, error) {
	if !canBrowse(actor) {
		return models.AuditHistory{}, ErrForbidden
	}
	if id <= 0 {
		return models.AuditHistory{}, ErrNotFound
	}
	if page < 1 || page > 1000000 {
		return models.AuditHistory{}, ErrInvalidFilter
	}
	return s.repository.BriefHistory(ctx, id, page)
}
