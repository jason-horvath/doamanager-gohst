package issuance

import (
	"bytes"
	"encoding/json"
	"gohst/app/billingprep"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestOriginalInvoiceGrouping(t *testing.T) {
	if os.Getenv("DOA_PHP_FEATURE_ORACLE") != "1" {
		t.Skip("Explicit original PHP oracle")
	}
	root, e := filepath.Abs("../..")
	if e != nil {
		t.Fatal(e)
	}
	cases := []any{}
	wants := []map[string]string{}
	for _, preference := range []string{"STANDARD", "ONE_INVOICE_PER_UNIT"} {
		for _, separateCodes := range []bool{false, true} {
			in := inputFixture()
			in.Preparation.Agency.BillingPreference = preference
			second := in.Preparation.Billing.Source.Lines[0]
			second.ID = 11
			in.Preparation.Billing.Source.Lines = append(in.Preparation.Billing.Source.Lines, second)
			in.Preparation.Profile.Columns = []int64{1}
			in.Preparation.Catalog = []billingprep.CodeType{{ID: 1, Active: true}}
			p, e := billingprep.Build(in.Preparation, billingprep.Query{})
			if e != nil {
				t.Fatal(e)
			}
			for _, r := range p.All {
				value := "CODE-A"
				if separateCodes && r.AssignmentID == 11 {
					value = "CODE-B"
				}
				in.Preparation.Cells = append(in.Preparation.Cells, billingprep.NativeCell{RowKey: r.Key, Type: 1, Value: value})
			}
			built, e := Build(in, Query{})
			if e != nil {
				t.Fatal(e)
			}
			want := map[string]string{}
			rows := []any{}
			for _, g := range built.All {
				if g.Kind != "invoice" {
					continue
				}
				for _, l := range g.Lines {
					codes := []any{}
					for _, c := range l.Codes {
						codes = append(codes, map[string]any{"codeValue": c.Value})
					}
					rows = append(rows, map[string]any{"agencyBillingPreference": preference, "agencyId": 2, "billingDate": g.Date, "invoiceLineItems": []any{map[string]any{"key": l.Key, "codes": codes}}})
					want[l.Key] = g.Key
				}
			}
			cases = append(cases, rows)
			wants = append(wants, want)
		}
	}
	input, _ := json.Marshal(cases)
	cmd := exec.Command("php", filepath.Join(root, "scripts/characterize_accounting_groups.php"), filepath.Join(root, "../doamanager"))
	cmd.Stdin = bytes.NewReader(input)
	raw, e := cmd.CombinedOutput()
	if e != nil {
		t.Fatal(e, string(raw))
	}
	var got [][]struct {
		Lines []struct {
			Key    string `json:"key"`
			Number int    `json:"Invoice number"`
		} `json:"invoiceLineItems"`
	}
	if e = json.Unmarshal(raw, &got); e != nil {
		t.Fatal(e, string(raw))
	}
	if len(got) != len(wants) {
		t.Fatal("Missing oracle results")
	}
	for i, rows := range got {
		numbers := map[string]int{}
		for _, r := range rows {
			for _, l := range r.Lines {
				numbers[l.Key] = l.Number
			}
		}
		if len(numbers) != len(wants[i]) {
			t.Fatal("Different line population")
		}
		for a, ga := range wants[i] {
			for b, gb := range wants[i] {
				if (ga == gb) != (numbers[a] == numbers[b]) {
					t.Fatalf("PHP/native grouping differs in fixture %d", i)
				}
			}
		}
	}
	t.Log("Four unchanged original PHP grouping fixtures matched typed native groups: standard/single-line invoice preference, shared/distinct codes and dated media/install/production components. Underscore and literal-zero corrections are independently tested.")
}
