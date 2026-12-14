// Package richtext defines the application's single HTML trust boundary.
package richtext

import (
	stdhtml "html"
	"regexp"
	"strings"

	"github.com/microcosm-cc/bluemonday"
	"golang.org/x/net/html"
)

var tags = regexp.MustCompile(`(?i)</?(?:p|div|br|strong|b|em|i|u|s|strike|ul|ol|li|h[1-6]|blockquote|pre|code|a|table|thead|tbody|tr|td|th|hr|span|font)(?:\s|/?>)`)
var policy = func() *bluemonday.Policy {
	p := bluemonday.NewPolicy()
	p.AllowElements("p", "div", "br", "strong", "b", "em", "i", "u", "s", "strike", "ul", "ol", "li", "h1", "h2", "h3", "h4", "h5", "h6", "blockquote", "pre", "code", "a", "table", "thead", "tbody", "tfoot", "tr", "td", "th", "hr", "span", "sup", "sub")
	p.AllowAttrs("href", "title").OnElements("a")
	p.AllowURLSchemes("http", "https", "mailto", "tel")
	p.RequireParseableURLs(true)
	p.RequireNoFollowOnLinks(true)
	p.AllowAttrs("colspan", "rowspan").Matching(regexp.MustCompile(`^[1-9][0-9]?$`)).OnElements("td", "th")
	p.AllowAttrs("start").Matching(regexp.MustCompile(`^[1-9][0-9]{0,5}$`)).OnElements("ol")
	p.AllowStyles("text-align").Matching(regexp.MustCompile(`^(left|center|right|justify)$`)).OnElements("p", "div", "h1", "h2", "h3", "h4", "h5", "h6", "td", "th")

	p.AllowStyles("color", "background-color").Matching(regexp.MustCompile(`(?i)^(#[0-9a-f]{3,8}|[a-z]{1,20}|rgba?\([0-9., %]+\)|hsla?\([0-9., %]+\))$`)).Globally()
	p.AllowStyles("font-weight").Matching(regexp.MustCompile(`^(normal|bold|bolder|lighter|[1-9]00)$`)).Globally()
	p.AllowStyles("font-style").Matching(regexp.MustCompile(`^(normal|italic|oblique)$`)).Globally()
	p.AllowStyles("text-decoration").Matching(regexp.MustCompile(`^(none|underline|line-through|underline line-through)$`)).Globally()
	p.AllowStyles("font-size").Matching(regexp.MustCompile(`^[0-9]{1,3}(\.[0-9]{1,2})?(px|pt|em|rem|%)$`)).Globally()
	p.AllowStyles("font-family").Matching(regexp.MustCompile(`^[a-zA-Z0-9 ,"'-]{1,150}$`)).Globally()
	p.AllowStyles("line-height").Matching(regexp.MustCompile(`^(normal|[0-9]{1,3}(\.[0-9]{1,2})?(px|pt|em|rem|%)?)$`)).Globally()
	return p
}()

// HTML preserves semantic source formatting, while plain legacy text gets
// escaped with explicit line breaks. Original archive values are never rewritten.
func HTML(source string) string {
	if !tags.MatchString(source) {
		source = strings.ReplaceAll(stdhtml.EscapeString(source), "\n", "<br>")
	}
	return policy.Sanitize(legacyTypography(source))
}

// CleanHTML is used for newly edited HTML; plain text is also valid input.
func CleanHTML(source string) string { return HTML(source) }

// Translate old editor typography into the semantic/style representation used
// by Tiptap. The allowlist still validates every resulting style and URL.
func legacyTypography(source string) string {
	lower := strings.ToLower(source)
	if !strings.Contains(lower, "<font") && !strings.Contains(lower, "align=") {
		return source
	}
	nodes, err := html.ParseFragment(strings.NewReader(source), nil)
	if err != nil {
		return source
	}
	var visit func(*html.Node)
	visit = func(n *html.Node) {
		if n.Type == html.ElementNode {
			attrs := []html.Attribute{}
			styles := []string{}
			font := n.Data == "font"
			for _, a := range n.Attr {
				if a.Key == "style" {
					styles = append(styles, a.Val)
					continue
				}
				if a.Key == "align" {
					styles = append(styles, "text-align:"+a.Val)
					continue
				}
				if font {
					switch a.Key {
					case "color":
						styles = append(styles, "color:"+a.Val)
						continue
					case "face":
						styles = append(styles, "font-family:"+a.Val)
						continue
					case "size":
						sizes := map[string]string{"1": "10px", "2": "13px", "3": "16px", "4": "18px", "5": "24px", "6": "32px", "7": "48px"}
						if size := sizes[a.Val]; size != "" {
							styles = append(styles, "font-size:"+size)
						}
						continue
					}
				}
				attrs = append(attrs, a)
			}
			if font {
				n.Data = "span"
				n.DataAtom = 0
			}
			if len(styles) > 0 {
				attrs = append(attrs, html.Attribute{Key: "style", Val: strings.Join(styles, ";")})
			}
			n.Attr = attrs
		}
		for child := n.FirstChild; child != nil; child = child.NextSibling {
			visit(child)
		}
	}
	var out strings.Builder
	for _, n := range nodes {
		visit(n)
		if err = html.Render(&out, n); err != nil {
			return source
		}
	}
	return out.String()
}
