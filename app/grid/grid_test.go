package grid

import (
	"encoding/json"
	"os"
	"testing"
)

func TestOriginalCanonicalAndNormalizerCases(t *testing.T) {
	raw, e := os.ReadFile("source_cases.json")
	if e != nil {
		t.Fatal(e)
	}
	var fixture struct {
		Values  []struct{ Field, Input, Expected string }
		Headers []struct{ Header, Field string }
	}
	if e = json.Unmarshal(raw, &fixture); e != nil {
		t.Fatal(e)
	}
	for _, v := range fixture.Values {
		if got := Normalize(v.Field, v.Input, nil); got != v.Expected {
			t.Errorf("%s %q expected %q got %q", v.Field, v.Input, v.Expected, got)
		}
	}
	for _, v := range fixture.Headers {
		if got := Canonical(v.Header); got != v.Field {
			t.Errorf("header %q expected %q got %q", v.Header, v.Field, got)
		}
	}
}
func TestPreviewApprovalsIdentifierTextAndCredits(t *testing.T) {
	s := Sheet{Headers: []string{"Unit Number", "Client Rate", "Read"}, Rows: [][]string{{"00123", "(1,234.56)", "right"}}}
	d := Sheet{Headers: []string{"Unit #", "Client Rate", "Traffic Read"}}
	settings := Settings{Mappings: Propose(s, d, nil)}
	rows, _, e := Transform(s, d, settings, 0)
	if e != nil || rows[0][0] != "00123" || rows[0][1] != "-1234.56" || rows[0][2] != "RHR" {
		t.Fatal(rows, e)
	}
	settings.Mappings[0].Approved = false
	if _, _, e = Transform(s, d, settings, 0); e == nil {
		t.Fatal("unapproved mapping applied")
	}
	if Normalize("read", "right", []Alias{{"read", "right", "custom", false}}) != "RHR" {
		t.Fatal("unapproved override applied")
	}
}

func TestIndependentFlightAmountsAndAddedColumns(t *testing.T) {
	if got := Normalize("client_period_cost", "1,250.00\n(1,300.25)", nil); got != "1250.00\n-1300.25" {
		t.Fatal("independent flight amounts merged", got)
	}
	b := Book{Sheets: []Sheet{{Headers: []string{"Unit Number"}, Rows: [][]string{{"0001"}}}}}
	o := Settings{Format: "xlsx", ExtraColumns: []string{"Notes"}}
	d, e := Destination(b.Sheets[0], o)
	if e != nil || len(d.Headers) != 2 || len(b.Sheets[0].Headers) != 1 {
		t.Fatal("destination capture mutated", e)
	}
	o.ExtraColumns = []string{"unit-number"}
	if _, e = Destination(b.Sheets[0], o); e == nil {
		t.Fatal("colliding added header accepted")
	}
}
