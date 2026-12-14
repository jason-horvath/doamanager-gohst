package planner

import (
	"bytes"
	"encoding/json"
	"math"
	"os"
	"os/exec"
	"testing"
)

func TestOriginalSignalFeatureVectors(t *testing.T) {
	if os.Getenv("DOA_PHP_FEATURE_ORACLE") != "1" {
		t.Skip("explicit original PHP feature-vector comparison")
	}
	s := calculationFixture()
	s.Anchors = nil
	s.Criteria.Periods = "1.5"
	s.Criteria.RadiusMiles = .5
	s.Criteria.ZIPs = []string{"00101"}
	s.ZIPCentroids = []Anchor{{Latitude: 40.01, Longitude: -75}}
	if e := BuildFeatures(&s); e != nil {
		t.Fatal(e)
	}
	rows := []map[string]any{}
	for _, b := range s.Candidates {
		rows = append(rows, map[string]any{"billboardId": b.Board.ID, "marketId": 1, "typeId": 1, "latitude": *b.Board.Latitude, "longitude": *b.Board.Longitude, "height": b.Board.Height, "width": b.Board.Width, "impressions": *b.Impressions, "targetZipMatch": false, "availability": map[string]any{"spots": 1, "cost": map[string]any{"totalPerPeriod": 100, "productionCost": 0, "installationCost": 0}}})
	}
	input := map[string]any{"centroid_cache": map[string]any{"00101": []map[string]float64{{"lat": 40.01, "lng": -75}}}, "rows": rows, "plan": map[string]any{"criteria": map[string]any{"campaign": map[string]any{"coverageTypeId": 2}, "dates": map[string]any{"startDate": "2027-01-01", "endDate": "2027-01-28", "periods": 1.5}, "budget": map[string]any{"oohBudget": 300}, "proximity": map[string]any{"locationRadius1": .5, "tierUnitCounts": map[string]int{"numBB10": 3}}, "geo": map[string]any{"zipCodes": []string{"00101"}, "marketIds": []int{1}}, "advertisingTypes": map[string]any{"allowed": []int{1}}}}}
	raw, _ := json.Marshal(input)
	command := exec.Command("php", "-d", "zend.exception_ignore_args=1", "../../scripts/characterize_signal_features.php", "../../../doamanager")
	command.Stdin = bytes.NewReader(raw)
	out, e := command.CombinedOutput()
	if e != nil {
		t.Fatal(e, string(out))
	}
	var original []map[string]any
	if e = json.Unmarshal(out, &original); e != nil {
		t.Fatal(e, string(out))
	}
	for i, b := range s.Candidates {
		for key, expected := range original[i] {
			actual := value(b.Features[key])
			want := 0.0
			switch v := expected.(type) {
			case float64:
				want = v
			case bool:
				if v {
					want = 1
				}
			}
			if math.Abs(actual-want) > 1e-3 {
				t.Fatalf("board %d feature %s original=%v native=%v", b.Board.ID, key, want, actual)
			}
		}
	}
	t.Log("Original PHP and native numeric feature vectors agree, including market-relative values and sub-mile ZIP radius")
}
