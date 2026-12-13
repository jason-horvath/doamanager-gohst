package contracts

import (
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestHistoricalPHPDataOnly(t *testing.T) {
	v, e := SerializedRows(`a:1:{i:0;a:3:{s:4:"name";s:5:"café";s:5:"price";d:0.12345;s:4:"zero";N;}}`)
	if e != nil || v[0]["price"] != "0.12345" || v[0]["name"] != "café" {
		t.Fatal(v, e)
	}
	for _, s := range []string{`O:1:"X":0:{}`, `R:1;`, `a:1:{i:0;s:99:"tiny";}`, `d:INF;`, `N;extra`, strings.Repeat("a:1:{i:0;", 40) + "N;" + strings.Repeat("}", 40)} {
		if _, e := DecodePHP(s); e == nil {
			t.Fatal("unsafe/corrupt accepted", s)
		}
	}
	if v, e := DecodePHP(`a:2:{s:1:"a";b:1;s:1:"b";i:-2;}`); e != nil || v.(map[string]any)["b"] != json.Number("-2") {
		t.Fatal(v, e)
	}
}
func TestFinancialBasisPreservesExactDecimals(t *testing.T) {
	for _, x := range []struct {
		billing int
		want    string
	}{{1, "76.94444375"}, {2, "76.94444375"}, {4, "76.94444375"}, {5, "70.27777755"}} {
		got, e := Cost("33.333331", "1.25", "0.8", "12.50", "31.11111275", x.billing)
		if e != nil || got != x.want {
			t.Fatal(x, got, e)
		}
	}
	v, e := Sum("0.1", "0.2", "-0.25")
	if e != nil || v != "0.05" {
		t.Fatal(v, e)
	}
	v, e = Cost("-25.55", "1.5", "1", "0", "0", 1)
	if e != nil || v != "-38.325" {
		t.Fatal(v, e)
	}
	if _, e = Cost("10", "2", "1", "0", "0", 3); e == nil {
		t.Fatal("per-diem guessed")
	}
	if _, e = Decimal("1e999999"); e == nil {
		t.Fatal("unbounded exponent")
	}
}

func TestSpreadsheetOrderRetainsRepeatedAndUnmatchedLines(t *testing.T) {
	lines := []map[string]string{{"billboardId": "10", "unitNumber": "UNIT-101", "reference": "first"}, {"billboardId": "20", "unitNumber": "UNIT-202", "reference": "second"}, {"billboardId": "10", "unitNumber": "UNIT-101", "reference": "repeat"}, {"billboardId": "30", "unitNumber": "other", "reference": "unmatched"}}
	book := Workbook{Sheets: []Sheet{{Name: "Campaign", Rows: [][]string{{"Billboard ID", "Rank"}, {"20", "10"}, {"10.0", "2"}, {"999", "1"}}}}}
	got, n, e := SortLines(lines, book, SortOptions{Header: 1, Column: "Billboard ID", Mode: "spreadsheet"})
	if e != nil || n != 3 || got[0]["reference"] != "second" || got[1]["reference"] != "first" || got[2]["reference"] != "repeat" || got[3]["reference"] != "unmatched" {
		t.Fatal(got, n, e)
	}
	if lines[0]["reference"] != "first" {
		t.Fatal("modified frozen facts")
	}
	if _, _, e = SortLines(lines, book, SortOptions{Header: 99, Column: "missing", Mode: "asc"}); e == nil {
		t.Fatal("invalid header accepted")
	}
	if compareCell("Unit2", "Unit10") >= 0 || compareCell("$1,000.50", "$999.99") <= 0 {
		t.Fatal("natural/numeric ordering")
	}
}

func TestDocumentBreakdownKeepsOriginalFactsAndZeroDisplayFlag(t *testing.T) {
	original := map[string]string{"billboardId": "1", "quantity": "0", "spots": "2", "numPeriods": "1.5", "totalCost": "150.125", "vendorQuote": "50", "productionCost": "25.125", "installCost": "25", "displayZeroMediaCost": "0"}
	got := DisplayLines([]map[string]string{original})
	if len(got) != 3 || got[0]["totalCost"] != "100" || got[1]["totalCost"] != "25.125" || got[2]["totalCost"] != "25" || got[0]["quantity"] != "1" || original["totalCost"] != "150.125" || original["quantity"] != "0" {
		t.Fatal(got, original)
	}
	total, e := Sum(got[0]["totalCost"], got[1]["totalCost"], got[2]["totalCost"])
	if e != nil || total != "150.125" {
		t.Fatal(total, e)
	}
	got = DisplayLines([]map[string]string{{"totalCost": "0", "displayZeroMediaCost": "0"}, {"totalCost": "0", "displayZeroMediaCost": "1"}})
	if len(got) != 1 {
		t.Fatal(got)
	}
}

func TestAgreementDateUsesBusinessCalendar(t *testing.T) {
	for _, c := range []struct{ instant, want string }{{"2026-01-01T02:00:00Z", "2025-12-31"}, {"2026-07-01T04:30:00Z", "2026-07-01"}, {"2026-01-01T04:30:00Z", "2025-12-31"}} {
		instant, e := time.Parse(time.RFC3339, c.instant)
		if e != nil || BusinessDate(instant) != c.want {
			t.Fatal(c, e)
		}
	}
}

func TestSerializedLengthSurvivesMySQLCharacterConversion(t *testing.T) {
	prefix := `a:1:{i:0;a:2:{s:4:"name";s:`
	suffix := `;s:5:"price";s:5:"10.25";}}`
	cases := [][]byte{[]byte(prefix + `5:"caf` + string(rune(233)) + `"` + suffix), append(append([]byte(prefix+`4:"caf`), byte(233)), []byte(`"`+suffix)...), append(append([]byte(prefix+`5:"caf`), byte(233)), []byte(`"`+suffix)...)}
	for i, raw := range cases {
		logical, e := MySQLText(raw, "latin1")
		if e != nil {
			t.Fatal(e)
		}
		rows, used, e := SourceRows(logical, hex.EncodeToString(raw), "latin1")
		if e != nil || len(rows) != 1 || rows[0]["name"] != "caf"+string(rune(233)) || rows[0]["price"] != "10.25" {
			t.Fatal(i, rows, e)
		}
		if used != (i != 2) {
			t.Fatal("wrong representation selected", i, used)
		}
	}
	if _, _, e := SourceRows("not serialized", "0011", "latin1"); e == nil {
		t.Fatal("invalid bytes repaired by guessing")
	}
}
