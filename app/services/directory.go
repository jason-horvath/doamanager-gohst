package services

import (
	"context"
	"database/sql"
	"errors"
	"gohst/app/models"
	"strings"
	"unicode/utf8"
)

var ErrForbidden = errors.New("access forbidden")
var ErrNotFound = errors.New("record not found")
var ErrInvalidFilter = errors.New("invalid directory filter")

type DirectoryRepository interface {
	Stats(context.Context) (models.DirectoryStats, error)
	Companies(context.Context, models.DirectoryFilter) (models.DirectoryList[models.Company], error)
	Company(context.Context, int64) (models.Company, error)
	Contacts(context.Context, models.DirectoryFilter) (models.DirectoryList[models.Contact], error)
	Contact(context.Context, int64) (models.Contact, error)
	Inventory(context.Context, models.DirectoryFilter) (models.DirectoryList[models.InventoryUnit], error)
	Unit(context.Context, int64) (models.InventoryUnit, error)
}
type DirectoryService struct{ repository DirectoryRepository }

func NewDirectoryService(repository DirectoryRepository) *DirectoryService {
	return &DirectoryService{repository: repository}
}

// The initial imported directory is restricted to administrators. More granular
// staff/company policies must be defined before opening access to other roles.
func canBrowse(actor models.StaffProfile) bool { return actor.ID > 0 && actor.Role == "admin" }
func NormalizeDirectoryFilter(f models.DirectoryFilter) (models.DirectoryFilter, error) {
	f.Query = strings.TrimSpace(f.Query)
	f.State = strings.ToUpper(strings.TrimSpace(f.State))
	if utf8.RuneCountInString(f.Query) > 120 || len(f.State) > 8 || f.Page < 0 || f.Page > 1000000 || f.CompanyID < 0 || f.TypeID < 0 || f.TypeID > 1000 {
		return f, ErrInvalidFilter
	}
	if f.RecordState == "" {
		f.RecordState = "current"
	}
	if f.RecordState != "current" && f.RecordState != "deleted" && f.RecordState != "all" {
		return f, ErrInvalidFilter
	}
	if f.Status == "" {
		f.Status = "active"
	}
	if f.Status != "active" && f.Status != "inactive" && f.Status != "all" {
		return f, ErrInvalidFilter
	}
	if f.Page == 0 {
		f.Page = 1
	}
	if f.PageSize == 0 {
		f.PageSize = 25
	}
	if f.PageSize != 25 && f.PageSize != 50 && f.PageSize != 100 {
		return f, ErrInvalidFilter
	}
	return f, nil
}
func (s *DirectoryService) Stats(ctx context.Context, actor models.StaffProfile) (models.DirectoryStats, error) {
	if !canBrowse(actor) {
		return models.DirectoryStats{}, ErrForbidden
	}
	return s.repository.Stats(ctx)
}
func (s *DirectoryService) Companies(ctx context.Context, actor models.StaffProfile, f models.DirectoryFilter) (models.DirectoryList[models.Company], error) {
	if !canBrowse(actor) {
		return models.DirectoryList[models.Company]{}, ErrForbidden
	}
	f, err := NormalizeDirectoryFilter(f)
	if err != nil {
		return models.DirectoryList[models.Company]{}, err
	}
	return s.repository.Companies(ctx, f)
}
func (s *DirectoryService) Contacts(ctx context.Context, actor models.StaffProfile, f models.DirectoryFilter) (models.DirectoryList[models.Contact], error) {
	if !canBrowse(actor) {
		return models.DirectoryList[models.Contact]{}, ErrForbidden
	}
	f, err := NormalizeDirectoryFilter(f)
	if err != nil {
		return models.DirectoryList[models.Contact]{}, err
	}
	return s.repository.Contacts(ctx, f)
}
func (s *DirectoryService) Inventory(ctx context.Context, actor models.StaffProfile, f models.DirectoryFilter) (models.DirectoryList[models.InventoryUnit], error) {
	if !canBrowse(actor) {
		return models.DirectoryList[models.InventoryUnit]{}, ErrForbidden
	}
	f, err := NormalizeDirectoryFilter(f)
	if err != nil {
		return models.DirectoryList[models.InventoryUnit]{}, err
	}
	return s.repository.Inventory(ctx, f)
}
func notFound(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	return err
}
func (s *DirectoryService) Company(ctx context.Context, actor models.StaffProfile, id int64) (models.Company, error) {
	if !canBrowse(actor) {
		return models.Company{}, ErrForbidden
	}
	if id <= 0 {
		return models.Company{}, ErrNotFound
	}
	item, err := s.repository.Company(ctx, id)
	return item, notFound(err)
}
func (s *DirectoryService) Contact(ctx context.Context, actor models.StaffProfile, id int64) (models.Contact, error) {
	if !canBrowse(actor) {
		return models.Contact{}, ErrForbidden
	}
	if id <= 0 {
		return models.Contact{}, ErrNotFound
	}
	item, err := s.repository.Contact(ctx, id)
	return item, notFound(err)
}
func (s *DirectoryService) Unit(ctx context.Context, actor models.StaffProfile, id int64) (models.InventoryUnit, error) {
	if !canBrowse(actor) {
		return models.InventoryUnit{}, ErrForbidden
	}
	if id <= 0 {
		return models.InventoryUnit{}, ErrNotFound
	}
	item, err := s.repository.Unit(ctx, id)
	return item, notFound(err)
}
