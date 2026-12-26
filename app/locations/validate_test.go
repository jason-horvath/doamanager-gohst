package locations

import (
	"gohst/app/grid"
	"testing"
)

func TestLocationCoordinatesAndImportIdentityText(t *testing.T) {
	for _, in := range []Input{{Name: "Zero meridian", Latitude: "0.2", Longitude: "0", Kind: 2}, {Address: "Address pending geocoding", Kind: 2}, {Name: "Equator", Latitude: "0", Longitude: "12", Kind: 2}} {
		p, issues := NormalizePoint(in)
		if len(issues) > 0 {
			t.Fatal(issues)
		}
		if in.Latitude != "" && p.Latitude == nil {
			t.Fatal("Valid zero-axis coordinate lost")
		}
	}
	for _, in := range []Input{{Name: "Missing pair", Latitude: "1"}, {Name: "NaN", Latitude: "NaN", Longitude: "2"}, {Name: "Infinity", Latitude: "2", Longitude: "Infinity"}, {Name: "Sentinel", Latitude: "0", Longitude: "0"}} {
		if _, issues := NormalizePoint(in); len(issues) == 0 {
			t.Fatal("Invalid coordinates accepted", in)
		}
	}
	b := grid.Book{Sheets: []grid.Sheet{{Name: "Points", Rows: [][]string{{"\uFEFFName", "Store Number", "ZIP", "Latitude", "Longitude"}, {"Store, West", "00021", "00123", "0.2", "0"}}}}}
	b, e := InspectBook(b)
	if e != nil {
		t.Fatal(e)
	}
	rows, e := ParseRows(b, 0, GuessMapping(b.Sheets[0].Headers))
	if e != nil || len(rows) != 1 || rows[0].Point.Number != "00021" || rows[0].Point.Postal != "00123" || len(rows[0].Issues) > 0 {
		t.Fatal("Identifiers or zero-axis coordinates changed", rows, e)
	}
	if _, e = ParseRows(b, 0, map[string]int{"name": 0, "address": 0}); e == nil {
		t.Fatal("Duplicate mappings accepted")
	}
}
func TestCoordinateProvenanceAndSparseImport(t *testing.T) {
	lat, lon := 40.0, -75.0
	id := int64(99)
	old := Point{Name: "Original", Number: "0001", Address: "11 Main", City: "Town", State: "PA", Postal: "00123", Country: "US", Kind: 3, MarketID: 42, Latitude: &lat, Longitude: &lon, GeocodeID: &id, CoordinateOrigin: "geocodio"}
	renamed := old
	renamed.Name = "New name"
	if !SameCoordinateBasis(old, renamed) {
		t.Fatal("Name-only edit invalidated coordinate basis")
	}
	changed := old
	changed.City = "Other city"
	if SameCoordinateBasis(old, changed) {
		t.Fatal("Address edit retained obsolete coordinate basis")
	}
	merged := MergeMappedPoint(old, Point{Name: "Imported name", Number: "0001"}, map[string]int{"name": 0, "number": 1})
	if merged.Name != "Imported name" || merged.Address != old.Address || merged.Country != old.Country || merged.Kind != 3 || merged.MarketID != 42 || merged.GeocodeID == nil || *merged.GeocodeID != 99 || merged.Latitude == nil || *merged.Latitude != lat || merged.CoordinateOrigin != "geocodio" {
		t.Fatal("Sparse import erased existing metadata/provenance", merged)
	}
}
