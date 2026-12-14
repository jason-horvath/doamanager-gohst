package production

import (
	"encoding/json"
	"gohst/app/models"
	"testing"
	"time"
)

func TestProductionBoundsAndReportOwnership(t *testing.T) {
	for _, bad := range []string{"1e100000000", "1/2", "-1", "0", "1,000", "1000001", "NaN"} {
		if Positive(bad, false) {
			t.Fatal("unsafe decimal", bad)
		}
	}
	if !Positive("168.25", false) || Positive("1.25", true) || !Positive("2.00", true) {
		t.Fatal("production decimals")
	}
	o := models.ProductionOrder{ProviderID: "PRINTER-7", CreatedAt: time.Now().Add(-time.Hour), Snapshot: models.ProductionSnapshot{Lines: []models.ProductionLine{{Key: "assignment:1"}, {Key: "legacy:1"}}}}
	r := models.ProductionReport{OrderID: "PRINTER-7", ObservedAt: time.Now(), Lines: []models.ProductionStatusLine{{LineKey: "assignment:1", VendorLine: "1", Status: "Print", Quantity: "1", AddressValidated: "2026-12-12T15:04:05.123Z"}, {LineKey: "assignment:1", VendorLine: "2", Status: "Prepress", Quantity: "2"}, {LineKey: "legacy:1", VendorLine: "1", Status: "Shipped"}}}
	if e := ValidateReport(o, r); e != nil {
		t.Fatal(e)
	}
	r.Lines[1].VendorLine = "1"
	if e := ValidateReport(o, r); e == nil {
		t.Fatal("duplicate child accepted")
	}
	r.Lines[1].VendorLine = "2"
	r.Lines[1].LineKey = "assignment:99"
	if e := ValidateReport(o, r); e == nil {
		t.Fatal("foreign line accepted")
	}
	r.Lines[1].LineKey = "assignment:1"
	r.OrderID = "OTHER"
	if e := ValidateReport(o, r); e == nil {
		t.Fatal("foreign order accepted")
	}
}

func TestProductionSnapshotHashUsesCanonicalFacts(t *testing.T) {
	a := Hash(map[string]any{"campaign_id": 9, "future_field": "Retain this original fact"})
	b := Hash(json.RawMessage(`{"future_field":"Retain this original fact","campaign_id":9}`))
	if a != b {
		t.Fatal("snapshot checksum depends on JSON object order")
	}
	o := models.ProductionOrder{SnapshotRaw: json.RawMessage(`{"campaign_id":9,"future_field":"Retain this original fact"}`)}
	if Hash(o.CapturedJSON()) != a {
		t.Fatal("typed view discarded original snapshot fields")
	}
}
