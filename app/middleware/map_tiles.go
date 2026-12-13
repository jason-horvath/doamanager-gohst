package middleware

import (
	"net/http"
	"strings"
)

// MapTiles permits the application's chosen public tile images on map feature
// route groups. The framework remains provider-agnostic; other CSP directives
// and unrelated page policies stay intact.
func MapTiles(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		policy := w.Header().Get("Content-Security-Policy")
		directives := strings.Split(policy, ";")
		for i, raw := range directives {
			fields := strings.Fields(raw)
			if len(fields) == 0 || fields[0] != "img-src" {
				continue
			}
			found := false
			for _, v := range fields[1:] {
				if v == "https://tile.openstreetmap.org" {
					found = true
				}
			}
			if !found {
				directives[i] = strings.TrimSpace(raw) + " https://tile.openstreetmap.org"
				w.Header().Set("Content-Security-Policy", strings.Join(directives, ";"))
			}
			break
		}
		next.ServeHTTP(w, r)
	})
}
