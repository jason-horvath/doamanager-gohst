package services

import (
	"bytes"
	"encoding/json"
	"gohst/app/proximity"
	"math"
	"os"
	"os/exec"
	"testing"
)

func TestProximityFilteringAndInvalidInputs(t *testing.T) {
	d := proximity.Report{Query: proximity.Query{Page: 1, Status: "outside", Sort: "distance"}, All: []proximity.Board{}}
	for i := 0; i < 120; i++ {
		distance := float64(i)
		d.All = append(d.All, proximity.Board{ID: int64(i), Status: "outside", Match: proximity.Match{Miles: &distance}})
	}
	FinishProximity(&d)
	if d.Total != 120 || len(d.Rows) != 50 || d.Outside != 120 {
		t.Fatal("Full-cohort pagination wrong")
	}
	for _, q := range []proximity.Query{{Radius: math.NaN()}, {Radius: 501}, {ListID: -1}, {Sort: "arbitrary"}, {Page: -1}} {
		if _, e := NormalizeProximity(q); e == nil {
			t.Fatal("Invalid input accepted", q)
		}
	}
	if safeCSV(" =SUM(A1)") != "' =SUM(A1)" {
		t.Fatal("CSV formula text executable")
	}
}
func TestOriginalFrozenMapDistance(t *testing.T) {
	if os.Getenv("DOA_PHP_FEATURE_ORACLE") != "1" {
		t.Skip("Explicit source helper oracle")
	}
	cases := [][4]float64{{40, -74, 40.5, -74.1}, {0, 179.9, 0, -179.9}, {89.9, 1, 89.8, -90}, {-33.8, 151.2, 40, -74}}
	raw, _ := json.Marshal(cases)
	cmd := exec.Command("php", "../../scripts/characterize_proximity.php", "../../../doamanager")
	cmd.Stdin = bytes.NewReader(raw)
	out, e := cmd.CombinedOutput()
	if e != nil {
		t.Fatal(e, string(out))
	}
	var distances []float64
	if e = json.Unmarshal(out, &distances); e != nil {
		t.Fatal(e)
	}
	for i, c := range cases {
		got := PDFMiles(c[0], c[1], c[2], c[3])
		if math.Abs(got-distances[i]) > 0.00001 {
			t.Fatal("Frozen map distance convention differs", got, distances[i])
		}
	}
}
