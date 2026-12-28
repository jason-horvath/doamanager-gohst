package services

import (
	"context"
	"gohst/app/grid"
)

// A replaceable adviser receives only the expressly reviewed sample, not files,
// private keys, inventory write access or permission to approve its decisions.
type GridAdvice struct {
	Mappings []grid.Mapping `json:"mappings"`
	Aliases  []grid.Alias   `json:"aliases"`
}
type GridAdvisor interface {
	Ready() bool
	Suggest(context.Context, grid.Sheet, grid.Sheet) (GridAdvice, error)
}

func (s *CampaignGridService) WithAdvisor(a GridAdvisor) *CampaignGridService {
	s.advisor = a
	return s
}
