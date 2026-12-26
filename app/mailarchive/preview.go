package mailarchive

import (
	"bytes"
	"golang.org/x/net/html"
	"strings"
)

// Preview keeps passive email layout while removing active content and external resources.
// Original bytes remain immutable in the archive and its authenticated JSON download.
func Preview(source string) string {
	doc, e := html.Parse(strings.NewReader(source))
	if e != nil {
		return ""
	}
	blocked := map[string]bool{"script": true, "iframe": true, "frame": true, "frameset": true, "object": true, "embed": true, "applet": true, "link": true, "meta": true, "base": true, "style": true, "form": true, "input": true, "button": true, "textarea": true, "select": true, "audio": true, "video": true, "source": true, "track": true}
	uri := map[string]bool{"src": true, "srcset": true, "href": true, "action": true, "formaction": true, "poster": true, "background": true, "ping": true, "data": true, "codebase": true, "manifest": true}
	var clean func(*html.Node)
	clean = func(n *html.Node) {
		for child := n.FirstChild; child != nil; {
			next := child.NextSibling
			if child.Type == html.ElementNode && blocked[child.Data] {
				n.RemoveChild(child)
				child = next
				continue
			}
			attrs := child.Attr[:0]
			for _, a := range child.Attr {
				key := strings.ToLower(a.Key)
				v := strings.ToLower(strings.TrimSpace(a.Val))
				if strings.HasPrefix(key, "on") || key == "srcdoc" || uri[key] {
					continue
				}
				if key == "style" && (strings.Contains(v, "url") || strings.ContainsAny(v, "\\@") || strings.Contains(v, "expression") || strings.Contains(v, "binding") || strings.Contains(v, "://") || strings.Contains(v, "//")) {
					continue
				}
				attrs = append(attrs, a)
			}
			child.Attr = attrs
			clean(child)
			child = next
		}
	}
	clean(doc)
	var out bytes.Buffer
	if html.Render(&out, doc) != nil {
		return ""
	}
	return out.String()
}
