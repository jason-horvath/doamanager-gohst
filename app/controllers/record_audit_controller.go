package controllers

import (
	"database/sql"
	"errors"
	"gohst/app/models"
	"gohst/app/services"
	"gohst/internal/middleware"
	"gohst/internal/session"
	"gohst/views/pages"
	"log/slog"
	"net/http"
	"strconv"
	"time"
)

type AuditController struct {
	*AppController
	accounts *services.AccountService
	audit    *services.AuditService
}

func NewAuditController(a *services.AccountService, s *services.AuditService) *AuditController {
	c := &AuditController{NewAppController(), a, s}
	c.SetWorkspaceLayout()
	return c
}
func (c *AuditController) RegisterRoutes() http.Handler {
	mux := http.NewServeMux()
	for _, p := range []string{"", "/api/v1"} {
		mux.HandleFunc("GET "+p+"/audit", c.Index)
		mux.HandleFunc("GET "+p+"/audit/{eventID}", c.Event)
	}
	return middleware.Chain(mux, session.SM.SessionMiddleware, middleware.NoCacheHeaders)
}
func auditFilter(r *http.Request) (models.AuditFilter, error) {
	q := r.URL.Query()
	f := models.AuditFilter{View: q.Get("view"), Relation: q.Get("relation"), Action: q.Get("action"), RequestID: q.Get("request_id")}
	if k := q.Get("key"); k != "" {
		f.Key = []byte(k)
	}
	for k, v := range map[string]*int64{"document_id": &f.DocumentID, "actor_id": &f.ActorID, "campaign_id": &f.CampaignID, "before_id": &f.BeforeID} {
		if raw := q.Get(k); raw != "" {
			n, e := strconv.ParseInt(raw, 10, 64)
			if e != nil {
				return f, services.ErrInvalidFilter
			}
			*v = n
		}
	}
	for k, v := range map[string]**time.Time{"from": &f.From, "until": &f.Until} {
		if raw := q.Get(k); raw != "" {
			t, e := time.Parse("2006-01-02", raw)
			if e != nil {
				return f, services.ErrInvalidFilter
			}
			if k == "until" {
				t = t.AddDate(0, 0, 1)
			}
			*v = &t
		}
	}
	return f, nil
}
func (c *AuditController) Index(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	f, e := auditFilter(r)
	if e != nil {
		c.auditError(w, r, e)
		return
	}
	p, e := c.audit.List(r.Context(), a, f)
	if e != nil {
		c.auditError(w, r, e)
		return
	}
	if isAPI(r) {
		c.JSON(w, 200, p)
		return
	}
	c.Render(w, r, pages.AuditPage(p))
}
func (c *AuditController) Event(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	id, e := strconv.ParseInt(r.PathValue("eventID"), 10, 64)
	if e != nil {
		c.auditError(w, r, services.ErrInvalidFilter)
		return
	}
	event, e := c.audit.Event(r.Context(), a, id)
	if e != nil {
		c.auditError(w, r, e)
		return
	}
	p, e := c.audit.List(r.Context(), a, models.AuditFilter{Relation: event.Relation, Key: event.Key})
	if e != nil {
		c.auditError(w, r, e)
		return
	}
	if isAPI(r) {
		c.JSON(w, 200, map[string]any{"event": event, "metadata": p.Metadata})
		return
	}
	c.Render(w, r, pages.RecordAuditEventPage(event, p.Metadata))
}
func (c *AuditController) auditError(w http.ResponseWriter, r *http.Request, e error) {
	status := 500
	message := "Record history is temporarily unavailable."
	if errors.Is(e, services.ErrInvalidFilter) {
		status = 400
		message = "Check the history filters and complete record key."
	} else if errors.Is(e, sql.ErrNoRows) {
		status = 404
		message = "History entry not found."
	} else {
		slog.Error("record history unavailable", "error", e)
	}
	if isAPI(r) {
		c.JSON(w, status, map[string]string{"error": message})
		return
	}
	http.Error(w, message, status)
}
