package creative

import (
	"net/url"
	"strings"
)

// SourceAssetKey normalizes only known DOA document aliases. File extensions
// do not identify ownership: imported TIFFs and extensionless artwork are valid
// downloads, and the controller chooses a safe response type after sniffing.
func SourceAssetKey(value string) string {
	u, e := url.Parse(strings.TrimSpace(value))
	if e != nil || u.RawQuery != "" || u.Fragment != "" || strings.Contains(u.Path, "\\") {
		return ""
	}
	if u.IsAbs() && u.Scheme != "http" && u.Scheme != "https" {
		return ""
	}
	if u.Host != "" && u.Hostname() != "doamanager.com" && u.Hostname() != "www.doamanager.com" {
		return ""
	}
	key := strings.TrimPrefix(u.Path, "/")
	for _, p := range []string{"../DOA/", "DOA/", "./"} {
		key = strings.TrimPrefix(key, p)
	}
	if strings.HasPrefix(key, "../documents/") {
		key = strings.TrimPrefix(key, "../")
	}
	if !strings.HasPrefix(key, "documents/") {
		return ""
	}
	for _, p := range strings.Split(key, "/") {
		if p == "" || p == ".." || strings.HasPrefix(p, ".") || strings.ContainsAny(p, "\r\n\x00") {
			return ""
		}
	}
	return key
}
