package services

import (
	"context"
	"database/sql"
	"errors"
	"gohst/app/models"
	"gohst/internal/utils"
	"testing"
)

type accountFixture struct {
	account models.StaffAccount
	err     error
	lookup  string
}

func (f *accountFixture) FindByEmail(_ context.Context, email string) (models.StaffAccount, error) {
	f.lookup = email
	return f.account, f.err
}
func (f *accountFixture) FindByID(_ context.Context, _ int64) (models.StaffAccount, error) {
	return f.account, f.err
}
func TestAccountPolicy(t *testing.T) {
	hash, err := utils.HashPassword("fixture-password-long-enough")
	if err != nil {
		t.Fatal(err)
	}
	repo := &accountFixture{account: models.StaffAccount{ID: 42, Email: "staff@example.test", PasswordHash: hash, Active: true, Role: "admin"}}
	service, err := NewAccountService(repo)
	if err != nil {
		t.Fatal(err)
	}
	p, err := service.Authenticate(context.Background(), " Staff@Example.Test ", "fixture-password-long-enough")
	if err != nil || p.ID != 42 || repo.lookup != "staff@example.test" {
		t.Fatalf("normalized login: profile=%+v err=%v", p, err)
	}
	repo.account.Active = false
	if _, err := service.Authenticate(context.Background(), "staff@example.test", "fixture-password-long-enough"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatal("inactive login allowed")
	}
	if _, err := service.Profile(context.Background(), 42); !errors.Is(err, ErrAccountInactive) {
		t.Fatal("revoked account profile allowed")
	}
	repo.err = sql.ErrNoRows
	if _, err := service.Authenticate(context.Background(), "missing@example.test", "fixture-password-long-enough"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatal("missing account disclosed")
	}
	repo.err = errors.New("connection unavailable")
	if _, err := service.Authenticate(context.Background(), "staff@example.test", "fixture-password-long-enough"); errors.Is(err, ErrInvalidCredentials) || err == nil {
		t.Fatal("infrastructure error hidden as credential failure")
	}
}
