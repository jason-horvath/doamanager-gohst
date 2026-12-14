package issuance

import (
	"encoding/json"
	"gohst/app/billing"
	"gohst/app/billingprep"
	"gohst/app/models"
	"testing"
	"time"
)

func inputFixture() Input {
	now := time.Now()
	co := Connection{Realm: "999", Environment: "sandbox", Company: "Fixture", Signature: "fixture", Ready: true}
	return Input{Connection: co, Mapping: Mapping{Namespace: co.Namespace(), CustomerCompanyID: 2, Customer: "600", Vendors: map[int64]string{1: "701"}, GenericItem: "503", StaticItem: "501", DigitalItem: "502", InstallItem: "504", ProductionItem: "505", MediaAccount: "601", ProductionAccount: "602"}, Claims: map[string]int64{}, PriorInvoices: map[string][]string{}, Preparation: billingprep.Input{SnapshotID: 1, Agency: billingprep.Agency{ID: 2, Name: "Buyer", BillingPreference: "STANDARD"}, Profile: billingprep.Profile{Mode: "custom", Template: "Static invoice memo"}, Billing: models.BillingInput{Campaign: models.Campaign{ID: 1, AgencyID: 2, AgencyName: "Buyer", ClientName: "Advertiser", StageID: 2}, FlightImportedAt: &now, ContractImportedAt: &now, Source: billing.Input{CampaignID: 1, Stage: 2, BillingType: 1, Flights: []billing.Flight{{ID: 1, Start: "2027-01-01", End: "2027-02-11", Periods: "1.5", Billable: true}}, Lines: []billing.Line{{Kind: "assignment", ID: 10, FlightID: 1, BoardID: 7, VendorID: 1, Vendor: "Vendor", Unit: "V-7", Rate: "100", Spots: "1", Install: "10", Production: "5", VendorRate: "70", VendorSpots: "1", VendorInstall: "4", VendorProduction: "6", Selected: true, Digital: "0"}}}}}}
}
func TestInvoiceVendorGroupingAndFrozenFinancialIdentity(t *testing.T) {
	in := inputFixture()
	p, e := Build(in, Query{})
	if e != nil {
		t.Fatal(e)
	}
	if p.GroupCount != 4 {
		t.Fatal("Invoice/bill date groups", p.GroupCount)
	}
	totals := map[string][]string{}
	for _, g := range p.All {
		if len(g.Issues) > 0 {
			t.Fatal(g.Issues)
		}
		totals[g.Kind] = append(totals[g.Kind], g.Total)
	}
	if totals["invoice"][0] != "115.00" || totals["invoice"][1] != "50.00" || totals["bill"][0] != "80.00" || totals["bill"][1] != "35.00" {
		t.Fatal(totals)
	}
	g := p.All[0]
	payload := Payload(g, "DOA-I-1", "DOA unique marker", in.Mapping)
	d := Document{Kind: g.Kind, Number: "DOA-I-1", Group: g, Payload: payload}
	entity, _ := Decode(payload)
	entity["Id"] = "123"
	entity["TotalAmt"] = json.Number(g.Total)
	if e = Match(d, entity); e != nil {
		t.Fatal(e)
	}
	entity["PrivateNote"] = "manual record with same amount"
	if Match(d, entity) == nil {
		t.Fatal("Number/amount-only recovery accepted")
	}
	entity["PrivateNote"] = "DOA unique marker"
	entity["TotalAmt"] = json.Number("115.01")
	if Match(d, entity) == nil {
		t.Fatal("Different total accepted")
	}
	entity["TotalAmt"] = json.Number(g.Total)
	Object(Array(entity["Line"])[0])["Amount"] = json.Number("999")
	if Match(d, entity) == nil {
		t.Fatal("Different line amount accepted")
	}
}
func TestClaimsSurviveDateEditsAndUnknownClientDoesNotHideVendorInstallments(t *testing.T) {
	in := inputFixture()
	p, e := Build(in, Query{})
	if e != nil {
		t.Fatal(e)
	}
	for _, g := range p.All {
		if g.Kind == "invoice" {
			for _, key := range g.Claims {
				in.Claims[key] = 1
			}
		}
	}
	in.Preparation.Billing.Source.Flights[0].Start = "2027-01-02"
	in.Preparation.Billing.Source.Flights[0].End = "2027-02-12"
	p, e = Build(in, Query{})
	if e != nil {
		t.Fatal(e)
	}
	for _, g := range p.All {
		if g.Kind == "invoice" {
			t.Fatal("A date edit reissued a claimed installment")
		}
	}
	in = inputFixture()
	in.Preparation.Billing.Source.Lines[0].Rate = ""
	p, e = Build(in, Query{})
	if e != nil {
		t.Fatal(e)
	}
	bills := 0
	for _, g := range p.All {
		if g.Kind == "bill" {
			bills++
			if len(g.Issues) > 0 {
				t.Fatal("Independent vendor price was hidden by missing client pricing", g.Issues)
			}
		}
	}
	if bills != 2 {
		t.Fatal("Vendor installment dates lost", bills)
	}
}
func TestTypedCodesAndZeroNegativeLegacyGuards(t *testing.T) {
	in := inputFixture()
	in.Preparation.Profile.Columns = []int64{1, 2}
	in.Preparation.Catalog = []billingprep.CodeType{{ID: 1, Active: true}, {ID: 2, Active: true}}
	second := in.Preparation.Billing.Source.Lines[0]
	second.ID = 11
	in.Preparation.Billing.Source.Lines = append(in.Preparation.Billing.Source.Lines, second)
	prep, e := billingprep.Build(in.Preparation, billingprep.Query{})
	if e != nil {
		t.Fatal(e)
	}
	for _, row := range prep.All {
		a, b := "x_y", "z"
		if row.AssignmentID == 11 {
			a, b = "x", "y_z"
		}
		in.Preparation.Cells = append(in.Preparation.Cells, billingprep.NativeCell{RowKey: row.Key, Type: 1, Value: a}, billingprep.NativeCell{RowKey: row.Key, Type: 2, Value: b})
	}
	p, e := Build(in, Query{})
	if e != nil {
		t.Fatal(e)
	}
	invoices := 0
	for _, g := range p.All {
		if g.Kind == "invoice" {
			invoices++
		}
	}
	if invoices != 4 {
		t.Fatal("Underscore-delimited code collision merged different billing groups", invoices)
	}
	in = inputFixture()
	in.LegacyBlocked = true
	p, _ = Build(in, Query{})
	for _, g := range p.All {
		if len(g.Issues) == 0 {
			t.Fatal("Unresolved legacy export silently reissued")
		}
	}
	in = inputFixture()
	in.Preparation.Billing.Source.Lines[0].Rate = "-1"
	p, _ = Build(in, Query{})
	blocked := false
	for _, g := range p.All {
		if g.Kind == "invoice" && len(g.Issues) > 0 {
			blocked = true
		}
	}
	if !blocked {
		t.Fatal("Negative charge was clamped or issued as positive")
	}
}
