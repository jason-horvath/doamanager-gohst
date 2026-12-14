package planner

import (
	"encoding/json"
	"os"
	"os/exec"
	"testing"
)

func TestOriginalExplorerControls(t *testing.T) {
	if os.Getenv("DOA_PHP_FEATURE_ORACLE") != "1" {
		t.Skip("explicit original UI function characterization")
	}
	body, e := exec.Command("node", "../../scripts/characterize_planner_explorer.mjs", "../../../doamanager").CombinedOutput()
	if e != nil {
		t.Fatal(e, string(body))
	}
	var source struct {
		SortKeys   []string `json:"sort_keys"`
		RowFilters []string `json:"row_filters"`
		NullsLast  bool     `json:"nulls_last_both_directions"`
		ZIPCases   int      `json:"zip_cases"`
	}
	if e = json.Unmarshal(body, &source); e != nil {
		t.Fatal(e)
	}
	names := map[string]string{"rank": "rank", "aiScore": "score", "askingPrice": "cost", "cpm": "cpm", "impressions": "impressions", "distanceMiles": "distance", "unitNumber": "unit", "dmaShort": "market", "locationName": "location", "vendorName": "vendor", "tier": "tier"}
	if len(source.SortKeys) != 11 || len(source.RowFilters) != 12 || !source.NullsLast || source.ZIPCases != 6 {
		t.Fatal(source)
	}
	for _, key := range source.SortKeys {
		native, ok := names[key]
		if !ok {
			t.Fatal("Unmapped original sort", key)
		}
		for _, direction := range []string{"asc", "desc"} {
			if _, e = NormalizeCardQuery(CardQuery{Sort: native, Direction: direction}); e != nil {
				t.Fatal(key, direction, e)
			}
		}
	}
	t.Log("All eleven original sort controls mapped; isolated original null-last ordering, membership layers and six ZIP-filter cases characterized. Inclusive checked/current semantics and unknown-history handling are intentional native corrections.")
}
