package services

import (
	"context"
	"fmt"
	"gohst/app/models"
)

type ContractArtifactRepository interface {
	Artifact(context.Context, models.StaffProfile, int64, string, int64, int64, string, bool) (models.FlightAsset, error)
	SaveArtifact(context.Context, models.StaffProfile, int64, string, int64, int64, string, models.FlightAsset) (models.FlightAsset, error)
}

func (s *ContractService) Artifact(ctx context.Context, a models.StaffProfile, campaign int64, kind string, id, revision int64, format string, vendor bool) (models.FlightAsset, error) {
	if kind != "vendor" && kind != "agency" {
		return models.FlightAsset{}, ErrNotFound
	}
	if format != "both" && format != "vendor" && format != "internal" {
		return models.FlightAsset{}, ErrInvalidFilter
	}
	if a.Role == "vendor" && format != "vendor" {
		return models.FlightAsset{}, ErrForbidden
	}
	r, ok := s.repository.(ContractArtifactRepository)
	if !ok {
		return models.FlightAsset{}, ErrNotFound
	}
	if (!vendor && !canBrowse(a)) || (vendor && a.Role != "vendor") {
		return models.FlightAsset{}, ErrForbidden
	}
	v, e := r.Artifact(ctx, a, campaign, kind, id, revision, format, vendor)
	return v, notFound(e)
}
func (s *ContractService) SaveArtifact(ctx context.Context, a models.StaffProfile, campaign int64, kind string, id, revision int64, format string, v models.FlightAsset) (models.FlightAsset, error) {
	if kind != "vendor" && kind != "agency" {
		return models.FlightAsset{}, ErrNotFound
	}
	if format != "both" && format != "vendor" && format != "internal" {
		return models.FlightAsset{}, ErrInvalidFilter
	}
	if a.Role == "vendor" && format != "vendor" {
		return models.FlightAsset{}, ErrForbidden
	}
	r, ok := s.repository.(ContractArtifactRepository)
	if !ok {
		return v, ErrNotFound
	}
	if a.Role != "admin" && a.Role != "vendor" {
		return v, ErrForbidden
	}
	if v.MIME != "application/pdf" {
		return v, ErrInvalidFilter
	}
	result, e := r.SaveArtifact(ctx, a, campaign, kind, id, revision, format, v)
	return result, notFound(e)
}

// ContractVersion projects state and signature evidence at a recorded revision.
// Facts are immutable; later commands and signatures must not enter older PDFs.
func ContractVersion(d models.CampaignContracts, revision int64) (models.CampaignContracts, error) {
	if revision <= 0 {
		revision = d.Detail.Revision
	}
	if revision > d.Detail.Revision {
		return d, ErrNotFound
	}
	events := []models.ContractEvent{}
	phase := "draft"
	if d.Detail.LegacyID != nil {
		phase = "legacy"
	}
	found := revision == 1
	for _, e := range d.History {
		if e.Revision > revision {
			continue
		}
		events = append(events, e)
		if e.Revision == revision {
			found = true
		}
		switch e.Action {
		case "draft":
			phase = "draft"
		case "issue":
			phase = "issued"
		case "vendor-sign", "external-sign":
			phase = "executed"
		case "cancel", "withdraw":
			phase = "cancelled"
		case "superseded":
			phase = "superseded"
		}
	}
	if !found {
		return d, fmt.Errorf("%w: agreement revision", ErrNotFound)
	}
	d.History = events
	d.Detail.Phase = phase
	d.Detail.Revision = revision
	return d, nil
}
