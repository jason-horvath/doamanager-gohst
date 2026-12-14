package planner

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"testing"
)

func TestOriginalNearbyAudience(t *testing.T) {
	if os.Getenv("DOA_PHP_FEATURE_ORACLE") != "1" {
		t.Skip("explicit source pure-helper comparison")
	}
	rows := []map[string]float64{{"tab18Plus": 12000, "dailyEffectiveCirculation": 500}, {"tab18Plus": 0, "dailyEffectiveCirculation": 500}, {}, {"tab18Plus": -1, "dailyEffectiveCirculation": 100}, {"dailyEffectiveCirculation": 0}}
	raw, _ := json.Marshal(rows)
	cmd := exec.Command("php", "-d", "zend.exception_ignore_args=1", "../../scripts/characterize_planner_nearby.php", "../../../doamanager")
	cmd.Stdin = bytes.NewReader(raw)
	out, e := cmd.CombinedOutput()
	if e != nil {
		t.Fatal(e, string(out))
	}
	var original []struct {
		Impressions *float64 `json:"impressions"`
		Source      string   `json:"impressionsSource"`
	}
	if e = json.Unmarshal(out, &original); e != nil {
		t.Fatal(e)
	}
	for i, r := range rows {
		var tab, daily *float64
		if v, ok := r["tab18Plus"]; ok {
			tab = &v
		}
		if v, ok := r["dailyEffectiveCirculation"]; ok {
			daily = &v
		}
		got, source := NearbyAudience(tab, daily)
		want := original[i]
		mapped := map[string]string{"tab18Plus": "tab18_plus", "dec": "dec_28", "none": "unknown"}[want.Source]
		if source != mapped || (got == nil) != (want.Impressions == nil) || got != nil && *got != *want.Impressions {
			t.Fatal(i, got, source, want)
		}
	}
	t.Log("Original pure nearby audience helper agrees for TAB 18+, DEC ×28, unknown, zero and negative fallback fixtures; fractional preservation is an intentional native improvement")
}
