package issuance

import (
	"bytes"
	"encoding/json"
	"fmt"
	"gohst/app/finance"
	"sort"
	"strings"
	"unicode/utf8"
)

func Decode(raw []byte) (map[string]any, error) {
	v := map[string]any{}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	e := d.Decode(&v)
	return v, e
}
func Object(v any) map[string]any { m, _ := v.(map[string]any); return m }
func Array(v any) []any           { a, _ := v.([]any); return a }
func Ref(v any) string            { return finance.Text(Object(v)["value"]) }
func clean(v any) string          { return strings.TrimSpace(strings.ReplaceAll(finance.Text(v), "\r\n", "\n")) }
func EqualMoney(a, b any) bool {
	x, y := finance.Amount(a), finance.Amount(b)
	if x == nil || y == nil {
		return false
	}
	nx, _ := finance.Number(*x)
	ny, _ := finance.Number(*y)
	return nx.Cmp(ny) == 0
}
func lineSignatures(v any, kind string) ([]string, error) {
	out := []string{}
	for _, raw := range Array(v) {
		l := Object(raw)
		typ := finance.Text(l["DetailType"])
		if typ == "SubTotalLineDetail" {
			continue
		}
		detail := "SalesItemLineDetail"
		ref := "ItemRef"
		if kind == "bill" {
			detail = "AccountBasedExpenseLineDetail"
			ref = "AccountRef"
		}
		if typ != detail {
			return nil, fmt.Errorf("Provider returned an unexpected line type")
		}
		amount := finance.Amount(l["Amount"])
		if amount == nil {
			return nil, fmt.Errorf("Provider line amount is unknown")
		}
		n, _ := finance.Number(*amount)
		canonical := finance.Exact(n)
		d := Object(l[detail])
		customer := ""
		if kind == "bill" {
			customer = Ref(d["CustomerRef"])
		}
		out = append(out, finance.Hash([]any{canonical, Ref(d[ref]), customer, clean(l["Description"])}))
	}
	sort.Strings(out)
	return out, nil
}

// Match requires the unique frozen marker plus complete financial identity. A
// number/amount-only match can never claim a manually created provider record.
func Match(d Document, entity map[string]any) error {
	payload, e := Decode(d.Payload)
	if e != nil {
		return e
	}
	if !NumberID.MatchString(finance.Text(entity["Id"])) {
		return fmt.Errorf("Provider document identity is missing")
	}
	ref := "CustomerRef"
	if d.Kind == "bill" {
		ref = "VendorRef"
	}
	if finance.Text(entity["DocNumber"]) != d.Number || finance.Text(entity["TxnDate"]) != finance.Text(payload["TxnDate"]) || finance.Text(entity["DueDate"]) != finance.Text(payload["DueDate"]) || Ref(entity[ref]) != Ref(payload[ref]) {
		return fmt.Errorf("Provider number, date or party does not match the frozen document")
	}
	if clean(entity["PrivateNote"]) != clean(payload["PrivateNote"]) {
		return fmt.Errorf("Provider record lacks the exact frozen issuance marker/note")
	}
	currency := Ref(entity["CurrencyRef"])
	if currency != "" && currency != "USD" {
		return fmt.Errorf("Provider currency differs from frozen USD")
	}
	if !EqualMoney(entity["TotalAmt"], d.Group.Total) {
		return fmt.Errorf("Provider total differs from the frozen document")
	}
	if d.Kind == "invoice" && clean(Object(entity["CustomerMemo"])["value"]) != clean(Object(payload["CustomerMemo"])["value"]) {
		return fmt.Errorf("Provider customer memo differs")
	}
	if len(Array(payload["CustomField"])) > 0 && customSignature(payload["CustomField"]) != customSignature(entity["CustomField"]) {
		return fmt.Errorf("Provider custom field values differ from frozen definitions")
	}
	expected, e := lineSignatures(payload["Line"], d.Kind)
	if e != nil {
		return e
	}
	actual, e := lineSignatures(entity["Line"], d.Kind)
	if e != nil {
		return e
	}
	if finance.Hash(expected) != finance.Hash(actual) {
		return fmt.Errorf("Provider line amounts, references or descriptions differ from the frozen document")
	}
	return nil
}

func ValidateCustomFields(raw []byte) error {
	p, e := Decode(raw)
	if e != nil {
		return e
	}
	for _, v := range Array(p["CustomField"]) {
		if utf8.RuneCountInString(finance.Text(Object(v)["StringValue"])) > 31 {
			return fmt.Errorf("A legacy custom field exceeds 31 characters; configure a shorter advertiser label or disable that optional field. Full descriptions/references stay retained.")
		}
	}
	return nil
}
func customSignature(v any) string {
	values := []string{}
	for _, x := range Array(v) {
		f := Object(x)
		values = append(values, finance.Hash([]any{finance.Text(f["DefinitionId"]), finance.Text(f["Type"]), clean(f["StringValue"])}))
	}
	sort.Strings(values)
	return finance.Hash(values)
}
