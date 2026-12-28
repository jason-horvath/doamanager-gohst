package services

import (
	"context"
	"errors"
	"gohst/app/models"
	"testing"
)

func TestDirectoryFilterBounds(t *testing.T) {
	f, err := NormalizeDirectoryFilter(models.DirectoryFilter{Query: "  Main Street  ", State: " ny "})
	if err != nil || f.Query != "Main Street" || f.State != "NY" || f.Page != 1 || f.PageSize != 25 || f.Status != "active" || f.RecordState != "current" {
		t.Fatalf("invalid defaults: %+v %v", f, err)
	}
	for _, bad := range []models.DirectoryFilter{{Page: -1}, {Page: 1000001}, {PageSize: 10000}, {Status: "deleted OR 1=1"}, {CompanyID: -1}, {RecordState: "inactive"}, {TypeID: -1}} {
		if _, err := NormalizeDirectoryFilter(bad); !errors.Is(err, ErrInvalidFilter) {
			t.Errorf("accepted invalid filter %+v", bad)
		}
	}
}
func TestDirectoryRejectsExternalOrUnscopedActorsBeforeRepositoryAccess(t *testing.T) {
	service := NewDirectoryService(nil)
	for _, actor := range []models.StaffProfile{{}, {ID: 1, Role: "vendor"}, {ID: 2, Role: "staff"}, {ID: 0, Role: "admin"}} {
		if _, err := service.Inventory(context.Background(), actor, models.DirectoryFilter{}); !errors.Is(err, ErrForbidden) {
			t.Fatalf("accepted actor %+v", actor)
		}
		if _, err := service.Company(context.Background(), actor, 1); !errors.Is(err, ErrForbidden) {
			t.Fatal("company lookup bypassed policy")
		}
		if _, err := service.Stats(context.Background(), actor); !errors.Is(err, ErrForbidden) {
			t.Fatal("stats bypassed policy")
		}
	}
}
