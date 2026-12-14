package recordaudit

import (
	"context"
	"gohst/app/models"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestHTTPActions(t *testing.T) {
	for _, tt := range []struct {
		name, method, path, content, disposition string
		status                                   int
		bind                                     bool
		want                                     string
	}{
		{"login", "POST", "/auth/login?next=secret-token", "text/html", "", 303, true, "login"},
		{"failed login", "POST", "/auth/login", "text/html", "", 303, false, "login_failed"},
		{"record view", "GET", "/campaigns/123?private_key=hide", "text/html", "", 200, true, "view"},
		{"download", "GET", "/api/v1/campaigns/123/pdfs/5/file?secret=hide", "application/pdf", "attachment; filename=test.pdf", 200, true, "download"},
		{"poll", "GET", "/api/v1/downloads", "application/json", "", 200, true, ""},
		{"count", "GET", "/notifications/count", "application/json", "", 200, true, ""},
		{"fragment refresh", "GET", "/notifications/recent", "text/html", "", 200, true, ""},
		{"forbidden", "GET", "/audit", "text/plain", "", 403, true, "access_denied"},
		{"mutation", "POST", "/campaigns/123/notes", "text/html", "", 303, true, "submit"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var got []models.AuditAction
			mux := http.NewServeMux()
			mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
				r.Pattern = "GET /campaigns/{id}"
				if tt.bind {
					BindAuthenticated(r.Context(), models.StaffProfile{ID: 71, AuthVersion: 1, Role: "admin"})
				}
				w.Header().Set("Content-Type", tt.content)
				w.Header().Set("Content-Disposition", tt.disposition)
				w.WriteHeader(tt.status)
			})
			h := HTTP(mux, func(_ context.Context, a models.AuditAction) error { got = append(got, a); return nil })
			response := httptest.NewRecorder()
			response.Header().Set("X-Request-ID", "server-correlation")
			h.ServeHTTP(response, httptest.NewRequest(tt.method, tt.path, strings.NewReader("password=do-not-store")))
			if tt.want == "" {
				if len(got) != 0 {
					t.Fatal("poll logged")
				}
				return
			}
			if len(got) != 1 || got[0].Action != tt.want {
				t.Fatal("wrong action", got)
			}
			a := got[0]
			if strings.Contains(a.Route, "secret") || strings.Contains(a.Route, "password") || strings.Contains(a.Route, "?") {
				t.Fatal("unsafe URL recorded")
			}
			if a.RequestID != "server-correlation" {
				t.Fatal("correlation lost")
			}
			if tt.bind && (a.ActorID == nil || *a.ActorID != 71) {
				t.Fatal("authenticated identity lost")
			}
		})
	}
}
