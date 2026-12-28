package services

import (
	"context"
	"errors"
	"gohst/app/models"
	"strings"
	"testing"
)

func TestCampaignContactPolicyAndInputs(t *testing.T) {
	s := NewCampaignContactService(nil)
	ctx := context.Background()
	for _, a := range []models.StaffProfile{{}, {ID: 1, Role: "staff"}, {ID: 2, Role: "vendor"}} {
		if _, e := s.List(ctx, a, 1, models.CampaignContactFilter{}); !errors.Is(e, ErrForbidden) {
			t.Fatal("list policy bypass")
		}
		if _, e := s.Update(ctx, a, 1, models.CampaignContactChanges{}); !errors.Is(e, ErrForbidden) {
			t.Fatal("update policy bypass")
		}
		if _, e := s.Create(ctx, a, 1, models.CampaignContactCreate{}); !errors.Is(e, ErrForbidden) {
			t.Fatal("create policy bypass")
		}
		if _, e := s.Vendors(ctx, a, "", 0); !errors.Is(e, ErrForbidden) {
			t.Fatal("vendor lookup policy bypass")
		}
		if _, e := s.History(ctx, a, 1, 1); !errors.Is(e, ErrForbidden) {
			t.Fatal("history policy bypass")
		}
	}
	a := models.StaffProfile{ID: 1, Role: "admin"}
	for _, f := range []models.CampaignContactFilter{{Scope: "removed"}, {Page: -1}, {PageSize: 500}, {Query: "\x00"}} {
		if _, e := s.List(ctx, a, 1, f); !errors.Is(e, ErrInvalidFilter) {
			t.Fatal("invalid matrix filter accepted")
		}
	}
	for _, items := range [][]models.CampaignContactChange{{{ContactID: 1, Revision: -1}}, {{ContactID: 1}, {ContactID: 1}}} {
		if _, e := s.Update(ctx, a, 1, models.CampaignContactChanges{Items: items}); !errors.Is(e, ErrInvalidFilter) {
			t.Fatal("invalid matrix change accepted")
		}
	}
	for _, c := range []models.CampaignContactCreate{{}, {CompanyID: 1, FirstName: "Valid", Email: "not an email", RequestKey: strings.Repeat("a", 32)}, {CompanyID: 1, NewCompanyName: "Conflicting choice", FirstName: "Valid", Email: "v@example.invalid", RequestKey: strings.Repeat("a", 32)}} {
		if _, e := s.Create(ctx, a, 1, c); e == nil {
			t.Fatal("invalid contact create accepted")
		}
	}
}
