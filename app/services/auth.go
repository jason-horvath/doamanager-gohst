package services

import (
	"context"
	"database/sql"
	"encoding/gob"
	"errors"
	"gohst/app/models"
	"gohst/internal/utils"
	"strings"
)

var ErrInvalidCredentials = errors.New("invalid credentials")
var ErrAccountInactive = errors.New("account unavailable")

type AccountRepository interface {
	FindByEmail(context.Context, string) (models.StaffAccount, error)
	FindByID(context.Context, int64) (models.StaffAccount, error)
}

// AccountService is shared by browser and API adapters. It owns account policy;
// transport/session writes stay with the HTTP adapter.
type AccountService struct {
	accounts  AccountRepository
	dummyHash string
}

func NewAccountService(accounts AccountRepository) (*AccountService, error) {
	dummy, err := utils.HashPassword("unavailable-account-verification")
	if err != nil {
		return nil, err
	}
	return &AccountService{accounts: accounts, dummyHash: dummy}, nil
}
func (s *AccountService) Authenticate(ctx context.Context, email, password string) (models.StaffProfile, error) {
	a, err := s.accounts.FindByEmail(ctx, strings.ToLower(strings.TrimSpace(email)))
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return models.StaffProfile{}, err
	}
	hash := a.PasswordHash
	if errors.Is(err, sql.ErrNoRows) {
		hash = s.dummyHash
	}
	valid, checkErr := utils.CheckPassword(password, hash)
	if err != nil || checkErr != nil || !valid || !a.Active {
		return models.StaffProfile{}, ErrInvalidCredentials
	}
	return profile(a), nil
}
func (s *AccountService) Profile(ctx context.Context, id int64) (models.StaffProfile, error) {
	a, err := s.accounts.FindByID(ctx, id)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && !a.Active) {
		return models.StaffProfile{}, ErrAccountInactive
	}
	if err != nil {
		return models.StaffProfile{}, err
	}
	return profile(a), nil
}
func profile(a models.StaffAccount) models.StaffProfile {
	return models.StaffProfile{ID: a.ID, FirstName: a.FirstName, LastName: a.LastName, Email: a.Email, Role: a.Role, AuthVersion: a.AuthVersion}
}

// AuthData holds identity only; active account state is rechecked by services.
type AuthData struct {
	AuthVersion int64
	UserID      int64
	Email       string
	Name        string
	Role        string
}

func init()                          { gob.Register(&AuthData{}) }
func (a *AuthData) Data() any        { return a }
func (a *AuthData) GetEmail() string { return a.Email }
func (a *AuthData) GetName() string  { return a.Name }
func (a *AuthData) RoleName() string { return a.Role }

func (s *AccountService) SessionProfile(ctx context.Context, id, version int64) (models.StaffProfile, error) {
	p, err := s.Profile(ctx, id)
	if err != nil {
		return p, err
	}
	if p.AuthVersion != version && !(version == 0 && p.AuthVersion == 1) {
		return models.StaffProfile{}, ErrAccountInactive
	}
	return p, nil
}
func AccountReturnPath(p models.StaffProfile, raw string) string {
	next := ReturnPath(raw)
	if p.Role == "vendor" && (next != "/portal" && !strings.HasPrefix(next, "/portal/")) {
		return "/portal/companies"
	}
	return next
}
