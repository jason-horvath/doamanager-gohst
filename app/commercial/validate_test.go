package commercial

import (
	"errors"
	"strings"
	"testing"
)

func TestCommercialValidation(t *testing.T) {
	valid := Command{Action: "edit", Proof: strings.Repeat("a", 64), RequestKey: "commercial-validation-request", Reason: "Correct scope and costs", Fields: map[string]string{"photoFee": "125.50", "zipCodes": "10001 10002,10001", "dueDate": "2028-02-29T10:30"}}
	for _, envelope := range []Command{{}, {Action: "edit", Proof: valid.Proof, RequestKey: "invalid request key"}} {
		_, err := Normalize(envelope)
		var invalid *Invalid
		if !errors.As(err, &invalid) || invalid.Fields["_form"] == "" {
			t.Fatal("malformed command must produce a user validation response", err)
		}
	}
	c, e := Normalize(valid)
	if e != nil || c.Fields["zipCodes"] != "10001,10002" || c.Fields["dueDate"] != "2028-02-29 10:30:00" {
		t.Fatal("exact normalization", c, e)
	}
	for _, fields := range []map[string]string{{"photoFee": "-1"}, {"photoFee": "1.001"}, {"startDate": "2027-02-29"}, {"dueDate": "2028-02-30T10:30"}, {"clientId": "-3"}, {"rowStatus": "0"}, {"campaignName": strings.Repeat("x", 251)}, {"agencyBillboardIdDisplayFormat": "unknown"}, {"zipCodes": "1001"}, {"creativeContactEmail": "Display Name <person@example.invalid>"}, {"photoFee": "NaN"}} {
		v := valid
		v.Fields = fields
		if _, e = Normalize(v); e == nil {
			t.Fatal("invalid commercial fact accepted", fields)
		}
	}
	before := map[string]string{"campaignName": "Campaign", "agencyId": "2", "clientId": "3", "status": "2", "jobStatus": "1", "startDate": "2028-01-01", "endDate": "2028-01-28", "strength": "100"}
	after, changes, e := Merged(before, Command{Action: "stage", Fields: map[string]string{"status": "5"}})
	if e != nil || after["strength"] != "100" || after["jobStatus"] != "0" || len(changes) != 2 {
		t.Fatal("revert/hold business rules", after, changes, e)
	}
	before["strength"] = "10"
	after, _, e = Merged(before, Command{Action: "stage", Fields: map[string]string{"status": "5"}})
	if e != nil || after["strength"] != "75" {
		t.Fatal("hold floor", after, e)
	}
	before["endDate"] = "0000-00-00"
	if _, _, e = Merged(before, Command{Action: "edit", Fields: map[string]string{"campaignName": "Unrelated correction"}}); e != nil {
		t.Fatal("unrelated edit destroyed historical anomaly", e)
	}
	if _, _, e = Merged(before, Command{Action: "stage", Fields: map[string]string{"status": "2"}}); e == nil {
		t.Fatal("won without dates")
	}
	if _, _, e = Merged(before, Command{Action: "stage", Fields: map[string]string{"status": "3"}}); e == nil {
		t.Fatal("lost without reason")
	}
	if Comparable("photoFee", "0.125") != "0.125" {
		t.Fatal("source precision was silently rounded")
	}
	if Comparable("photoFee", "125.5") != "125.50" {
		t.Fatal("equivalent money presentation was not canonical")
	}
	copy := DuplicateDefaults(map[string]string{"campaignName": "Old", "status": "2", "jobStatus": "2", "externalId": "123", "agencyApproval": "1", "dateToContract": "2026-01-01", "quickbooksInvoiceNumber": "INV", "strength": "100"})
	if copy["status"] != "1" || copy["version"] != "1" || copy["externalId"] != "0" || copy["agencyApproval"] != "0" || copy["dateToContract"] != "" || copy["quickbooksInvoiceNumber"] != "" || copy["strength"] != "100" {
		t.Fatal("copy reused execution state", copy)
	}
}
