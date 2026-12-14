package billingprep

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestOriginalMemoHelper(t *testing.T) {
	if os.Getenv("DOA_PHP_FEATURE_ORACLE") != "1" {
		t.Skip("Original PHP oracle is explicit")
	}
	root, e := filepath.Abs("../..")
	if e != nil {
		t.Fatal(e)
	}
	cases := []map[string]any{}
	want := []string{}
	for _, template := range []string{"Static customer note", "Estimate {3}", "{0}\nEstimate {3} / repeated {3}", "Quote \"{3}\" & period {0}"} {
		in := fixture()
		in.Agency.Template = template
		in.Agency.Columns = json.RawMessage(`["3","0"]`)
		r, e := Build(in, Query{})
		if e != nil {
			t.Fatal(e)
		}
		memo := ""
		for _, v := range r.All {
			if v.Kind == "MEDIA_COST" {
				memo = v.Memo
			}
		}
		want = append(want, memo)
		cases = append(cases, map[string]any{"row": map[string]any{"quickbooksMemoTemplate": template, "bpId": 99, "billingDate": "2027-01-01", "typesIncluded": []string{"MEDIA_COST"}, "proposalBillingDateRangeFormatted": "01/01/2027 - 01/28/2027"}, "codes": []map[string]any{{"billingCodeTypeId": 3, "codeValue": "0"}}})
	}
	raw, _ := json.Marshal(cases)
	cmd := exec.Command("php", filepath.Join(root, "scripts/characterize_billing_memo.php"), filepath.Join(root, "../doamanager"))
	cmd.Stdin = bytes.NewReader(raw)
	out, e := cmd.CombinedOutput()
	if e != nil {
		t.Fatal("PHP memo oracle failed", e, string(out))
	}
	got := []string{}
	if e = json.Unmarshal(out, &got); e != nil {
		t.Fatal(e)
	}
	if len(got) != len(want) {
		t.Fatal(got)
	}
	for i := range got {
		if got[i] != want[i] {
			t.Fatalf("Source memo differs for fixture %d: %q != %q", i, got[i], want[i])
		}
	}
	t.Log("Four unchanged original PHP memo fixtures matched Go; missing/ambiguous cases intentionally remain explicit review states.")
}
