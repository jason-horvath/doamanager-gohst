package services

import (
	"context"
	"encoding/csv"
	"errors"
	"gohst/app/billing"
	"gohst/app/models"
	"strings"
	"testing"
	"time"
)

type billingFixtureRepo struct {
	input models.BillingInput
	calls int
}

func (r *billingFixtureRepo) Input(_ context.Context, _ models.StaffProfile, _ int64, _ int64) (models.BillingInput, error) {
	r.calls++
	return r.input, nil
}
func TestBillingProjectionAndExports(t *testing.T) {
	now := time.Now()
	r := &billingFixtureRepo{input: models.BillingInput{FlightImportedAt: &now, ContractImportedAt: &now, Source: billing.Input{CampaignID: 1, BillingType: 1, Stage: 2, Flights: []billing.Flight{{ID: 1, Billable: true, Start: "2027-01-01", End: "2027-02-25", Periods: "2"}}}}}
	for i := int64(1); i <= 31; i++ {
		r.input.Source.Lines = append(r.input.Source.Lines, billing.Line{ID: i, Kind: "assignment", FlightID: 1, BoardID: i, Selected: true, Unit: "=unsafe", Rate: "1.005", Spots: "1", Install: "0", Production: "0"})
	}
	s := NewCampaignBillingService(r)
	a := models.StaffProfile{ID: 1, Role: "admin"}
	ctx := context.Background()
	if _, e := s.Page(ctx, models.StaffProfile{Role: "vendor"}, 1, models.BillingFilter{}); !errors.Is(e, ErrForbidden) || r.calls != 0 {
		t.Fatal("permission must precede lookup", e)
	}
	d, e := s.Page(ctx, a, 1, models.BillingFilter{})
	if e != nil || d.Total != "62.62" || len(d.Rows) != 25 || d.RowTotal != 31 || len(d.Charges) != 50 || d.ChargeTotal != 62 || d.VisibleTotal != "50.50" {
		t.Fatal("incorrect total/page grain", d, e)
	}
	b, e := s.CSV(ctx, a, 1, models.BillingFilter{}, d.Fingerprint)
	if e != nil {
		t.Fatal(e)
	}
	reader := csv.NewReader(strings.NewReader(string(b)))
	reader.FieldsPerRecord = -1
	rows, e := reader.ReadAll()
	if e != nil || len(rows) != 65 || rows[1][6] != "'=unsafe" || rows[63][1] != "62.62" {
		t.Fatal("CSV incomplete or unsafe", len(rows), e)
	}
	second, e := s.Page(ctx, a, 1, models.BillingFilter{Page: 2, ChargePage: 2, From: "2027-01-29"})
	if e != nil || second.Total != "31.31" || len(second.Rows) != 6 || len(second.Charges) != 0 {
		t.Fatal("filters/pages", second, e)
	}
	r.input.Source.Lines[0].Revision++
	r.input.Source.Lines[0].Rate = "2"
	if _, e = s.CSV(ctx, a, 1, models.BillingFilter{}, d.Fingerprint); !errors.Is(e, ErrConflict) {
		t.Fatal("stale export accepted", e)
	}
	r.input.ContractImportedAt = nil
	d, e = s.Page(ctx, a, 1, models.BillingFilter{})
	if e != nil || d.Ready {
		t.Fatal("missing source treated as zero", d, e)
	}
}
func TestBillingUnknownsFiltersAndDiagnostics(t *testing.T) {
	now := time.Now()
	r := &billingFixtureRepo{input: models.BillingInput{FlightImportedAt: &now, ContractImportedAt: &now, Source: billing.Input{CampaignID: 1, BillingType: 1, Stage: 2, Flights: []billing.Flight{{ID: 1, Billable: true, Start: "invalid", End: "2027-01-01", Periods: "1"}}}}}
	for i := int64(1); i <= 61; i++ {
		r.input.Source.Lines = append(r.input.Source.Lines, billing.Line{ID: i, Kind: "assignment", FlightID: 1, BoardID: i, Selected: true, Rate: "", Spots: "1"})
	}
	s := NewCampaignBillingService(r)
	a := models.StaffProfile{ID: 1, Role: "admin"}
	d, e := s.Page(context.Background(), a, 1, models.BillingFilter{IssuePage: 2, From: "2027-01-01"})
	if e != nil || d.Unknown != 61 || d.IssueTotal != 61 || len(d.Issues) != 11 || d.Dates[0].Date != "Undated" {
		t.Fatal("unknown inputs vanished", d, e)
	}
	for _, f := range []models.BillingFilter{{From: "2027-02-30"}, {From: "2027-01-02", Until: "2027-01-01"}, {RowKey: "bad"}, {Page: -1}, {IssuePage: -1}, {FlightID: -1}} {
		if _, e := s.Page(context.Background(), a, 1, f); !errors.Is(e, ErrInvalidFilter) {
			t.Fatal("bad filter accepted", f, e)
		}
	}
	for _, v := range []string{"=1+1", "+cmd", "@function", "\tcmd", " =cmd", "\n=cmd"} {
		if numericCSV(v) != "'"+v {
			t.Fatal("unsafe raw numeric field", v)
		}
	}
	if numericCSV("-1.005") != "-1.005" {
		t.Fatal("signed decimal corrupted")
	}
}
