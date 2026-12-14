package quickbooks

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCaptureExplicitAllocationsAndPrivacy(t *testing.T) {
	calls := []string{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" {
			t.Error("Financial provider mutation attempted", r.Method)
		}
		calls = append(calls, r.URL.Path)
		if r.Header.Get("Authorization") != "Bearer private-token" {
			t.Error("Missing auth")
		}
		q := r.URL.Query().Get("query")
		kind := ""
		for _, v := range []string{"Invoice", "BillPayment", "Payment", "Bill", "CreditMemo", "VendorCredit"} {
			if strings.HasPrefix(q, "select * from "+v+" ") {
				kind = v
				break
			}
		}
		records := []any{}
		switch kind {
		case "Invoice":
			records = append(records, map[string]any{"Id": "123", "TotalAmt": json.Number("100.000001"), "Balance": json.Number("25.000001"), "CurrencyRef": map[string]any{"value": "USD"}, "TxnDate": "2026-12-01"})
		case "Payment":
			records = append(records, map[string]any{"Id": "456", "TotalAmt": 75, "CurrencyRef": map[string]any{"value": "USD"}, "TxnDate": "2026-12-10", "Line": []any{map[string]any{"Amount": 75, "LinkedTxn": []any{map[string]any{"TxnType": "Invoice", "TxnId": "123"}}}}}, map[string]any{"Id": "457", "TotalAmt": 999, "Line": []any{map[string]any{"Amount": 999, "LinkedTxn": []any{map[string]any{"TxnType": "Invoice", "TxnId": "UNRELATED"}}}}})
		}
		json.NewEncoder(w).Encode(map[string]any{"QueryResponse": map[string]any{kind: records}})
	}))
	defer server.Close()
	client := NewClient()
	client.APIURL = server.URL
	capture, e := client.Capture(context.Background(), Connection{Realm: "999", Environment: "sandbox"}, "private-token", Criteria{Invoices: []string{"123"}, From: "2026-01-01", Until: "2026-12-12"}, func() error { return nil })
	if e != nil {
		t.Fatal(e)
	}
	if len(capture.Rows) != 2 || *capture.Rows[1].Amount != "75.00" || strings.Contains(string(capture.Body), "private-token") || strings.Contains(string(capture.Body), "UNRELATED") {
		t.Fatal("Incorrect application/privacy capture", capture.Rows)
	}
	if len(calls) != 5 {
		t.Fatal("Expected bounded queries for invoice plus four transaction types", calls)
	}
	ambiguous := map[string]any{"Id": "1", "TxnDate": "2026-12-01", "Line": []any{map[string]any{"Amount": 100, "LinkedTxn": []any{map[string]any{"TxnType": "Invoice", "TxnId": "123"}, map[string]any{"TxnType": "CreditMemo", "TxnId": "2"}}}}}
	rows := paymentRows(ambiguous, "Payment", "qbo:sandbox:999", "2026-12-12", map[string]bool{"Invoice:123": true})
	if rows[0].Status != "unresolved_application" || rows[0].Amount != nil {
		t.Fatal("Ambiguous credit allocation invented cash")
	}
	nilAmount := map[string]any{"Id": "1", "Line": []any{map[string]any{"LinkedTxn": []any{map[string]any{"TxnType": "Invoice", "TxnId": "123"}}}}}
	rows = paymentRows(nilAmount, "Payment", "qbo:sandbox:999", "2026-12-12", map[string]bool{"Invoice:123": true})
	if rows[0].Amount != nil {
		t.Fatal("Unknown payment became zero")
	}
}

func TestPartialScopeAndSeparateCreditLinesNeverInventCash(t *testing.T) {
	selected := map[string]bool{"Invoice:123": true}
	for _, body := range []string{
		`{"Id":"1","Line":[{"Amount":100,"LinkedTxn":[{"TxnType":"Invoice","TxnId":"123"},{"TxnType":"Invoice","TxnId":"999"}]}]}`,
		`{"Id":"1","TotalAmt":75,"Line":[{"Amount":100,"LinkedTxn":[{"TxnType":"Invoice","TxnId":"123"}]},{"Amount":25,"LinkedTxn":[{"TxnType":"CreditMemo","TxnId":"2"}]}]}`,
	} {
		record, e := decode([]byte(body))
		if e != nil {
			t.Fatal(e)
		}
		rows := paymentRows(record, "Payment", "qbo:sandbox:999", "2026-12-12", selected)
		if len(rows) != 1 || rows[0].Status != "unresolved_application" || rows[0].Amount != nil {
			t.Fatal("Partial scope or separate credit line invented cash", rows)
		}
	}
}
