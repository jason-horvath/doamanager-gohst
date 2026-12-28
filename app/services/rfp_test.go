package services

import (
	"context"
	"gohst/app/models"
	"testing"
)

func TestRFPRatePeriodsUseExactDecimals(t *testing.T) {
	for _, tc := range []struct {
		period int
		want   string
	}{{1, "400.00"}, {2, "200.00"}, {3, "133.33"}, {4, "100.00"}, {11, "2800.00"}} {
		l := models.RFPLine{Available: 1, Rate: "100", RateType: tc.period, Start: "2026-11-01", End: "2026-11-30"}
		if e := NormalizeRFPLine(&l, true); e != nil || l.FourWeekRate != tc.want || l.Rate != "100.00" {
			t.Fatalf("period %d: %+v %v", tc.period, l, e)
		}
	}
	l := models.RFPLine{Available: 1, Rate: "1", MarketRate: "1000", Discount: "12.50", RateType: 2}
	if e := NormalizeRFPLine(&l, true); e != nil || l.Rate != "875.00" || l.FourWeekRate != "1750.00" {
		t.Fatal(l, e)
	}
}
func TestRFPValidationRejectsInvalidCommercialFacts(t *testing.T) {
	for _, l := range []models.RFPLine{{Available: 1, Rate: "0", RateType: 4}, {Available: 1, Rate: "NaN", RateType: 4}, {Available: 1, Rate: "-1", RateType: 4}, {Available: 1, Rate: "1.001", RateType: 4}, {Available: 3, Rate: "100", RateType: 4}, {Available: 1, Rate: "100", RateType: 99}, {Available: 1, Rate: "100", RateType: 4, Start: "2026-12-02", End: "2026-12-01"}, {Available: 1, Rate: "100", RateType: 4, Discount: "101"}} {
		if NormalizeRFPLine(&l, true) == nil {
			t.Fatalf("accepted invalid line %+v", l)
		}
	}
	draft := models.RFPLine{Available: 1, RateType: 4}
	if NormalizeRFPLine(&draft, false) != nil {
		t.Fatal("partial draft must be saveable")
	}
}
func TestRFPServicePoliciesBeforeRepository(t *testing.T) {
	s := NewRFPService(nil)
	ctx := context.Background()
	vendor := models.StaffProfile{ID: 2, Role: "vendor"}
	staff := models.StaffProfile{ID: 1, Role: "admin"}
	if _, e := s.Staff(ctx, vendor, 1, 0, "", 1); e != ErrForbidden {
		t.Fatal(e)
	}
	if _, e := s.Save(ctx, staff, 1, 1, models.RFPEdit{}); e != ErrForbidden {
		t.Fatal(e)
	}
	if _, e := s.Submit(ctx, vendor, 1, 1, models.RFPSubmit{Revision: 1}); e == nil {
		t.Fatal("uncertified submission accepted")
	}
	if _, e := s.Submit(ctx, vendor, 1, 1, models.RFPSubmit{Revision: 1, Confirmed: true, Decline: true}); e == nil {
		t.Fatal("decline without reason accepted")
	}
}
