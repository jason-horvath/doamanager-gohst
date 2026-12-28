package services

import (
	"context"
	"gohst/app/activity"
	"gohst/app/models"
	"os"
)

func (s *ActivityService) present(ctx context.Context, events []models.ActivityEvent) {
	keys := []string{}
	seen := map[string]bool{}
	for _, e := range events {
		images, doc := activity.AssetKeys(e)
		if len(images) > 4 {
			images = images[:4]
		}
		for _, key := range append(images, doc) {
			if key != "" && !seen[key] {
				seen[key] = true
				keys = append(keys, key)
			}
		}
	}
	available := map[string]bool{}
	if s.assets != nil {
		available = s.assets.Available(ctx, keys)
	}
	for i := range events {
		activity.Present(&events[i], available)
	}
}
func (s *ActivityService) Asset(ctx context.Context, actor models.StaffProfile, eventID int64, index int, document bool) (ActivityAsset, ActivityAssetInfo, error) {
	if !canBrowse(actor) {
		return nil, ActivityAssetInfo{}, ErrForbidden
	}
	if eventID <= 0 {
		return nil, ActivityAssetInfo{}, ErrNotFound
	}
	e, err := s.repository.Event(ctx, eventID)
	if err != nil {
		return nil, ActivityAssetInfo{}, notFound(err)
	}
	images, doc := activity.AssetKeys(e)
	key := doc
	if !document {
		if index < 0 || index >= len(images) {
			return nil, ActivityAssetInfo{}, ErrNotFound
		}
		key = images[index]
	}
	if key == "" || s.assets == nil {
		return nil, ActivityAssetInfo{}, ErrNotFound
	}
	f, info, err := s.assets.Open(ctx, key)
	if os.IsNotExist(err) {
		err = ErrNotFound
	}
	return f, info, err
}
