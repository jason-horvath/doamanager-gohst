package controllers

import (
	"errors"
	"fmt"
	appmiddleware "gohst/app/middleware"
	"gohst/app/models"
	"gohst/app/services"
	"gohst/internal/middleware"
	"gohst/internal/ratelimit"
	"gohst/internal/session"
	"gohst/views/components"
	"gohst/views/pages"
	"net/http"
	"strconv"
	"strings"
)

type ActivityController struct {
	*AppController
	accounts *services.AccountService
	activity *services.ActivityService
}

func NewActivityController(accounts *services.AccountService, activity *services.ActivityService) *ActivityController {
	c := &ActivityController{NewAppController(), accounts, activity}
	c.SetWorkspaceLayout()
	return c
}
func (c *ActivityController) RegisterRoutes() http.Handler {
	mux := http.NewServeMux()
	limiter := ratelimit.NewAPIDefaultLimiter(ratelimit.NewStore())
	for _, prefix := range []string{"", "/api/v1"} {
		mux.HandleFunc("GET "+prefix+"/activity", c.Index)
		mux.HandleFunc("GET "+prefix+"/activity/types", c.Types)
		mux.HandleFunc("GET "+prefix+"/activity/{id}", c.Event)
		mux.Handle("POST "+prefix+"/activity/{id}/share", limiter.Middleware(http.HandlerFunc(c.Share)))
		mux.HandleFunc("GET "+prefix+"/activity/entities/{kind}/{entityID}", c.Entity)
		mux.HandleFunc("GET "+prefix+"/notifications", c.Inbox)
		mux.HandleFunc("GET "+prefix+"/notifications/count", c.Count)
		mux.HandleFunc("GET "+prefix+"/notifications/settings", c.Settings)
		method := "POST"
		if prefix != "" {
			method = "PATCH"
		}
		mux.Handle(method+" "+prefix+"/notifications/settings", limiter.Middleware(http.HandlerFunc(c.SaveSettings)))
		mux.HandleFunc("POST "+prefix+"/notifications/{id}/read", c.MarkOne)
		mux.HandleFunc("POST "+prefix+"/notifications/read-all", c.MarkAll)
		mux.HandleFunc("GET "+prefix+"/campaigns/{id}/activity", c.Campaign)
	}
	mux.HandleFunc("GET /notifications/recent", c.Recent)
	mux.HandleFunc("GET /activity/more", c.More)
	mux.HandleFunc("GET /activity/media/{id}/{index}", c.Image)
	mux.HandleFunc("GET /activity/{id}/document", c.Document)
	return middleware.Chain(mux, appmiddleware.MapTiles, session.SM.SessionMiddleware, middleware.MaxBodySize(256*1024), middleware.CSRF, middleware.NoCacheHeaders)
}
func activityFilter(r *http.Request) (models.ActivityFilter, error) {
	q := r.URL.Query()
	f := models.ActivityFilter{Category: q.Get("category"), EventType: q.Get("event_type"), EntityKind: q.Get("entity_kind"), Actor: q.Get("actor"), ActorType: q.Get("actor_type"), Query: q.Get("q"), Date: q.Get("date"), Context: q.Get("context")}
	for key, target := range map[string]*int64{"before_id": &f.BeforeID, "campaign_id": &f.CampaignID} {
		if raw := q.Get(key); raw != "" {
			v, e := strconv.ParseInt(raw, 10, 64)
			if e != nil {
				return f, services.ErrInvalidFilter
			}
			*target = v
		}
	}
	if raw := q.Get("entity_id"); raw != "" {
		v, e := strconv.ParseInt(raw, 10, 64)
		if e != nil {
			return f, services.ErrInvalidFilter
		}
		f.EntityID = &v
	}
	if raw := q.Get("limit"); raw != "" {
		v, e := strconv.Atoi(raw)
		if e != nil {
			return f, services.ErrInvalidFilter
		}
		f.Limit = v
	}
	return f, nil
}
func (c *ActivityController) feed(w http.ResponseWriter, r *http.Request, entity bool, campaign bool, partial bool) {
	actor, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	f, err := activityFilter(r)
	if err != nil {
		c.failure(w, r, err)
		return
	}
	title := "Workstream"
	if entity {
		f.EntityKind = r.PathValue("kind")
		v, e := strconv.ParseInt(r.PathValue("entityID"), 10, 64)
		if e != nil {
			c.failure(w, r, services.ErrInvalidFilter)
			return
		}
		f.EntityID = &v
		title = strings.ReplaceAll(f.EntityKind, "_", " ") + " #" + strconv.FormatInt(v, 10)
	}
	if campaign {
		f.CampaignID = pathID(r)
		if f.CampaignID <= 0 {
			c.failure(w, r, services.ErrNotFound)
			return
		}
		title = fmt.Sprintf("Campaign #%d activity", f.CampaignID)
	}
	p, err := c.activity.List(r.Context(), actor, f)
	if err != nil {
		c.failure(w, r, err)
		return
	}
	if isAPI(r) {
		c.JSON(w, 200, map[string]any{"data": p})
		return
	}
	if partial {
		c.RenderPartial(w, r, components.ActivityStream(p))
		return
	}
	c.Render(w, r, pages.ActivityPage(title, p))
}
func (c *ActivityController) Index(w http.ResponseWriter, r *http.Request) {
	c.feed(w, r, false, false, false)
}
func (c *ActivityController) More(w http.ResponseWriter, r *http.Request) {
	c.feed(w, r, false, false, true)
}
func (c *ActivityController) Entity(w http.ResponseWriter, r *http.Request) {
	c.feed(w, r, true, false, false)
}
func (c *ActivityController) Campaign(w http.ResponseWriter, r *http.Request) {
	c.feed(w, r, false, true, false)
}
func (c *ActivityController) Event(w http.ResponseWriter, r *http.Request) {
	actor, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	e, err := c.activity.Event(r.Context(), actor, pathID(r))
	if err != nil {
		c.failure(w, r, err)
		return
	}
	if isAPI(r) {
		c.JSON(w, 200, map[string]any{"data": e})
		return
	}
	users, err := c.activity.Users(r.Context(), actor)
	if err != nil {
		c.failure(w, r, err)
		return
	}
	c.Render(w, r, pages.ActivityEventPage(e, users, actor.ID))
}
func (c *ActivityController) Types(w http.ResponseWriter, r *http.Request) {
	actor, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	catalog, err := c.activity.Catalog(r.Context(), actor)
	if err != nil {
		c.failure(w, r, err)
		return
	}
	if isAPI(r) {
		c.JSON(w, 200, map[string]any{"data": catalog})
		return
	}
	c.Render(w, r, pages.ActivityTypesPage(catalog))
}
func (c *ActivityController) inbox(w http.ResponseWriter, r *http.Request, partial bool) {
	actor, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	before := int64(0)
	limit := 20
	var err error
	if v := r.URL.Query().Get("before_id"); v != "" {
		before, err = strconv.ParseInt(v, 10, 64)
		if err != nil {
			c.failure(w, r, services.ErrInvalidFilter)
			return
		}
	}
	if partial {
		limit = 8
	} else if v := r.URL.Query().Get("limit"); v != "" {
		limit, err = strconv.Atoi(v)
		if err != nil {
			c.failure(w, r, services.ErrInvalidFilter)
			return
		}
	}
	p, err := c.activity.Inbox(r.Context(), actor, before, limit)
	if err != nil {
		c.failure(w, r, err)
		return
	}
	if isAPI(r) {
		c.JSON(w, 200, map[string]any{"data": p})
		return
	}
	if partial {
		c.RenderPartial(w, r, components.NotificationPanel(p))
		return
	}
	c.Render(w, r, pages.NotificationInboxPage(p))
}
func (c *ActivityController) Inbox(w http.ResponseWriter, r *http.Request)  { c.inbox(w, r, false) }
func (c *ActivityController) Recent(w http.ResponseWriter, r *http.Request) { c.inbox(w, r, true) }
func (c *ActivityController) Count(w http.ResponseWriter, r *http.Request) {
	actor, ok := c.staff(w, r, c.accounts, true)
	if !ok {
		return
	}
	p, err := c.activity.Counts(r.Context(), actor)
	if err != nil {
		c.failure(w, r, err)
		return
	}
	c.JSON(w, 200, map[string]any{"data": map[string]int64{"unread": p.Unread, "through_id": p.ThroughID}})
}
func (c *ActivityController) Settings(w http.ResponseWriter, r *http.Request) {
	actor, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	p, err := c.activity.Settings(r.Context(), actor)
	if err != nil {
		c.failure(w, r, err)
		return
	}
	if isAPI(r) {
		c.JSON(w, 200, map[string]any{"data": p})
		return
	}
	c.Render(w, r, pages.NotificationSettingsPage(p, ""))
}
func (c *ActivityController) SaveSettings(w http.ResponseWriter, r *http.Request) {
	actor, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	var change models.NotificationChanges
	if isAPI(r) {
		if decodeChanges(r, &change) != nil {
			c.JSON(w, 400, map[string]string{"error": "Send revision, default_scope and per-event overrides."})
			return
		}
	} else {
		if r.ParseForm() != nil {
			c.failure(w, r, services.ErrInvalidFilter)
			return
		}
		change.Revision, _ = strconv.ParseInt(r.PostForm.Get("revision"), 10, 64)
		change.DefaultScope = r.PostForm.Get("default_scope")
		change.Overrides = map[string]*string{}
		for key, values := range r.PostForm {
			if strings.HasPrefix(key, "scope.") {
				value := values[0]
				if value == "inherit" {
					change.Overrides[strings.TrimPrefix(key, "scope.")] = nil
				} else {
					change.Overrides[strings.TrimPrefix(key, "scope.")] = &value
				}
			}
		}
	}
	result, err := c.activity.SaveSettings(r.Context(), actor, change)
	if err != nil {
		var invalid *services.ValidationError
		if !isAPI(r) && (errors.Is(err, services.ErrConflict) || errors.As(err, &invalid)) {
			current, readErr := c.activity.Settings(r.Context(), actor)
			if readErr != nil {
				c.failure(w, r, readErr)
				return
			}
			current.Revision = change.Revision
			current.DefaultScope = change.DefaultScope
			for key, value := range change.Overrides {
				if value == nil {
					delete(current.Overrides, key)
				} else {
					current.Overrides[key] = *value
				}
			}
			status, message := 422, "Choose valid notification settings."
			if errors.Is(err, services.ErrConflict) {
				status, message = 409, "These settings changed. Reload the current settings before saving again."
			}
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(status)
			c.Render(w, r, pages.NotificationSettingsPage(current, message))
			return
		}
		if errors.As(err, &invalid) {
			c.JSON(w, 422, map[string]string{"error": invalid.Error()})
			return
		}
		c.failure(w, r, err)
		return
	}
	if isAPI(r) {
		c.JSON(w, 200, map[string]any{"data": result})
		return
	}
	session.FromContext(r.Context()).SetFlash("success", "Notification settings saved.")
	c.Redirect(w, r, "/notifications/settings", 303)
}
func (c *ActivityController) mark(w http.ResponseWriter, r *http.Request, all bool) {
	actor, ok := c.staff(w, r, c.accounts, true)
	if !ok {
		return
	}
	ids := []int64{}
	through := int64(0)
	if all {
		if isAPI(r) {
			var body struct {
				ThroughID int64 `json:"through_id"`
			}
			if decodeChanges(r, &body) != nil {
				c.failure(w, r, services.ErrInvalidFilter)
				return
			}
			through = body.ThroughID
		} else {
			if r.ParseForm() != nil {
				c.failure(w, r, services.ErrInvalidFilter)
				return
			}
			through, _ = strconv.ParseInt(r.PostForm.Get("through_id"), 10, 64)
		}
	} else {
		ids = append(ids, pathID(r))
	}
	count, err := c.activity.MarkRead(r.Context(), actor, ids, through)
	if err != nil {
		c.failure(w, r, err)
		return
	}
	if isAPI(r) || strings.Contains(r.Header.Get("Accept"), "application/json") {
		c.JSON(w, 200, map[string]any{"data": map[string]int64{"unread": count}})
		return
	}
	c.Redirect(w, r, "/notifications", 303)
}
func (c *ActivityController) MarkOne(w http.ResponseWriter, r *http.Request) { c.mark(w, r, false) }
func (c *ActivityController) MarkAll(w http.ResponseWriter, r *http.Request) { c.mark(w, r, true) }
func (c *ActivityController) Share(w http.ResponseWriter, r *http.Request) {
	actor, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	var body models.ShareActivity
	if isAPI(r) {
		if decodeChanges(r, &body) != nil {
			c.failure(w, r, services.ErrInvalidFilter)
			return
		}
	} else {
		if r.ParseForm() != nil {
			c.failure(w, r, services.ErrInvalidFilter)
			return
		}
		for _, raw := range r.PostForm["user_ids"] {
			v, err := strconv.ParseInt(raw, 10, 64)
			if err != nil {
				c.failure(w, r, services.ErrInvalidFilter)
				return
			}
			body.UserIDs = append(body.UserIDs, v)
		}
	}
	if err := c.activity.Share(r.Context(), actor, pathID(r), body.UserIDs); err != nil {
		c.failure(w, r, err)
		return
	}
	if isAPI(r) {
		c.JSON(w, 200, map[string]bool{"shared": true})
		return
	}
	session.FromContext(r.Context()).SetFlash("success", "Activity shared.")
	c.Redirect(w, r, "/activity/"+strconv.FormatInt(pathID(r), 10), 303)
}
func (c *ActivityController) asset(w http.ResponseWriter, r *http.Request, document bool) {
	actor, ok := c.staff(w, r, c.accounts, true)
	if !ok {
		return
	}
	index := 0
	if !document {
		var err error
		index, err = strconv.Atoi(r.PathValue("index"))
		if err != nil {
			c.failure(w, r, services.ErrNotFound)
			return
		}
	}
	f, info, err := c.activity.Asset(r.Context(), actor, pathID(r), index, document)
	if err != nil {
		c.failure(w, r, err)
		return
	}
	defer f.Close()
	w.Header().Set("Content-Type", info.MIME)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if document {
		if r.URL.Query().Get("preview") == "1" && info.MIME == "application/pdf" {
			w.Header().Set("Content-Disposition", "inline")
		} else {
			w.Header().Set("Content-Disposition", "attachment")
		}
	}
	http.ServeContent(w, r, info.Name, info.Modified, f)
}
func (c *ActivityController) Image(w http.ResponseWriter, r *http.Request)    { c.asset(w, r, false) }
func (c *ActivityController) Document(w http.ResponseWriter, r *http.Request) { c.asset(w, r, true) }
