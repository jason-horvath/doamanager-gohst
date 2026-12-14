package billingprep

import (
	"encoding/json"
	"gohst/app/billing"
	"gohst/app/models"
	"strings"
	"testing"
	"time"
)

func fixture() Input {
	now := time.Now()
	return Input{Billing: models.BillingInput{Campaign: models.Campaign{ID: 1, StageID: 2}, FlightImportedAt: &now, ContractImportedAt: &now, Source: billing.Input{CampaignID: 1, Stage: 2, BillingType: 1, Flights: []billing.Flight{{ID: 1, Start: "2027-01-01", End: "2027-01-28", Periods: "1", Billable: true}}, Lines: []billing.Line{{Kind: "assignment", ID: 10, FlightID: 1, BoardID: 7, Unit: "V-7", Rate: "100.01", Spots: "1", Install: "5.00", Production: "2.00", Selected: true}}}}, SnapshotID: 1, Agency: Agency{ID: 2, Name: "Buyer", Template: "Estimate {3}; {0}", Columns: json.RawMessage(`["3","0"]`)}, Catalog: []CodeType{{ID: 3, Label: "Estimate", Active: true}}, LegacyAssignments: map[int64]string{10: "99"}, Codes: []SourceCode{{ID: 1, Assignment: "99", Date: "2027-01-01", Kind: "MEDIA_COST", Type: 3, Value: "0", Active: true}}}
}
func TestBuildEvidenceAndExactAmounts(t *testing.T) {
	in := fixture()
	r, e := Build(in, Query{})
	if e != nil {
		t.Fatal(e)
	}
	if len(r.Rows) != 3 || r.Missing != 2 || r.Required != 3 {
		t.Fatal("Line identity/completeness", r)
	}
	var row Row
	for _, v := range r.Rows {
		if v.Kind == "MEDIA_COST" {
			row = v
		}
	}
	if row.Amount == nil || *row.Amount != "100.01" || row.Cells[0].Value != "0" || strings.Contains(row.Memo, "missing") || !strings.Contains(row.Memo, "01/01/2027 - 01/28/2027") {
		t.Fatal("Zero code or exact amount lost", row)
	}
	in.Codes = append(in.Codes, SourceCode{ID: 2, Assignment: "99", Date: "2027-01-01", Kind: "MEDIA_COST", Type: 3, Value: "other", Active: true})
	r, _ = Build(in, Query{})
	if r.Conflicts != 1 {
		t.Fatal("Duplicate conflicting source was guessed")
	}
	in.Cells = []NativeCell{{RowKey: row.Key, Type: 3, Value: "override", Deleted: true}}
	r, _ = Build(in, Query{})
	for _, v := range r.Rows {
		if v.Key == row.Key && (v.Cells[0].Origin != "cleared" || v.Cells[0].Value != "" || v.Cells[0].Conflict) {
			t.Fatal("Clear fell back to source", v)
		}
	}
	in.Cells[0].Source = true
	r, _ = Build(in, Query{})
	if r.Conflicts != 1 {
		t.Fatal("Reset did not preserve source conflict")
	}
}
func TestTemplateInheritanceAndWholeCohortReadiness(t *testing.T) {
	in := fixture()
	in.Agency.Template = ""
	in.Parents = []Agency{{ID: 3, Name: "Parent A", Template: "A {3}", Columns: json.RawMessage(`["3"]`)}, {ID: 4, Name: "Parent B", Template: "B {3}", Columns: json.RawMessage(`["3"]`)}}
	r, _ := Build(in, Query{})
	if len(r.Issues) == 0 || r.Ready {
		t.Fatal("Ambiguous parent silently picked")
	}
	in.Profile.ParentID = 3
	r, _ = Build(in, Query{Kind: "MEDIA_COST", State: "ready"})
	if !strings.HasPrefix(r.Profile.Template, "A ") || r.Total != 1 || r.Missing != 2 || r.RowCount != 3 {
		t.Fatal("Filtered page redefined full readiness", r)
	}
	old := r.Fingerprint
	in.Profile.UnitPreference = "VENDOR_UNIT_ID"
	r, _ = Build(in, Query{})
	if r.Fingerprint == old || r.Rows[0].Identifier != "V-7" {
		t.Fatal("Identifier preference ignored")
	}
	in.Profile.Mode = "custom"
	in.Profile.Template = "Credit {3}"
	in.Profile.Columns = []int64{3}
	in.Billing.Source.Lines[0].Rate = "-5.00"
	r, _ = Build(in, Query{})
	found := false
	for _, v := range r.Rows {
		if v.Kind == "MEDIA_COST" {
			found = v.Amount != nil && *v.Amount == "-5.00"
		}
	}
	if !found {
		t.Fatal("Negative adjustment clamped to zero")
	}
}
func TestTemplateTokensAndQueryValidation(t *testing.T) {
	ids, issues := Required("{3} {3} {0} {unknown}", json.RawMessage(`"[\"4\",\"3\"]"`))
	if len(ids) != 3 || len(issues) != 1 {
		t.Fatal(ids, issues)
	}
	_, issues = Required("static", json.RawMessage(`"malformed"`))
	if len(issues) != 1 {
		t.Fatal("Malformed declarations hidden")
	}
	if _, e := ValidateQuery(Query{From: "2027-02-30"}); e == nil {
		t.Fatal("Invalid date accepted")
	}
}

