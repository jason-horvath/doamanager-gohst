package services

import (
	"context"
	"errors"
	"gohst/app/commercial"
	"gohst/app/models"
	"strings"
	"unicode/utf8"
)

type CommercialRepository interface {
	Workspace(context.Context, models.StaffProfile, int64, int) (commercial.Workspace, error)
	Options(context.Context, models.StaffProfile, int64, string, string, int64) ([]commercial.Option, error)
	Command(context.Context, models.StaffProfile, int64, commercial.Command) (commercial.Response, error)
	Version(context.Context, models.StaffProfile, int64, int) (commercial.Version, error)
}
type CommercialService struct{ repo CommercialRepository }

func NewCommercialService(r CommercialRepository) *CommercialService { return &CommercialService{r} }
func (s *CommercialService) Workspace(ctx context.Context, a models.StaffProfile, c int64, page int) (commercial.Workspace, error) {
	if !canBrowse(a) {
		return commercial.Workspace{}, ErrForbidden
	}
	if c <= 0 {
		return commercial.Workspace{}, ErrNotFound
	}
	if page < 1 || page > 100000 {
		return commercial.Workspace{}, ErrInvalidFilter
	}
	d, e := s.repo.Workspace(ctx, a, c, page)
	return d, notFound(e)
}
func (s *CommercialService) Options(ctx context.Context, a models.StaffProfile, c int64, kind, q string, owner int64) ([]commercial.Option, error) {
	if !canBrowse(a) {
		return nil, ErrForbidden
	}
	q = strings.TrimSpace(q)
	if c <= 0 || owner < 0 || len(q) > 160 || !utf8.ValidString(q) || strings.ContainsRune(q, 0) {
		return nil, ErrInvalidFilter
	}
	valid := false
	for _, f := range commercial.Fields {
		if f.Lookup == kind {
			valid = true
		}
	}
	if kind == "market" || kind == "audience" || kind == "lost_reason" {
		valid = true
	}
	if !valid {
		return nil, ErrInvalidFilter
	}
	v, e := s.repo.Options(ctx, a, c, kind, q, owner)
	return v, notFound(e)
}
func (s *CommercialService) Command(ctx context.Context, a models.StaffProfile, c int64, cmd commercial.Command) (commercial.Response, error) {
	if !canBrowse(a) {
		return commercial.Response{}, ErrForbidden
	}
	if c <= 0 {
		return commercial.Response{}, ErrNotFound
	}
	// Changed fields are normalized after the repository loads the trusted current
	// values. This permits retaining malformed historical values without granting
	// permission to select them anew.
	envelope := cmd
	envelope.Fields = nil
	envelope.Markets = nil
	envelope.Audiences = nil
	envelope.NewBuyer = nil
	envelope.NewProduct = nil
	if _, e := commercial.Normalize(envelope); e != nil {
		return commercial.Response{}, commercialError(e)
	}
	d, e := s.repo.Command(ctx, a, c, cmd)
	return d, commercialError(notFound(e))
}
func (s *CommercialService) Version(ctx context.Context, a models.StaffProfile, c int64, n int) (commercial.Version, error) {
	if !canBrowse(a) {
		return commercial.Version{}, ErrForbidden
	}
	if c <= 0 || n <= 0 {
		return commercial.Version{}, ErrNotFound
	}
	v, e := s.repo.Version(ctx, a, c, n)
	return v, notFound(e)
}
func commercialError(e error) error {
	var invalid *commercial.Invalid
	if errors.As(e, &invalid) {
		return &ValidationError{Fields: invalid.Fields}
	}
	return e
}
