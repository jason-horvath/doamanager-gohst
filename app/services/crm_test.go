package services

import (
	"context"
	"errors"
	"gohst/app/models"
	"testing"
)

func TestCRMRejectsUnprivilegedCommandsBeforePersistence(t *testing.T) {
	service := NewCRMService(nil)
	ctx := context.Background()
	for _, actor := range []models.StaffProfile{{}, {ID: 1, Role: "vendor"}, {ID: 1, Role: "staff"}} {
		if _, err := service.UpdateCompany(ctx, actor, 1, models.CompanyChanges{Revision: 1}); !errors.Is(err, ErrForbidden) {
			t.Fatal("company write bypassed policy")
		}
		if _, err := service.UpdateContact(ctx, actor, 1, models.ContactChanges{Revision: 1}); !errors.Is(err, ErrForbidden) {
			t.Fatal("contact write bypassed policy")
		}
		if _, err := service.SetCompanyDeleted(ctx, actor, 1, 1, true); !errors.Is(err, ErrForbidden) {
			t.Fatal("company deletion bypassed policy")
		}
		if _, err := service.SetContactDeleted(ctx, actor, 1, 1, false); !errors.Is(err, ErrForbidden) {
			t.Fatal("contact restore bypassed policy")
		}
		if _, err := service.History(ctx, actor, "company", 1, 1); !errors.Is(err, ErrForbidden) {
			t.Fatal("history bypassed policy")
		}
	}
	admin := models.StaffProfile{ID: 1, Role: "admin"}
	if _, err := service.UpdateCompany(ctx, admin, 1, models.CompanyChanges{}); !errors.Is(err, ErrConflict) {
		t.Fatal("missing revision accepted")
	}
}
