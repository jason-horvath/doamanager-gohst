package richtext

import (
	"strings"
	"testing"
)

func TestHTMLPreservesFormattingAndStripsActiveContent(t *testing.T) {
	source := `<p onclick="alert(1)">Brief <strong>bold</strong> <em>italic</em><u>underline</u></p><ol start="3"><li>First</li><li>Second</li></ol><table><tr><th>Market</th><td colspan="2">ZIP</td></tr></table><script>alert(1)</script><img src=x onerror=alert(1)><a href="javascript:alert(1)">bad</a><a href="https://example.com">good</a>`
	result := HTML(source)
	for _, want := range []string{"<p>", "<strong>bold</strong>", "<em>italic</em>", "<u>underline</u>", `<ol start="3">`, `<li>First</li>`, "<table>", `colspan="2"`, `href="https://example.com"`} {
		if !strings.Contains(result, want) {
			t.Errorf("format lost: %s", want)
		}
	}
	for _, bad := range []string{"onclick", "onerror", "<script", "<img", "javascript:"} {
		if strings.Contains(result, bad) {
			t.Errorf("unsafe content retained: %s", bad)
		}
	}
	if HTML("A < B & C\nNext") != "A &lt; B &amp; C<br>Next" {
		t.Fatal("plain text changed meaning")
	}
	if HTML(result) != result {
		t.Fatal("sanitization is not idempotent")
	}
}
func TestHTMLAlignmentAndUnsafeStyles(t *testing.T) {
	result := HTML(`<p style="text-align:center;position:fixed;color:red">Centered</p><p style="background:url(javascript:alert(1))">Text</p><iframe src="https://example.com"></iframe>`)
	if !strings.Contains(result, "text-align: center") {
		t.Fatal("alignment lost")
	}
	if strings.Contains(result, "position") || strings.Contains(result, "javascript") || strings.Contains(result, "iframe") {
		t.Fatal("active styling or embed retained")
	}
}

func TestLegacyTypography(t *testing.T) {
	result := HTML(`<p align="center"><font face="Arial" color="#336699" size="4">Legacy</font> <span style="font-weight:700;font-style:italic;text-decoration:underline;position:fixed">copy</span></p>`)
	for _, want := range []string{"text-align: center", "font-family: Arial", "color: #336699", "font-size: 18px", "font-weight: 700", "font-style: italic", "text-decoration: underline"} {
		if !strings.Contains(result, want) {
			t.Errorf("legacy formatting lost: %s", want)
		}
	}
	if strings.Contains(result, "position:") || strings.Contains(result, "<font") {
		t.Fatal("legacy font or active layout escaped normalization")
	}
	if HTML(result) != result {
		t.Fatal("legacy conversion not stable")
	}
}
