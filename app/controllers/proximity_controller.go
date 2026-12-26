package controllers

import (
	"fmt"
	"gohst/app/proximity"
	"gohst/app/services"
	"gohst/internal/middleware"
	"gohst/internal/ratelimit"
	"gohst/internal/session"
	"gohst/views/pages"
	"net/http"
	"strconv"
)

type ProximityController struct {
	*AppController
	accounts *services.AccountService
	service  *services.ProximityService
}

func NewProximityController(a *services.AccountService, s *services.ProximityService) *ProximityController {
	c := &ProximityController{NewAppController(), a, s}
	c.SetWorkspaceLayout()
	return c
}
func (c *ProximityController) RegisterRoutes() http.Handler {
	m := http.NewServeMux()
	limit := ratelimit.NewAPIDefaultLimiter(ratelimit.NewStore())
	for _, prefix := range []string{"", "/api/v1"} {
		base := prefix + "/campaigns/{id}/proximity"
		m.HandleFunc("GET "+base, c.Page)
		m.Handle("GET "+base+"/export.csv", limit.Middleware(http.HandlerFunc(c.Export)))
		m.Handle("GET "+base+"/boards/{boardID}", limit.Middleware(http.HandlerFunc(c.Detail)))
	}
	return middleware.Chain(m, session.SM.SessionMiddleware, middleware.CSRF, middleware.NoCacheHeaders)
}
func proximityQuery(r *http.Request) (proximity.Query, error) {
	v := r.URL.Query()
	q := proximity.Query{Search: v.Get("q"), State: v.Get("state"), Status: v.Get("status"), Sort: v.Get("sort"), Fingerprint: v.Get("fingerprint"), Radius: 5}
	var e error
	for key, target := range map[string]*int64{"list_id": &q.ListID} {
		if v.Get(key) != "" {
			*target, e = strconv.ParseInt(v.Get(key), 10, 64)
			if e != nil {
				return q, services.ErrInvalidFilter
			}
		}
	}
	if v.Get("page") != "" {
		q.Page, e = strconv.Atoi(v.Get("page"))
		if e != nil {
			return q, services.ErrInvalidFilter
		}
	}
	if v.Get("radius") != "" {
		q.Radius, e = strconv.ParseFloat(v.Get("radius"), 64)
		if e != nil {
			return q, services.ErrInvalidFilter
		}
	}
	return services.NormalizeProximity(q)
}
func (c *ProximityController) Page(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	q, e := proximityQuery(r)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	d, e := c.service.Report(r.Context(), a, pathID(r), q)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	if isAPI(r) {
		c.JSON(w, 200, map[string]any{"data": d})
		return
	}
	c.Render(w, r, pages.ProximityPage(d))
}
func (c *ProximityController) Detail(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, true)
	if !ok {
		return
	}
	q, e := proximityQuery(r)
	if e == nil {
		q.BoardID, e = strconv.ParseInt(r.PathValue("boardID"), 10, 64)
	}
	if e != nil {
		c.failure(w, r, services.ErrInvalidFilter)
		return
	}
	d, e := c.service.Detail(r.Context(), a, pathID(r), q)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	c.JSON(w, 200, map[string]any{"data": d})
}
func (c *ProximityController) Export(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	q, e := proximityQuery(r)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	body, e := c.service.CSV(r.Context(), a, pathID(r), q)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="campaign-%d-proximity.csv"`, pathID(r)))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Write(body)
}
