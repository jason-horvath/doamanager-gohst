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
