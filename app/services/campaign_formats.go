package services

import (
	"context"
	"gohst/app/models"
	"sort"
	"strings"
	"unicode/utf8"
)

func (s *CampaignService) Formats(ctx context.Context, a models.StaffProfile, id int64) (models.CampaignFormats, error) {
	if !canBrowse(a) {
		return models.CampaignFormats{}, ErrForbidden
	}
	if id <= 0 {
		return models.CampaignFormats{}, ErrNotFound
	}
	d, e := s.repository.Formats(ctx, a, id)
	return d, notFound(e)
}
func NormalizeFormatCommand(c models.CampaignFormatCommand) (models.CampaignFormatCommand, error) {
	if c.Action != "preview" && c.Action != "save" {
		return c, ErrInvalidFilter
	}
	if c.Revision < 0 || len(c.Proof) != 64 || len(c.IDs) > 2000 {
		return c, ErrInvalidFilter
	}
	c.Reason = strings.TrimSpace(c.Reason)
	if !utf8.ValidString(c.Reason) || strings.ContainsRune(c.Reason, 0) || len(c.Reason) > 500 || c.Reason == "" {
		return c, &ValidationError{Fields: map[string]string{"reason": "Add a change reason of 1–500 bytes."}}
	}
	seen := map[int64]bool{}
	ids := []int64{}
	for _, id := range c.IDs {
		if id <= 0 {
			return c, ErrInvalidFilter
		}
		if !seen[id] {
			ids = append(ids, id)
			seen[id] = true
		}
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	c.IDs = ids
	return c, nil
}
func (s *CampaignService) ChangeFormats(ctx context.Context, a models.StaffProfile, id int64, c models.CampaignFormatCommand) (models.CampaignFormats, error) {
	if !canBrowse(a) {
		return models.CampaignFormats{}, ErrForbidden
	}
	if id <= 0 {
		return models.CampaignFormats{}, ErrNotFound
	}
	c, e := NormalizeFormatCommand(c)
	if e != nil {
		return models.CampaignFormats{}, e
	}
	d, e := s.repository.ChangeFormats(ctx, a, id, c)
	return d, notFound(e)
}
