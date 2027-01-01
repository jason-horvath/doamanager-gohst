package render

import (
	"gohst/internal/config"
	"strings"
	"testing"
)

func TestPageAssetsRemainScoped(t *testing.T) {
	manifest := config.Manifest{
		stylesheetEntry: {File: "assets/site.css", IsEntry: true},
		"login.ts":      {File: "js/login.js", IsEntry: true, Imports: []string{"shared"}, CSS: []string{"assets/login.css", "assets/site.css"}},
		"shared":        {File: "js/shared.js", CSS: []string{"assets/shared.css"}},
		"planner.ts":    {File: "js/planner.js", IsEntry: true, CSS: []string{"assets/planner.css"}},
	}
	url := func(s string) string { return "/static/dist/" + s }
	home, err := manifestHead(manifest, []string{stylesheetEntry}, url)
	if err != nil || strings.Contains(home, "script") {
		t.Fatalf("home loaded JavaScript: %s %v", home, err)
	}
	login, err := manifestHead(manifest, []string{stylesheetEntry, "login.ts", "login.ts"}, url)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"site.css", "shared.css", "login.css", "login.js"} {
		if strings.Count(login, want) != 1 {
			t.Errorf("missing/duplicate %s in %s", want, login)
		}
	}
	if strings.Contains(login, "planner") || strings.Contains(login, "shared.js") {
		t.Fatal("unselected entry or dependency entry emitted as script")
	}
	if _, err := manifestHead(manifest, []string{"missing.ts"}, url); err == nil {
		t.Fatal("missing manifest entry ignored")
	}
	manifest["bad"] = config.ManifestEntry{File: "../private.js"}
	if _, err := manifestHead(manifest, []string{"bad"}, url); err == nil {
		t.Fatal("unsafe manifest path accepted")
	}
}
