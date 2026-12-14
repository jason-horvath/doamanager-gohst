package finance

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func ptr(v string) *string { return &v }
func TestReconciliationEvidenceBoundaries(t *testing.T) {
	invoice := Observation{ID: 1, CampaignID: 1, Namespace: "test", Kind: "invoice", ExternalID: "I1", Status: "confirmed", Currency: "USD", Amount: ptr("100.00"), Balance: ptr("25.00"), Observed: "2026-12-12", Due: "2026-12-01"}
	payment := Observation{ID: 2, CampaignID: 1, Namespace: "test", Kind: "payment", ExternalID: "P1", TargetKind: "invoice", TargetID: "I1", Status: "confirmed", Currency: "USD", Amount: ptr("75.00"), Date: "2026-12-10", Observed: "2026-12-12"}
	in := Input{Facts: []Observation{invoice, payment}, IdentityConflicts: map[string]bool{}}
	report := Reconcile(in, Query{Page: 1})
	if report.DocumentCount != 1 || report.Items[0].Calculated != nil || report.Items[0].Status != "incomplete_history" || report.Items[0].Paid != "75.00" || !report.Items[0].PastDue {
		t.Fatal("Partial evidence invented certainty", report.Items)
	}
	complete := Statement{ID: 1, State: "confirmed", Namespace: "test", Observed: "2026-12-12", Complete: true, Rows: []Observation{invoice, payment}}
	in.Statements = []Statement{complete}
	report = Reconcile(in, Query{Page: 1})
	d := report.Items[0]
	if d.Status != "reconciled" || *d.Calculated != "25.00" || *d.Difference != "0.00" {
		t.Fatal("Complete supplied evidence", d)
	}
	copyInvoice, copyPayment := invoice, payment
	copyInvoice.ID = 3
	copyPayment.ID = 4
	in.Facts = append(in.Facts, copyInvoice, copyPayment)
	report = Reconcile(in, Query{Page: 1})
	if report.DocumentCount != 1 || report.Items[0].Paid != "75.00" || report.Totals[0].Amount != "100.00" {
		t.Fatal("Duplicate observations inflated totals", report)
	}
	credit := Observation{ID: 5, Namespace: "test", Kind: "credit", ExternalID: "C1", TargetKind: "invoice", TargetID: "I1", Status: "confirmed", Currency: "USD", Amount: ptr("10.000001"), Date: "2026-12-11", Observed: "2026-12-12"}
	in.Facts = append(in.Facts, credit)
	report = Reconcile(in, Query{Page: 1})
	if *report.Items[0].Calculated != "14.999999" || *report.Items[0].Difference != "10.000001" {
		t.Fatal("Credit precision", report.Items[0])
	}
	reversal := payment
	reversal.ID = 6
	reversal.ExternalID = "P-REV"
	reversal.Amount = ptr("-5.25")
	in.Facts = append(in.Facts, reversal)
	report = Reconcile(in, Query{Page: 1})
	if report.Items[0].Paid != "69.75" || *report.Items[0].Calculated != "20.249999" {
		t.Fatal("Signed reversal lost", report.Items[0])
	}
	euro := invoice
	euro.ID = 7
	euro.ExternalID = "E1"
	euro.Currency = "EUR"
	bill := invoice
	bill.ID = 8
	bill.Kind = "bill"
	in.Facts = append(in.Facts, euro, bill)
	report = Reconcile(in, Query{Page: 1})
	if len(report.Totals) != 3 {
		t.Fatal("Currencies or invoice/bill sides were netted", report.Totals)
	}
	wrong := payment
	wrong.ID = 9
	wrong.ExternalID = "OTHER-CURRENCY"
	wrong.Currency = "EUR"
	in.Facts = append(in.Facts, wrong)
	report = Reconcile(in, Query{Page: 1, Key: Key("test", "invoice", "I1")})
	if report.Detail.Status != "movement_conflict" || report.Detail.Calculated != nil {
		t.Fatal("Currency mismatch silently applied")
	}
	in.Facts = in.Facts[:len(in.Facts)-1]
	unapplied := payment
	unapplied.ID = 10
	unapplied.ExternalID = "UNALLOCATED"
	unapplied.TargetID = "missing"
	in.Facts = append(in.Facts, unapplied)
	report = Reconcile(in, Query{Page: 1})
	if report.UnappliedCount != 1 {
		t.Fatal("Unapplied movement hidden")
	}
	conflicting := invoice
	conflicting.ID = 11
	conflicting.Balance = ptr("1.00")
	in.Facts = append(in.Facts, conflicting)
	report = Reconcile(in, Query{Page: 1, Key: Key("test", "invoice", "I1")})
	if report.Detail.Status != "identity_conflict" || report.Detail.Calculated != nil {
		t.Fatal("Same-date conflicting observations arbitrarily selected")
	}
}
func TestDatesUnknownsReviewsAndFingerprint(t *testing.T) {
	v := Observation{ID: 1, Namespace: "test", Kind: "invoice", ExternalID: "I", Status: "confirmed", Currency: "USD", Amount: ptr("0.0000001"), Balance: ptr("0.0000001"), Observed: "2026-12-01"}
	b := Statement{ID: 2, State: "confirmed", Namespace: "test", Complete: true, Observed: "2026-12-02", Rows: []Observation{v}}
	in := Input{Facts: []Observation{v}, Statements: []Statement{b}}
	r := Reconcile(in, Query{Page: 1})
	if r.Items[0].Status != "balance_not_aligned" || r.Items[0].Difference != nil {
		t.Fatal("Different dates equated")
	}
	old := r.Items[0].Fingerprint
	in.Reviews = []Review{{Key: r.Items[0].Key, Fingerprint: old, State: "accepted"}}
	r = Reconcile(in, Query{Page: 1})
	if r.Items[0].Review.Stale {
		t.Fatal("Unchanged review stale")
	}
	in.Facts[0].Amount = ptr("2.00")
	r = Reconcile(in, Query{Page: 1})
	if !r.Items[0].Review.Stale {
		t.Fatal("Changed review stayed accepted")
	}
	in.Reviews[0].CampaignID = 99
	r = Reconcile(in, Query{Page: 1})
	if r.Items[0].Review != nil {
		t.Fatal("Another campaign review leaked into the global report")
	}
	original := r.Fingerprint
	in.Facts[0].Details = json.RawMessage(`{"lines":[]}`)
	r = Reconcile(in, Query{Page: 1})
	if r.Fingerprint != original {
		t.Fatal("Lazy line details changed monetary fingerprint")
	}
	in.Facts[0].Amount = nil
	in.Facts[0].Balance = nil
	r = Reconcile(in, Query{Page: 1})
	if r.Items[0].Status != "unknown_amount" || r.Items[0].Calculated != nil || r.Totals[0].Unknown != 1 {
		t.Fatal("Unknown amount became zero")
	}
}
func TestStatementValidation(t *testing.T) {
	head := strings.Join(StatementColumns, ",") + "\n"
	valid := "payment,P1,invoice,I1,1,USD,-5.000001,,2026-12-01,,,reference\n"
	rows, e := ParseStatement([]byte(head+valid), 1, "test", "2026-12-12")
	if e != nil || len(rows) != 1 || *rows[0].Amount != "-5.000001" {
		t.Fatal(rows, e)
	}
	for _, input := range []string{head + valid + valid, strings.Replace(head+valid, "USD", "", 1), strings.Replace(head+valid, ",1,USD", ",2,USD", 1), strings.Replace(head+valid, "-5.000001", "=SUM(1)", 1), strings.Replace(head+valid, "2026-12-01", "2027-01-01", 1), head + "payment,P1,invoice,I1,1,USD,,,2026-12-01,,,r\n", string([]byte{0xff})} {
		if _, e = ParseStatement([]byte(input), 1, "test", "2026-12-12"); e == nil {
			t.Fatal("Invalid statement accepted", input)
		}
	}
	var b strings.Builder
	b.WriteString(head)
	for i := 0; i <= MaxStatementRows; i++ {
		fmt.Fprintf(&b, "payment,P%d,invoice,I1,1,USD,1,,2026-12-01,,,r\n", i)
	}
	if _, e = ParseStatement([]byte(b.String()), 1, "test", "2026-12-12"); e == nil {
		t.Fatal("Over-limit statement accepted")
	}
}
func TestLegacyBatchCorrelation(t *testing.T) {
	raw := json.RawMessage(`{"proposalId":1,"createdAt":"2026-12-01","invoiceRequestPayload":[{"BatchItemRequest":[{"bId":"a","Invoice":{"DocNumber":"1","Line":[{"Amount":100.000001,"DetailType":"SalesItemLineDetail"}]}}]}],"invoiceResponsePayload":[{"BatchItemResponse":[{"bId":"a","Invoice":{"Id":"X","DocNumber":"1","TotalAmt":100.000001,"Balance":100.000001,"CurrencyRef":{"value":"USD"},"MetaData":{"LastUpdatedTime":"2026-12-01T12:00:00Z"}}},{"bId":"failed","Fault":{"Error":[{"code":"42","Detail":"rejected"}]}}]}]}`)
	rows := LegacyExport(raw, 10, "2026-12-12")
	if len(rows) != 2 || rows[0].Status != "confirmed" || *rows[0].Amount != "100.000001" || *rows[0].Requested != "100.000001" || rows[1].Status != "provider_fault" {
		t.Fatal("Archived request/response pairing", rows)
	}
	for _, v := range rows {
		if v.Kind == "payment" {
			t.Fatal("Invoice balance fabricated payment")
		}
	}
	rows = LegacyExport(json.RawMessage(`{"proposalId":1,"invoiceRequestPayload":"{"}`), 11, "2026-12-12")
	if len(rows) != 1 || rows[0].Status != "invalid_payload" {
		t.Fatal("Malformed source was dropped")
	}
}

func TestRepeatedLegacyRequestIdentityIsAmbiguous(t *testing.T) {
	rows := LegacyExport(json.RawMessage(`{"proposalId":1,"invoiceRequestPayload":[{"BatchItemRequest":[{"bId":"a","Invoice":{}},{"bId":"a","Invoice":{}}]}],"invoiceResponsePayload":[{"BatchItemResponse":[{"bId":"a","Invoice":{"Id":"1","TotalAmt":100}}]}]}`), 12, "2026-12-12")
	if len(rows) != 2 {
		t.Fatal("Repeated requests were discarded", rows)
	}
	for _, row := range rows {
		if row.Status != "ambiguous_batch" || row.Amount != nil || row.ExternalID != "" {
			t.Fatal("Ambiguous request paired as confirmed", row)
		}
	}
}
