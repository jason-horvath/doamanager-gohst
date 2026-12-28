package services

import (
	"errors"
	"gohst/app/models"
	"math"
	"testing"
)

func TestCoverageFiltersAndCoordinateAccounting(t *testing.T) {
	admin := models.StaffProfile{ID: 1, Role: "admin"}
	for _, f := range []models.RFPCoverageFilter{{Page: -1}, {CompanyID: -1}, {MarketID: -1}, {State: "draft"}, {Query: "bad\x00query"}} {
		if _, e := coverageFilter(admin, 1, f); !errors.Is(e, ErrInvalidFilter) {
			t.Fatal("invalid coverage filter accepted", f, e)
		}
	}
	if _, e := coverageFilter(models.StaffProfile{Role: "vendor"}, 1, models.RFPCoverageFilter{}); !errors.Is(e, ErrForbidden) {
		t.Fatal("staff aggregation exposed")
	}
	f, e := coverageFilter(admin, 1, models.RFPCoverageFilter{})
	if e != nil || f.Page != 1 || f.State != "all" {
		t.Fatal(f, e)
	}
	ptr := func(v float64) *float64 { return &v }
	for _, v := range []struct {
		lat, lon *float64
		valid    bool
	}{{nil, ptr(1), false}, {ptr(0), ptr(0), false}, {ptr(0), ptr(12), true}, {ptr(12), ptr(0), true}, {ptr(90), ptr(180), true}, {ptr(91), ptr(12), false}, {ptr(math.NaN()), ptr(1), false}, {ptr(1), ptr(math.Inf(1)), false}} {
		if ValidCoverageCoordinate(v.lat, v.lon) != v.valid {
			t.Fatal("coordinate was invented or valid coordinate dropped", v)
		}
	}
}
