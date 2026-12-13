package media

import (
	"encoding/json"
	"gohst/app/models"
	"os"
	"testing"
)

func TestSourceMarkupParity(t *testing.T) {
	raw, e := os.ReadFile("testdata_margin.json")
	if e != nil {
		t.Fatal(e)
	}
	var fixture struct {
		Cases []struct{ Base, Margin, Expected string }
	}
	if e = json.Unmarshal(raw, &fixture); e != nil {
		t.Fatal(e)
	}
	if len(fixture.Cases) < 50 {
		t.Fatal("missing source cases")
	}
	for _, c := range fixture.Cases {
		n, e := markup(c.Base, c.Margin)
		if e != nil || n.Cmp(Zero(c.Expected)) != 0 {
			t.Fatal(c, n, e)
		}
	}
}
func TestMediaPricingUsesExactCentsAndSeparateCostBases(t *testing.T) {
	e := models.MediaEntry{Values: map[string]string{"vendorQuote": "123.45", "production": "19.99", "install": "1.25", "clientRate": "200.00", "agencyCommission": "10", "agencyPay": "20", "clientProductionCost": "50", "clientInstallCost": "10", "doaProfit": "56.55"}}
	p, err := Price(e, models.MediaPricing{MediaMargin: "20", ProductionMargin: "50", InstallMargin: "0", IncludeInstall: true, IncludeProduction: true, IncludePhoto: true, Rule: "standard"}, models.MediaSettings{PhotoFee: "118", MinimumDiscount: "0"})
	if err != nil {
		t.Fatal(err)
	}
	if p.Value("clientRate") != "314.24" || p.Value("clientProductionCost") != "50" || p.Value("clientInstallCost") != "1.25" || p.Value("agencyPay") != "31.42" || p.Value("doaProfit") != "159.37" {
		t.Fatal(p.Values)
	}
	if e.Value("clientRate") != "200.00" {
		t.Fatal("preview mutated source values")
	}
	p, err = Price(e, models.MediaPricing{MediaMargin: "20", Rule: "discount-agency"}, models.MediaSettings{PhotoFee: "118", MinimumDiscount: "15"})
	if err != nil || p.Value("clientRate") != "425" {
		t.Fatal("discount agency bucket", p.Values, err)
	}
}
func TestMediaCreditsCommissionAndValidation(t *testing.T) {
	e := models.MediaEntry{Values: map[string]string{"clientRate": "10.05", "vendorQuote": "0", "agencyCommission": "10", "agencyPay": "0", "production": "0", "install": "0", "clientProductionCost": "0", "clientInstallCost": "0", "doaProfit": "9.05"}}
	p, err := Manual(e, map[string]string{"vendorQuote": "-12.25", "spots": "0"})
	if err != nil || p.Value("agencyPay") != "1.01" || p.Value("doaProfit") != "21.29" || p.Value("spots") != "1" {
		t.Fatal(p.Values, err)
	}
	if len(ValidateFields(map[string]string{"vendorQuote": "NaN", "status": "1", "spots": "-1", "agencyCommission": "101"})) != 4 {
		t.Fatal("unsafe price fields accepted")
	}
	if _, err = Price(e, models.MediaPricing{MediaMargin: "100"}, models.MediaSettings{}); err == nil {
		t.Fatal("100 percent margin accepted")
	}
}

func TestMissingFinancialFactsStayUnknown(t *testing.T) {
	e := models.MediaEntry{Values: map[string]string{"clientRate": "100", "vendorQuote": "", "agencyPay": "", "doaProfit": ""}}
	Describe(&e)
	if e.CalculatedProfit != "" || e.AncillaryProfit != "" || e.LowMargin {
		t.Fatal("missing amounts treated as zero", e)
	}
	if _, err := Price(e, models.MediaPricing{MediaMargin: "20"}, models.MediaSettings{}); err == nil {
		t.Fatal("missing cost silently priced as zero")
	}
	if _, err := Manual(e, map[string]string{"clientRate": "150"}); err == nil {
		t.Fatal("profit inferred from missing costs")
	}
}

func TestExplicitZeroCommissionAndMissingBundledCosts(t *testing.T) {
	e := models.MediaEntry{Values: map[string]string{"clientRate": "100", "vendorQuote": "50", "agencyCommission": "10", "agencyPay": "10"}}
	p, err := Price(e, models.MediaPricing{Commission: "0"}, models.MediaSettings{})
	if err != nil || p.Value("agencyPay") != "0" || p.Value("doaProfit") != "50.00" {
		t.Fatal("explicit zero commission", p.Values, err)
	}
	for _, choice := range []models.MediaPricing{{MediaMargin: "20", IncludeInstall: true}, {MediaMargin: "20", IncludeProduction: true}, {MediaMargin: "20", IncludePhoto: true}} {
		if _, err := Price(e, choice, models.MediaSettings{}); err == nil {
			t.Fatal("missing bundled cost treated as zero", choice)
		}
	}
	p, err = Manual(e, map[string]string{"spots": "00"})
	if err != nil || p.Value("spots") != "1" {
		t.Fatal("zero spot normalization", p.Values, err)
	}
}
