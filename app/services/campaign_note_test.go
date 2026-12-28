package services

import (
	"context"
	"errors"
	"gohst/app/models"
	"strings"
	"testing"
)

func TestNotesPolicyBeforeRepository(t *testing.T) {
	s := NewNoteService(nil)
	ctx := context.Background()
	for _, actor := range []models.StaffProfile{{}, {ID: 1, Role: "vendor"}, {ID: 2, Role: "staff"}} {
		if _, err := s.List(ctx, actor, 1, models.NoteFilter{}); !errors.Is(err, ErrForbidden) {
			t.Fatal("list policy bypass")
		}
		if _, err := s.Get(ctx, actor, 1, 1); !errors.Is(err, ErrForbidden) {
			t.Fatal("get policy bypass")
		}
		if _, err := s.History(ctx, actor, 1, 1, 1); !errors.Is(err, ErrForbidden) {
			t.Fatal("history policy bypass")
		}
		for _, action := range []string{"created", "updated", "deleted", "restored"} {
			if _, err := s.Change(ctx, actor, 1, 1, action, models.NoteChange{}); !errors.Is(err, ErrForbidden) {
				t.Fatal("mutation policy bypass")
			}
		}
	}
	actor := models.StaffProfile{ID: 1, Role: "admin"}
	for _, f := range []models.NoteFilter{{State: "active"}, {Sort: "body DESC"}, {Page: -1}, {PageSize: 500}, {Query: "\x00"}} {
		if _, err := s.List(ctx, actor, 1, f); !errors.Is(err, ErrInvalidFilter) {
			t.Fatal("invalid note filter accepted")
		}
	}
	for _, body := range []string{"", "<p>&nbsp;</p>", strings.Repeat("a", 100001), "\x00", string([]byte{255})} {
		if _, err := s.Change(ctx, actor, 1, 0, "created", models.NoteChange{Body: body, RequestKey: strings.Repeat("a", 32)}); err == nil {
			t.Fatal("invalid note accepted")
		}
	}
}
