package planner

import "testing"

func TestMapPreferenceValidation(t *testing.T) {
	for _, p := range []MapPreferences{{Scope: "global"}, {Selection: "apply_media"}, {Eligibility: "unknown"}, {Layers: []string{"candidate", "candidate"}}, {Layers: []string{"arbitrary"}}} {
		if NormalizeMapPreferences(&p) == nil {
			t.Fatal("Accepted invalid map preference", p)
		}
	}
	p := MapPreferences{}
	if e := NormalizeMapPreferences(&p); e != nil || len(p.Layers) != 7 || p.Scope != "all" || p.Selection != "add" {
		t.Fatal(p, e)
	}
	p = MapPreferences{Layers: []string{}}
	if e := NormalizeMapPreferences(&p); e != nil || len(p.Layers) != 0 {
		t.Fatal("Empty layer selection lost", p, e)
	}
	if _, e := NormalizeCardQuery(CardQuery{FocusID: -1}); e == nil {
		t.Fatal("Negative focus accepted")
	}
}

func TestLargeFrozenAnchorOverlayIsExplicitlyFocused(t *testing.T) {
	d := MapWorkbench{Anchors: []Anchor{}, Boards: []MapBoard{}}
	for i := 0; i < 13000; i++ {
		d.Anchors = append(d.Anchors, Anchor{ID: int64(i + 1), Latitude: 25 + float64(i/200)*.6, Longitude: -125 + float64(i%200)*.3})
	}
	lat, lon := 25.0, -125.0
	d.Boards = []MapBoard{{ID: 1, Latitude: &lat, Longitude: &lon}}
	FocusMapAnchors(&d)
	if d.AnchorTotal != 13000 || len(d.Anchors) != 1 || d.Anchors[0].ID != 1 || len(d.Warnings) == 0 {
		t.Fatal("Large overlay silently truncated or expanded", d.AnchorTotal, len(d.Anchors))
	}
}
