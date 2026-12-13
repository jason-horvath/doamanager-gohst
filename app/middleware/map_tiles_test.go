package middleware

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestMapTilesPreservesCSPAndOnlyAddsImageOrigin(t *testing.T) {
	for _, policy := range []string{"default-src 'self'; img-src 'self' data:; script-src 'self'; connect-src 'self'; form-action 'self'", "img-src 'self' https://tile.openstreetmap.org; script-src 'self'", "default-src 'self'; script-src 'self'", ""} {
		w := httptest.NewRecorder()
		w.Header().Set("Content-Security-Policy", policy)
		called := false
		h := MapTiles(MapTiles(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { called = true })))
		h.ServeHTTP(w, httptest.NewRequest("GET", "/campaigns/1/map", nil))
		if !called {
			t.Fatal("request not forwarded")
		}
		got := w.Header().Get("Content-Security-Policy")
		if strings.Contains(policy, "img-src") {
			if strings.Count(got, "https://tile.openstreetmap.org") != 1 {
				t.Fatal("tile origin missing or duplicated", got)
			}
			for _, directive := range []string{"script-src 'self'", "connect-src 'self'", "form-action 'self'"} {
				if strings.Contains(policy, directive) && !strings.Contains(got, directive) {
					t.Fatal("unrelated CSP changed", got)
				}
			}
		} else if got != policy {
			t.Fatal("unowned policy invented", got)
		}
	}
}
