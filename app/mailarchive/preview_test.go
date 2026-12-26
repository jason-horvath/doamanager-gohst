package mailarchive

import (
	"strings"
	"testing"
)

func TestArchivePreviewInert(t *testing.T) {
	raw := `<html><head><meta http-equiv="refresh" content="0;url=https://track.invalid"><style>@import "https://track.invalid/font";</style></head><body style="color:#123"><h1 onclick="alert(1)">Original</h1><img src="https://track.invalid/open" srcset="https://track.invalid/2 2x"><table><tr><td style="padding:10px">Details</td></tr></table><a href="javascript:alert(1)">Action</a><svg><a xlink:href="https://track.invalid">SVG</a></svg><iframe srcdoc="<script>alert(1)</script>"></iframe><form action="https://track.invalid"><button>Submit</button></form><div style="background-image:image-set('https://track.invalid/x')">Text</div><script>parent.alert(1)</script></body></html>`
	out := Preview(raw)
	for _, forbidden := range []string{"track.invalid", "<script", "<iframe", "<form", "onclick", "srcset", "href=", "@import", "image-set"} {
		if strings.Contains(out, forbidden) {
			t.Fatal("Active source survived preview", forbidden)
		}
	}
	for _, want := range []string{"<h1>Original</h1>", "padding:10px", "color:#123", "Details"} {
		if !strings.Contains(out, want) {
			t.Fatal("Passive layout removed", want)
		}
	}
	if !strings.Contains(raw, "track.invalid") {
		t.Fatal("Original source was mutated")
	}
}
