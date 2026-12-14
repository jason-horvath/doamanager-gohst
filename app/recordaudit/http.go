package recordaudit

import (
	"context"
	"gohst/app/models"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"
)

type actionWriter struct {
	http.ResponseWriter
	status int
}

func (w *actionWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }
func (w *actionWriter) WriteHeader(s int) {
	if w.status != 0 {
		return
	}
	w.status = s
	w.ResponseWriter.WriteHeader(s)
}
func (w *actionWriter) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.WriteHeader(200)
	}
	return w.ResponseWriter.Write(b)
}

// HTTP records deliberate actions without storing request bodies, query strings,
// bearer URLs, or background refreshes. Row mutations are audited atomically in SQL.
func HTTP(next http.Handler, save func(context.Context, models.AuditAction) error) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx, trace := NewRequest(r.Context(), w.Header().Get("X-Request-ID"))
		r = r.WithContext(ctx)
		response := &actionWriter{ResponseWriter: w}
		defer func() {
			failed := recover()
			if failed != nil && response.status == 0 {
				response.status = 500
			}
			if response.status == 0 {
				response.status = 200
			}
			if a, ok := requestAction(r, response, trace.Read()); ok {
				// Cancellation of a download/client request must not erase its access event.
				logctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
				e := save(logctx, a)
				cancel()
				if e != nil {
					slog.Error("action history unavailable", "request_id", a.RequestID, "error", e)
				}
			}
			if failed != nil {
				panic(failed)
			}
		}()
		next.ServeHTTP(response, r)
	})
}
func requestAction(r *http.Request, w *actionWriter, v Identity) (models.AuditAction, bool) {
	p := r.URL.Path
	a := models.AuditAction{ActorKind: v.Kind, ActorLabel: "Anonymous", RequestID: v.RequestID, Method: r.Method, Status: w.status, Route: r.Pattern}
	if v.AccountID > 0 {
		id := v.AccountID
		a.ActorID = &id
		a.ActorLabel = "Account " + strconv.FormatInt(id, 10)
	}
	// Authentication is mounted through StripPrefix, so use fixed safe routes here.
	if p == "/auth/login" && r.Method == "POST" {
		a.Route = "POST /auth/login"
		a.Action = "login_failed"
		if v.AccountID > 0 && w.status < 400 {
			a.Action = "login"
		}
		return a, true
	}
	if p == "/auth/logout" && r.Method == "POST" {
		a.Route = "POST /auth/logout"
		a.Action = "logout"
		return a, true
	}
	if a.Route == "" || a.Route == "GET /" || a.Route == "/" || v.AccountID == 0 {
		return a, false
	}
	if strings.HasPrefix(p, "/static/") || strings.HasPrefix(p, "/brand/") {
		return a, false
	}
	if r.Method == "GET" || r.Method == "HEAD" {
		if r.Method == "HEAD" {
			return a, false
		}
		for _, suffix := range []string{"/count", "/recent", "/more", "/progress", "/status", "/badge"} {
			if strings.HasSuffix(p, suffix) {
				return a, false
			}
		}
		download := w.Header().Get("Content-Disposition") != ""
		if !download && (p == "/api/v1/downloads" || strings.HasPrefix(p, "/api/v1/downloads/") && len(strings.Split(strings.Trim(p, "/"), "/")) == 4) {
			return a, false
		}
		html := strings.Contains(w.Header().Get("Content-Type"), "text/html")
		if !download && !html && w.status < 400 {
			return a, false
		}
		// API GETs are mostly polling; only deliberate file delivery is retained.
		if strings.HasPrefix(p, "/api/") && !download && w.status < 400 {
			return a, false
		}
		a.Action = "view"
		if download {
			a.Action = "download"
		}
		if w.status >= 400 {
			a.Action = "access_denied"
		}
	} else {
		if r.Method != "POST" && r.Method != "PUT" && r.Method != "PATCH" && r.Method != "DELETE" {
			return a, false
		}
		a.Action = "submit"
		if w.status >= 400 {
			a.Action = "rejected"
		}
	}
	segments := strings.Split(strings.Trim(p, "/"), "/")
	for i, s := range segments {
		if i+1 >= len(segments) {
			continue
		}
		id, e := strconv.ParseInt(segments[i+1], 10, 64)
		if e != nil || id <= 0 {
			continue
		}
		switch s {
		case "campaigns":
			a.CampaignID = &id
			fallthrough
		case "companies", "contacts", "inventory", "activity", "downloads", "documents":
			a.ResourceType = s
			a.ResourceID = strconv.FormatInt(id, 10)
		}
	}
	return a, true
}
