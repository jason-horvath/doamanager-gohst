package contracts

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"reflect"
	"testing"
)

func TestOriginalSpreadsheetSorter(t *testing.T) {
	root := os.Getenv("DOA_CONTRACT_SORT_SOURCE")
	if root == "" {
		t.Skip("set DOA_CONTRACT_SORT_SOURCE to original PHP checkout")
	}
	type fixture struct {
		Header []string            `json:"header"`
		Rows   [][]string          `json:"rows"`
		Lines  []map[string]string `json:"lines"`
		Column int                 `json:"column"`
		Mode   string              `json:"mode"`
	}
	lines := []map[string]string{{"billboardId": "10", "bpId": "100", "unitNumber": "UNIT-101", "dmaShort": "Dallas", "locationName": "Main Street"}, {"billboardId": "20", "bpId": "200", "unitNumber": "UNIT-202", "dmaShort": "Miami"}, {"billboardId": "10", "bpId": "300", "unitNumber": "UNIT-101"}, {"billboardId": "30", "unitNumber": "Unmatched"}}
	cases := []fixture{}
	for _, mode := range []string{"spreadsheet", "asc", "desc"} {
		cases = append(cases, fixture{[]string{"Billboard ID", "Rank"}, [][]string{{"20", "10"}, {"10.0", "2"}, {"999", "1"}}, lines, 0, mode}, fixture{[]string{"Unit", "Rank"}, [][]string{{"UNIT-202", "Unit10"}, {"UNIT-101", "Unit2"}}, lines, 1, mode})
	}
	data, _ := json.Marshal(cases)
	cmd := exec.Command("php", "../../scripts/characterize_contract_sort.php", root)
	cmd.Stdin = bytes.NewReader(data)
	raw, e := cmd.CombinedOutput()
	if e != nil {
		t.Fatalf("PHP comparator: %v %s", e, raw)
	}
	var expected [][]map[string]string
	if e = json.Unmarshal(raw, &expected); e != nil {
		t.Fatal(e, string(raw))
	}
	for i, c := range cases {
		rows := append([][]string{c.Header}, c.Rows...)
		got, _, e := SortLines(c.Lines, Workbook{Sheets: []Sheet{{Name: "Fixture", Rows: rows}}}, SortOptions{Header: 1, Column: c.Header[c.Column], Mode: c.Mode})
		if e != nil || !reflect.DeepEqual(got, expected[i]) {
			t.Fatalf("case %d differs: %v, want %v: %v", i, got, expected[i], e)
		}
	}
}
