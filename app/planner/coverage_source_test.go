package planner

import (
	"bytes"
	"encoding/json"
	"gohst/app/models"
	"math"
	"os"
	"os/exec"
	"testing"
)

func TestOriginalCoverageSetArithmetic(t *testing.T) {
	if os.Getenv("DOA_PHP_FEATURE_ORACLE") != "1" {
		t.Skip("explicit source coverage characterization")
	}
	entries := []Entry{{ID: 11, UnitID: 1, Status: 1}, {ID: 12, UnitID: 2, Status: 1}, {ID: 13, UnitID: 3, Status: 2}}
	cases := []struct{ ids []int64 }{{[]int64{1, 3, 4}}, {[]int64{1, 2, 3, 4}}, {[]int64{2}}}
	input := []map[string]any{}
	for _, c := range cases {
		input = append(input, map[string]any{"existing": []map[string]int64{{"billboardId": 1, "proposalStatus": 1}, {"billboardId": 2, "proposalStatus": 1}, {"billboardId": 3, "proposalStatus": 2}}, "selected": c.ids})
	}
	raw, _ := json.Marshal(input)
	cmd := exec.Command("php", "-d", "zend.exception_ignore_args=1", "../../scripts/characterize_planner_coverage.php", "../../../doamanager")
	cmd.Stdin = bytes.NewReader(raw)
	output, e := cmd.CombinedOutput()
	if e != nil {
		t.Fatal(e, string(output))
	}
	var original []map[string]float64
	if e = json.Unmarshal(output, &original); e != nil {
		t.Fatal(e, string(output))
	}
	cards := []Candidate{}
	for id := int64(1); id <= 4; id++ {
		cards = append(cards, Candidate{Board: models.MediaBoard{ID: id}, Eligible: true, TotalCost: "1.00"})
	}
	for i, c := range cases {
		counts := Impact(Run{}, entries, nil, cards, c.ids, CoverageQuery{Page: 1, State: "all"}, true).Counts
		got := map[string]float64{"aiSelectedCount": float64(counts.Planned), "existingCount": float64(counts.Existing), "activeCount": float64(counts.Active), "removedCount": float64(counts.Unused), "overlapCount": float64(counts.Kept), "removedOverlapCount": float64(counts.Restored), "allOverlapCount": float64(counts.ExistingPicked), "aiCoveragePct": math.Round(*counts.PlanExistingPercent*10) / 10, "proposalCoveragePct": math.Round(*counts.ActiveMatchPercent*10) / 10, "allCoveragePct": math.Round(*counts.AllExistingPercent*10) / 10, "missedByAiCount": float64(counts.Omitted)}
		for key, want := range original[i] {
			if got[key] != want {
				t.Fatal(i, key, got[key], want)
			}
		}
	}
	t.Log("Native baseline coverage matches original active/Unused/new membership counts and percentage denominators; duplicate and unknown-status corrections are tested separately")
}
