package services

import (
	"net/url"
	"strings"
	"unicode"
)

// ReturnPath accepts only an application-relative destination. Checking the
// parsed path also rejects encoded network paths and browser backslash tricks.
func ReturnPath(raw string) string {
	const fallback = "/dashboard"
	if raw == "" || strings.ContainsRune(raw, '\\') || strings.ContainsFunc(raw, unicode.IsControl) {
		return fallback
	}
	u, err := url.Parse(raw)
	if err != nil || u.IsAbs() || u.Host != "" || u.Opaque != "" || u.Fragment != "" {
		return fallback
	}
	if !strings.HasPrefix(u.Path, "/") || strings.HasPrefix(u.Path, "//") || strings.ContainsRune(u.Path, '\\') || strings.ContainsFunc(u.Path, unicode.IsControl) {
		return fallback
	}
	if u.Path == "/auth" || strings.HasPrefix(u.Path, "/auth/") || strings.HasPrefix(u.Path, "/api/") {
		return fallback
	}
	return u.RequestURI()
}
