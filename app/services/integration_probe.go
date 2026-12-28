package services

import (
	"context"
	"gohst/app/integrationconfig"
	"gohst/app/models"
	"strconv"
	"strings"
	"time"
)

type IntegrationProbeRepository interface {
	Reserve(context.Context, models.StaffProfile, integrationconfig.ProbeCommand, string, string, int) (integrationconfig.ProbeReservation, error)
	Finish(context.Context, models.StaffProfile, int64, integrationconfig.ProbeResult) (integrationconfig.ProbeResult, error)
}
type IntegrationProbeGateway interface {
	Validate(string, map[string]string) error
	Run(context.Context, string, map[string]string) integrationconfig.ProbeResult
}
type IntegrationProbeService struct {
	settings *IntegrationSettingsService
	repo     IntegrationProbeRepository
	gateway  IntegrationProbeGateway
}

func NewIntegrationProbeService(s *IntegrationSettingsService, r IntegrationProbeRepository, g IntegrationProbeGateway) *IntegrationProbeService {
	return &IntegrationProbeService{s, r, g}
}

// Reuses Save validation and encryption against a private in-memory repository. No saved values are changed.
type draftSettingsRepository struct{ stored integrationconfig.Stored }

func (d *draftSettingsRepository) Load(context.Context) (integrationconfig.Stored, error) {
	return d.stored, nil
}
func (d *draftSettingsRepository) AdminLoad(context.Context, models.StaffProfile) (integrationconfig.Stored, error) {
	return d.stored, nil
}
func (d *draftSettingsRepository) Save(_ context.Context, _ models.StaffProfile, _ integrationconfig.Command, next integrationconfig.Stored, _ string, changed []string) (integrationconfig.Receipt, error) {
	next.Revision = d.stored.Revision
	d.stored = next
	return integrationconfig.Receipt{Revision: next.Revision, Changed: changed}, nil
}
func (s *IntegrationProbeService) resolve(ctx context.Context, a models.StaffProfile, cmd integrationconfig.ProbeCommand, spec integrationconfig.ProbeSpec) (map[string]string, map[string]string, error) {
	old, e := s.settings.repo.AdminLoad(ctx, a)
	if e != nil {
		return nil, nil, e
	}
	if old.Revision != cmd.Revision {
		return nil, nil, ErrConflict
	}
	allowed := map[string]bool{}
	for _, k := range spec.Keys {
		allowed[k] = true
	}
	filtered := integrationconfig.Command{RequestKey: cmd.RequestKey, Revision: cmd.Revision, Values: map[string]string{}, Secrets: map[string]string{}}
	definitions := map[string]integrationconfig.Definition{}
	for _, d := range integrationconfig.Definitions {
		definitions[d.Key] = d
	}
	for k, v := range cmd.Values {
		d, ok := definitions[k]
		if !ok || d.Secret {
			return nil, nil, ErrInvalidFilter
		}
		if allowed[k] {
			filtered.Values[k] = v
		}
	}
	for k, v := range cmd.Secrets {
		d, ok := definitions[k]
		if !ok || !d.Secret {
			return nil, nil, ErrInvalidFilter
		}
		if allowed[k] {
			filtered.Secrets[k] = v
		}
	}
	cleared := map[string]bool{}
	for _, k := range cmd.Clear {
		d, ok := definitions[k]
		if !ok || !d.Secret {
			return nil, nil, ErrInvalidFilter
		}
		if allowed[k] {
			filtered.Clear = append(filtered.Clear, k)
			cleared[k] = true
		}
	}
	memory := &draftSettingsRepository{stored: old}
	draft := NewIntegrationSettingsService(memory, s.settings.vault, s.settings.environment, s.settings.development)
	if _, e = draft.Save(ctx, a, filtered); e != nil {
		return nil, nil, e
	}
	values, _, e := draft.Snapshot(ctx, spec.Keys)
	if e != nil {
		return nil, nil, e
	}
	sources := map[string]string{}
	for _, k := range spec.Keys {
		d := definitions[k]
		switch {
		case s.settings.environment[d.Environment] != "":
			sources[k] = "deployment override"
		case cleared[k]:
			sources[k] = "cleared in form"
		case d.Secret && filtered.Secrets[k] != "":
			sources[k] = "entered in form"
		case !d.Secret && filtered.Values[k] != old.Values[k] && filtered.Values[k] != "":
			sources[k] = "entered in form"
		case values[k] == "":
			sources[k] = "not configured"
		default:
			sources[k] = "saved or installation default"
		}
	}
	return values, sources, nil
}
func (s *IntegrationProbeService) Test(ctx context.Context, a models.StaffProfile, cmd integrationconfig.ProbeCommand) (integrationconfig.ProbeResult, error) {
	if a.Role != "admin" {
		return integrationconfig.ProbeResult{}, ErrForbidden
	}
	spec, ok := integrationconfig.ProbeDefinition(cmd.Provider)
	if !ok || !noteRequestKey.MatchString(cmd.RequestKey) || cmd.Revision < 0 {
		return integrationconfig.ProbeResult{}, ErrInvalidFilter
	}
	if spec.Paid && !cmd.CostAcknowledged {
		return integrationconfig.ProbeResult{}, rfpProblem("Acknowledge possible provider charges and quota use before starting this sample test.")
	}
	values, sources, e := s.resolve(ctx, a, cmd, spec)
	if e != nil {
		return integrationconfig.ProbeResult{}, e
	}
	if e = s.gateway.Validate(cmd.Provider, values); e != nil {
		return integrationconfig.ProbeResult{}, rfpProblem(e.Error())
	}
	requestDigest := s.settings.Signature(cmd)
	configDigest := s.settings.Signature(values)
	quota := 1000
	if cmd.Provider == "geocodio" {
		quota = integrationProbeLimit(values["geocoding_daily_limit"])
	}
	reserved, e := s.repo.Reserve(ctx, a, cmd, requestDigest, configDigest, quota)
	if e != nil {
		return integrationconfig.ProbeResult{}, e
	}
	if reserved.Existing != nil {
		return *reserved.Existing, nil
	}
	start := time.Now()
	work, cancel := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
	defer cancel()
	result := s.gateway.Run(work, cmd.Provider, values)
	result.ID = reserved.ID
	result.Provider = cmd.Provider
	result.Sources = sources
	result.SettingsRevision = cmd.Revision
	result.DurationMS = time.Since(start).Milliseconds()
	result.CheckedAt = time.Now().UTC()
	if result.State == "" {
		result.State = "unknown"
	}
	if strings.TrimSpace(result.Summary) == "" {
		result.Summary = "The test did not establish a result. No automatic repeat was attempted."
	}
	finish, stop := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer stop()
	return s.repo.Finish(finish, a, reserved.ID, result)
}

func integrationProbeLimit(v string) int {
	n, e := strconv.Atoi(v)
	if e != nil || n < 1 || n > 100000 {
		return 1000
	}
	return n
}
