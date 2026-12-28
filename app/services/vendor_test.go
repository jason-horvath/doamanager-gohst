package services

import (
	"context"
	"errors"
	"gohst/app/models"
	"testing"
)

func TestVendorAuthorizationAndPasswordBoundaries(t *testing.T) {
	s := NewVendorService(nil, nil, "http://localhost")
	ctx := context.Background()
	for _, p := range []models.StaffProfile{{}, {ID: 2, Role: "vendor"}, {ID: 2, Role: "staff"}} {
		if _, err := s.Issue(ctx, p, 1, models.VendorInviteChanges{ContactID: 2}); !errors.Is(err, ErrForbidden) {
			t.Fatal("non-admin invited company access")
		}
	}
	for _, p := range []models.StaffProfile{{}, {ID: 2, Role: "admin"}} {
		if _, err := s.Home(ctx, p, 1); !errors.Is(err, ErrForbidden) {
			t.Fatal("non-vendor entered company portal")
		}
	}
	if _, err := s.Accept(ctx, models.StaffProfile{}, models.VendorAcceptChanges{Token: "short"}); !errors.Is(err, ErrInvitationUnavailable) {
		t.Fatal("invalid bearer accepted")
	}
	for _, pair := range [][2]string{{"too-short", "too-short"}, {"long-password-for-account", "different"}} {
		if vendorPassword(pair[0], pair[1]) == nil {
			t.Fatal("password policy bypassed")
		}
	}
	if vendorPassword("long vendor passphrase", "long vendor passphrase") != nil {
		t.Fatal("valid passphrase rejected")
	}
}
func TestVendorDestinationRemainsInPortal(t *testing.T) {
	p := models.StaffProfile{Role: "vendor"}
	for _, path := range []string{"", "/dashboard", "/companies/3", "https://outside.invalid"} {
		if AccountReturnPath(p, path) != "/portal/companies" {
			t.Fatal("vendor default entered staff workspace")
		}
	}
	if AccountReturnPath(p, "/portal/companies/3") != "/portal/companies/3" {
		t.Fatal("company deep link discarded")
	}
}
func TestChangedAccountVersionRejectsOlderSessions(t *testing.T) {
	r := &accountFixture{account: models.StaffAccount{ID: 2, Active: true, Role: "vendor", AuthVersion: 2}}
	s, err := NewAccountService(r)
	if err != nil {
		t.Fatal(err)
	}
	for _, version := range []int64{0, 1} {
		if _, err = s.SessionProfile(context.Background(), 2, version); !errors.Is(err, ErrAccountInactive) {
			t.Fatal("old credential session survived version change")
		}
	}
	if _, err = s.SessionProfile(context.Background(), 2, 2); err != nil {
		t.Fatal(err)
	}
}
