package contracts

import (
	"encoding/json"
	"os"
	"os/exec"
	"testing"
)

func TestOriginalBillingSQLFixtures(t *testing.T) {
	root := os.Getenv("DOA_CONTRACT_SORT_SOURCE")
	if root == "" {
		t.Skip("requires original source and read-only MySQL")
	}
	raw, e := exec.Command("php", "../../scripts/characterize_contract_finance.php", root).CombinedOutput()
	if e != nil {
		t.Fatalf("original financial SQL: %v %s", e, raw)
	}
	var cases []struct {
		Billing int    `json:"billing"`
		Vendor  string `json:"vendor"`
		Client  string `json:"client"`
	}
	if e = json.Unmarshal(raw, &cases); e != nil {
		t.Fatal(e, string(raw))
	}
	if len(cases) != 4 {
		t.Fatal("missing financial bases")
	}
	for _, c := range cases {
		for _, side := range []struct{ rate, spots, install, production, want string }{{"33.333331", "0.8", "12.50", "31.11111275", c.Vendor}, {"61.27", "1.5", "8.11", "9.13", c.Client}} {
			got, e := Cost(side.rate, "1.25", side.spots, side.install, side.production, c.Billing)
			n, err := Decimal(side.want)
			g, ge := Decimal(got)
			if e != nil || err != nil || ge != nil || DisplayMoney(n.FloatString(16)) != DisplayMoney(g.FloatString(16)) {
				t.Fatalf("billing %d: displayed amount %s differs from original %s: %v", c.Billing, got, side.want, e)
			}
			t.Logf("billing %d: exact Go %s; raw MySQL %s; displayed cents agree",c.Billing,got,side.want)
		}
	}
}