func TestLargePreparationKeepsFullCountsAndBoundsWirePayload(t *testing.T) {
	in := fixture()
	base := in.Billing.Source.Lines[0]
	in.Billing.Source.Lines = nil
	in.Profile = Profile{Mode: "custom", Template: "Prepared billing line"}
	in.Catalog = nil
	for n := int64(1); n <= 14; n++ {
		in.Profile.Columns = append(in.Profile.Columns, n)
		in.Catalog = append(in.Catalog, CodeType{ID: n, Label: "Code", Active: true})
	}
	for n := int64(1); n <= 1000; n++ {
		v := base
		v.ID = n
		in.Billing.Source.Lines = append(in.Billing.Source.Lines, v)
	}
	r, e := Build(in, Query{Page: 40})
	if e != nil {
		t.Fatal(e)
	}
	if r.RowCount != 3000 || r.Required != 42000 || len(r.Rows) != 25 || r.Missing < 41999 {
		t.Fatal("Complete cohort was replaced by visible page totals", r.RowCount, r.Required, r.Missing)
	}
	raw, e := json.Marshal(r)
	if e != nil {
		t.Fatal(e)
	}
	if len(raw) > 150000 {
		t.Fatal("Unpaged internal cohort leaked into API", len(raw))
	}
	for n := int64(1001); n <= 2500; n++ {
		v := base
		v.ID = n
		in.Billing.Source.Lines = append(in.Billing.Source.Lines, v)
	}
	if _, e = Build(in, Query{}); e == nil || !strings.Contains(e.Error(), "100,000") {
		t.Fatal("Over-limit cells silently truncated or accepted", e)
	}
}

func TestSplitComponentsPreserveDatedChargeCents(t *testing.T) {
	in := fixture()
	in.Profile = Profile{Mode: "custom", Template: "Prepared line"}
	in.Billing.Source.Lines[0].Rate = "0.004"
	in.Billing.Source.Lines[0].Install = "0.004"
	in.Billing.Source.Lines[0].Production = "0.004"
	r, e := Build(in, Query{})
	if e != nil {
		t.Fatal(e)
	}
	if len(r.Rows) != 1 || *r.Rows[0].Amount != "0.01" || len(r.Rows[0].Issues) == 0 {
		t.Fatal("Component rounding lost the scheduled cent", r.Rows)
	}
	in.Billing.Source.Lines[0].Install = "0.006"
	in.Billing.Source.Lines[0].Production = "0.006"
	r, e = Build(in, Query{})
	if e != nil {
		t.Fatal(e)
	}
	values := map[string]string{}
	for _, v := range r.All {
		values[v.Kind] = *v.Amount
	}
	if values["MEDIA_COST"] != "0.00" || values["INSTALL_COST"] != "0.01" || values["PRODUCTION_COST"] != "0.01" {
		t.Fatal("Split rows disagree with total charge cents", values)
	}
}
