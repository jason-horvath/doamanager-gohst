package services

import (
	"context"
	"gohst/app/models"
	"io"
)

// Storage is a consumer-owned port. Local bytes can be replaced by object
// storage without moving campaign policy into a provider SDK.
type FlightFiles interface {
	Put(context.Context, string, io.Reader) (models.FlightAsset, error)
	Open(context.Context, string) (ActivityAsset, ActivityAssetInfo, error)
}

func (s *FlightService) AddAsset(ctx context.Context, a models.StaffProfile, campaign int64, asset models.FlightAsset) (models.FlightAsset, error) {
	if !canBrowse(a) {
		return asset, ErrForbidden
	}
	if campaign <= 0 {
		return asset, ErrNotFound
	}
	return s.repository.AddAsset(ctx, campaign, a.ID, asset)
}
func (s *FlightService) Asset(ctx context.Context, a models.StaffProfile, campaign, id int64) (models.FlightAsset, error) {
	if !canBrowse(a) {
		return models.FlightAsset{}, ErrForbidden
	}
	v, e := s.repository.Asset(ctx, campaign, id)
	return v, notFound(e)
}
func (s *FlightService) File(ctx context.Context, a models.StaffProfile, campaign, flight int64, kind string, id int64) (string, error) {
	if !canBrowse(a) {
		return "", ErrForbidden
	}
	v, e := s.repository.LegacyAsset(ctx, campaign, flight, kind, id)
	return v, notFound(e)
}
