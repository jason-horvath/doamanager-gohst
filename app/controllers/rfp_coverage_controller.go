package controllers

import (
	appmiddleware "gohst/app/middleware"
	"gohst/app/models"
	"gohst/app/services"
	"gohst/internal/middleware"
	"gohst/internal/session"
	"gohst/views/pages"
	"net/http"
	"strconv"
)

type RFPCoverageController struct {
	*AppController
	accounts *services.AccountService
	coverage *services.RFPCoverageService
}

func NewRFPCoverageController(a *services.AccountService, s *services.RFPCoverageService) *RFPCoverageController {
	c := &RFPCoverageController{NewAppController(), a, s}
	c.SetWorkspaceLayout()
	return c
}
func (c *RFPCoverageController) RegisterRoutes() http.Handler {
	m := http.NewServeMux()
	for _, p := range []string{"", "/api/v1"} {
		b := p + "/campaigns/{id}/rfp/coverage"
		m.HandleFunc("GET "+b, c.Index)
		m.HandleFunc("GET "+b+"/map", c.Map)
		m.HandleFunc("GET "+b+"/boards/{boardID}/history", c.History)
	}
	return middleware.Chain(m, appmiddleware.MapTiles, session.SM.SessionMiddleware, middleware.NoCacheHeaders)
}
func coverageQuery(r *http.Request) (models.RFPCoverageFilter, error) {
	f := models.RFPCoverageFilter{Query: r.URL.Query().Get("q"), State: r.URL.Query().Get("state"), Page: 1}
	var e error
	for _, v := range []struct {
		key    string
		target *int64
	}{{"company_id", &f.CompanyID}, {"market_id", &f.MarketID}} {
		if raw := r.URL.Query().Get(v.key); raw != "" {
			*v.target, e = strconv.ParseInt(raw, 10, 64)
			if e != nil {
				return f, services.ErrInvalidFilter
			}
		}
	}
	if raw := r.URL.Query().Get("page"); raw != "" {
		f.Page, e = strconv.Atoi(raw)
		if e != nil {
			return f, services.ErrInvalidFilter
		}
	}
	return f, nil
}
func (c *RFPCoverageController) Index(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	f, e := coverageQuery(r)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	d, e := c.coverage.Coverage(r.Context(), a, pathID(r), f)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	if isAPI(r) {
		c.JSON(w, 200, map[string]any{"data": d})
		return
	}
	// Only this map page permits the adapter's tile images; script/connect policy is unchanged.
	c.Render(w, r, pages.RFPCoveragePage(d))
}
func (c *RFPCoverageController) Map(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, true)
	if !ok {
		return
	}
	f, e := coverageQuery(r)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	d, e := c.coverage.Map(r.Context(), a, pathID(r), f, r.URL.Query().Get("targets") == "true")
	if e != nil {
		c.failure(w, r, e)
		return
	}
	c.JSON(w, 200, map[string]any{"data": d})
}
func (c *RFPCoverageController) History(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	f, e := coverageQuery(r)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	id, e := strconv.ParseInt(r.PathValue("boardID"), 10, 64)
	if e != nil {
		c.failure(w, r, services.ErrInvalidFilter)
		return
	}
	d, e := c.coverage.Evidence(r.Context(), a, pathID(r), id, f.Page)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	if isAPI(r) {
		c.JSON(w, 200, map[string]any{"data": d})
		return
	}
	f.Page = 1
	if raw := r.URL.Query().Get("return_page"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > 1000000 {
			c.failure(w, r, services.ErrInvalidFilter)
			return
		}
		f.Page = n
	}
	d.Filter = f
	c.Render(w, r, pages.RFPCoverageHistoryPage(d))
}
