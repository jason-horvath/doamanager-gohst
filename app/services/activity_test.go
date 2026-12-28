package services

import (
	"context"
	"errors"
	"gohst/app/models"
	"testing"
)

func TestActivityPolicyAndInputValidationPrecedeStorage(t *testing.T) {
	s := NewActivityService(nil, nil)
	ctx := context.Background()
	for _, actor := range []models.StaffProfile{{}, {ID: 5, Role: "vendor"}, {ID: 5, Role: "staff"}} {
		if _, err := s.List(ctx, actor, models.ActivityFilter{}); !errors.Is(err, ErrForbidden) {
			t.Fatal("feed bypassed staff policy")
		}
		if _, err := s.Inbox(ctx, actor, 0, 20); !errors.Is(err, ErrForbidden) {
			t.Fatal("inbox bypassed staff policy")
		}
		if _, err := s.Settings(ctx, actor); !errors.Is(err, ErrForbidden) {
			t.Fatal("settings bypassed staff policy")
		}
		if err := s.Share(ctx, actor, 1, []int64{2}); !errors.Is(err, ErrForbidden) {
			t.Fatal("share bypassed staff policy")
		}
	}
	admin := models.StaffProfile{ID: 1, Role: "admin"}
	for _, f := range []models.ActivityFilter{{Limit: 51}, {BeforeID: -1}, {Date: "2026-02-30"}, {ActorType: "unknown"}, {Context: "unsafe"}} {
		if _, err := s.List(ctx, admin, f); !errors.Is(err, ErrInvalidFilter) {
			t.Fatal("invalid feed filter accepted")
		}
	}
	if _, err := s.SaveSettings(ctx, admin, models.NotificationChanges{}); !errors.Is(err, ErrConflict) {
		t.Fatal("missing settings revision accepted")
	}
	if _, err := s.SaveSettings(ctx, admin, models.NotificationChanges{Revision: 1, DefaultScope: "unknown"}); err == nil {
		t.Fatal("invalid scope accepted")
	}
	if _, err := s.MarkRead(ctx, admin, []int64{-1}, 0); !errors.Is(err, ErrInvalidFilter) {
		t.Fatal("invalid notification accepted")
	}
	if err := s.Share(ctx, admin, 1, []int64{1}); !errors.Is(err, ErrInvalidFilter) {
		t.Fatal("self share accepted")
	}
}
