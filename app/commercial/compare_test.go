package commercial

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestCommercialVersionComparison(t *testing.T) {
	old := Version{Payload: json.RawMessage(`{"media":[{"id":1,"data":{"clientRate":"100.00"}},{"id":2,"data":{"status":1}}],"locations":[{"role":"target","list_id":4}],"markets":[{"id":7},{"id":7}]}`)}
	next := Version{Payload: json.RawMessage(`{"media":[{"id":1,"data":{"clientRate":"120.00"}},{"id":3,"data":{"status":1}}],"locations":[{"role":"target","list_id":4}],"markets":[{"id":7},{"id":7}]}`)}
	d := Compare(old, next)
	for _, g := range d {
		if g.Key == "media" {
			if g.Before != 2 || g.After != 2 || g.Added != 1 || g.Removed != 1 || g.Changed != 1 || !strings.Contains(g.Samples[0].Summary, "clientRate") {
				t.Fatal("independent row/price comparison", g)
			}
		}
		if g.Key == "markets" && (g.Before != 2 || g.After != 2 || g.Added+g.Removed+g.Changed != 0) {
			t.Fatal("source duplicates lost", g)
		}
	}
	rows := []map[string]any{}
	for i := 0; i < 2500; i++ {
		rows = append(rows, map[string]any{"id": i + 1, "data": map[string]string{"clientRate": "100"}})
	}
	raw, _ := json.Marshal(map[string]any{"media": rows})
	d = Compare(Version{Payload: json.RawMessage(`{}`)}, Version{Payload: raw})
	for _, g := range d {
		if g.Key == "media" && (g.Added != 2500 || len(g.Samples) != 25) {
			t.Fatal("comparison was truncated or unbounded", g)
		}
	}
}
