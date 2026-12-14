package controllers

import (
	"errors"
	appmiddleware "gohst/app/middleware"
	"gohst/app/planner"
	"gohst/app/services"
	"gohst/internal/middleware"
	"gohst/internal/ratelimit"
	"gohst/internal/session"
	"gohst/views/pages"
	"net/http"
	"path"
	"strconv"
)

type PlannerController struct {
	*AppController
	accounts *services.AccountService
	planner  *services.PlannerService
}

func NewPlannerController(a *services.AccountService, s *services.PlannerService) *PlannerController {
	c := &PlannerController{NewAppController(), a, s}
	c.SetWorkspaceLayout()
	return c
}
func (c *PlannerController) RegisterRoutes() http.Handler {
	m := http.NewServeMux()
	limit := ratelimit.NewAPIDefaultLimiter(ratelimit.NewStore())
	for _, p := range []string{"", "/api/v1"} {
		base := p + "/campaigns/{id}/planner"
		m.HandleFunc("GET "+base, c.Index)
		m.Handle("POST "+base+"/runs", limit.Middleware(http.HandlerFunc(c.Request)))
		m.HandleFunc("GET "+base+"/runs/{runID}", c.Job)
		m.HandleFunc("GET "+base+"/runs/{runID}/baseline", c.Baseline)
		m.Handle("GET "+base+"/runs/{runID}/map-workbench", limit.Middleware(http.HandlerFunc(c.MapWorkbench)))
		m.Handle("GET "+base+"/runs/{runID}/discovery/nearby", limit.Middleware(http.HandlerFunc(c.DiscoveryNearby)))
		m.Handle("GET "+base+"/runs/{runID}/discovery", limit.Middleware(http.HandlerFunc(c.Discovery)))
		m.Handle("GET "+base+"/runs/{runID}/coverage", limit.Middleware(http.HandlerFunc(c.Coverage)))
		m.Handle("GET "+base+"/runs/{runID}/nearby", limit.Middleware(http.HandlerFunc(c.Nearby)))
		m.HandleFunc("GET "+base+"/runs/{runID}/review", c.Review)
		m.Handle("GET "+base+"/runs/{runID}/engine-comparison", limit.Middleware(http.HandlerFunc(c.EngineComparison)))
		m.Handle("POST "+base+"/runs/{runID}/review", limit.Middleware(http.HandlerFunc(c.SaveReview)))
		m.Handle("GET "+base+"/runs/{runID}/compare", limit.Middleware(http.HandlerFunc(c.Compare)))
		m.Handle("GET "+base+"/runs/{runID}/map", limit.Middleware(http.HandlerFunc(c.Map)))
		m.Handle("GET "+base+"/runs/{runID}/cards", limit.Middleware(http.HandlerFunc(c.Cards)))
		for _, action := range []string{"cancel", "archive", "retry", "apply"} {
			m.Handle("POST "+base+"/runs/{runID}/"+action, limit.Middleware(http.HandlerFunc(c.Command)))
		}
	}
	return middleware.Chain(m, appmiddleware.MapTiles, session.SM.SessionMiddleware, middleware.MaxBodySize(256<<10), middleware.CSRF, middleware.NoCacheHeaders)
}
func plannerID(r *http.Request) int64 {
	n, _ := strconv.ParseInt(r.PathValue("runID"), 10, 64)
	return n
}
func (c *PlannerController) Index(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	page := 1
	var e error
	if raw := r.URL.Query().Get("page"); raw != "" {
		page, e = strconv.Atoi(raw)
		if e != nil {
			c.failure(w, r, services.ErrInvalidFilter)
			return
		}
	}
	d, e := c.planner.Page(r.Context(), a, pathID(r), page)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	if isAPI(r) {
		c.JSON(w, 200, map[string]any{"data": d})
		return
	}
	run := plannerID(r)
	if raw := r.URL.Query().Get("run"); raw != "" {
		run, e = strconv.ParseInt(raw, 10, 64)
		if e != nil || run <= 0 {
			c.failure(w, r, services.ErrInvalidFilter)
			return
		}
	}
	if run > 0 {
		if _, e = c.planner.Job(r.Context(), a, pathID(r), run); e != nil {
			c.failure(w, r, e)
			return
		}
	}
	d.RequestKey = contractKey()
	c.Render(w, r, pages.PlannerPage(d, run))
}
func (c *PlannerController) Request(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, true)
	if !ok {
		return
	}
	var input planner.Request
	if e := decodeChanges(r, &input); e != nil {
		c.failure(w, r, services.ErrInvalidFilter)
		return
	}
	j, e := c.planner.Request(r.Context(), a, pathID(r), input)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	c.JSON(w, 202, map[string]any{"data": j})
}
func (c *PlannerController) Job(w http.ResponseWriter, r *http.Request) {
	if !isAPI(r) {
		c.Index(w, r)
		return
	}
	a, ok := c.staff(w, r, c.accounts, true)
	if !ok {
		return
	}
	j, e := c.planner.Job(r.Context(), a, pathID(r), plannerID(r))
	if e != nil {
		c.failure(w, r, e)
		return
	}
	c.JSON(w, 200, map[string]any{"data": j})
}
func (c *PlannerController) Cards(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, true)
	if !ok {
		return
	}
	q := planner.CardQuery{Direction: r.URL.Query().Get("direction"), ZIP: r.URL.Query().Get("zip"), History: r.URL.Query().Get("history"), Tier: r.URL.Query().Get("tier"), Variant: r.URL.Query().Get("variant"), State: r.URL.Query().Get("state"), Sort: r.URL.Query().Get("sort"), Query: r.URL.Query().Get("q")}
	if raw := r.URL.Query().Get("review_revision"); raw != "" {
		revision, e := strconv.ParseInt(raw, 10, 64)
		if e != nil {
			c.failure(w, r, services.ErrInvalidFilter)
			return
		}
		q.ReviewRevision = &revision
	}
	if raw := r.URL.Query().Get("include_ids"); raw != "" {
		if raw != "1" && raw != "0" {
			c.failure(w, r, services.ErrInvalidFilter)
			return
		}
		q.IncludeIDs = raw == "1"
	}
	var e error
	for key, v := range map[string]*int64{"focus_id": &q.FocusID, "market_id": &q.MarketID, "vendor_id": &q.VendorID} {
		if raw := r.URL.Query().Get(key); raw != "" {
			*v, e = strconv.ParseInt(raw, 10, 64)
			if e != nil {
				c.failure(w, r, services.ErrInvalidFilter)
				return
			}
		}
	}
	if raw := r.URL.Query().Get("page"); raw != "" {
		q.Page, e = strconv.Atoi(raw)
		if e != nil {
			c.failure(w, r, services.ErrInvalidFilter)
			return
		}
	}
	d, e := c.planner.Cards(r.Context(), a, pathID(r), plannerID(r), q)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	c.JSON(w, 200, map[string]any{"data": d})
}
func (c *PlannerController) Command(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, true)
	if !ok {
		return
	}
	action := path.Base(r.URL.Path)
	var e error
	switch action {
	case "apply":
		var input planner.Command
		if e = decodeChanges(r, &input); e == nil {
			var result planner.Receipt
			result, e = c.planner.Apply(r.Context(), a, pathID(r), plannerID(r), input)
			if e == nil {
				c.JSON(w, 200, map[string]any{"data": result})
				return
			}
		}
	case "retry":
		var input planner.Request
		if e = decodeChanges(r, &input); e == nil {
			input.RetryOf = plannerID(r)
			var j planner.Run
			j, e = c.planner.Request(r.Context(), a, pathID(r), input)
			if e == nil {
				c.JSON(w, 202, map[string]any{"data": j})
				return
			}
		}
	case "cancel", "archive":
		e = c.planner.Cancel(r.Context(), a, pathID(r), plannerID(r), action == "archive")
		if e == nil {
			c.JSON(w, 200, map[string]bool{"ok": true})
			return
		}
	default:
		e = services.ErrInvalidFilter
	}
	c.failure(w, r, e)
}
func (c *PlannerController) failure(w http.ResponseWriter, r *http.Request, e error) {
	var v *services.ValidationError
	if errors.As(e, &v) {
		c.JSON(w, 422, map[string]any{"error": "Review the planning request.", "fields": v.Fields})
		return
	}
	c.AppController.failure(w, r, e)
}

func (c *PlannerController) Map(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, true)
	if !ok {
		return
	}
	d, e := c.planner.MapVariant(r.Context(), a, pathID(r), plannerID(r), r.URL.Query().Get("variant"))
	if e != nil {
		c.failure(w, r, e)
		return
	}
	c.JSON(w, 200, map[string]any{"data": d})
}

func (c *PlannerController) Baseline(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, true)
	if !ok {
		return
	}
	v, e := c.planner.Baseline(r.Context(), a, pathID(r), plannerID(r))
	if e != nil {
		c.failure(w, r, e)
		return
	}
	c.JSON(w, 200, map[string]any{"data": v})
}
