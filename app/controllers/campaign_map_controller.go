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
	"gohst/views/pages"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

type CampaignMapController struct {
	*AppController
	accounts *services.AccountService
	maps     *services.CampaignMapService
}

func NewCampaignMapController(a *services.AccountService, s *services.CampaignMapService) *CampaignMapController {
	c := &CampaignMapController{NewAppController(), a, s}
	c.SetWorkspaceLayout()
	return c
}
func (c *CampaignMapController) RegisterRoutes() http.Handler {
	m := http.NewServeMux()
	limit := ratelimit.NewAPIDefaultLimiter(ratelimit.NewStore())
	for _, p := range []string{"", "/api/v1"} {
		base := p + "/campaigns/{id}/map"
		m.HandleFunc("GET "+base, c.Index)
		m.Handle("GET "+base+"/points", limit.Middleware(http.HandlerFunc(c.Points)))
		m.Handle("GET "+base+"/export.csv", limit.Middleware(http.HandlerFunc(c.Export)))
	}
	return middleware.Chain(m, appmiddleware.MapTiles, session.SM.SessionMiddleware, middleware.NoCacheHeaders)
}

var mapHashPattern = regexp.MustCompile(`^[a-f0-9]{64}$`)

func mapRequest(r *http.Request) (models.CampaignMapFilter, string, error) {
	q, e := url.ParseQuery(r.URL.RawQuery)
	f := models.CampaignMapFilter{}
	if e != nil {
		return f, "", services.ErrInvalidFilter
	}
	f.Query = q.Get("q")
	f.State = q.Get("state")
	f.Type = q.Get("type")
	f.Format = q.Get("format")
	f.Vendors = q.Get("vendors")
	if v := q.Get("market_id"); v != "" {
		f.MarketID, e = strconv.ParseInt(v, 10, 64)
		if e != nil {
			return f, "", services.ErrInvalidFilter
		}
	}
	for name, target := range map[string]*int{"page": &f.Page, "target_page": &f.TargetPage} {
		if v := q.Get(name); v != "" {
			*target, e = strconv.Atoi(v)
			if e != nil {
				return f, "", services.ErrInvalidFilter
			}
		}
	}
	hash := q.Get("source_hash")
	if hash != "" && !mapHashPattern.MatchString(hash) {
		return f, "", services.ErrInvalidFilter
	}
	return f, hash, nil
}
func (c *CampaignMapController) Index(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	f, _, e := mapRequest(r)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	d, e := c.maps.Page(r.Context(), a, pathID(r), f)
	if e != nil {
		c.mapFailure(w, r, e)
		return
	}
	if isAPI(r) {
		c.JSON(w, 200, map[string]any{"data": d})
		return
	}
	c.Render(w, r, pages.CampaignMapPage(d))
}
func (c *CampaignMapController) Points(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, true)
	if !ok {
		return
	}
	f, hash, e := mapRequest(r)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	d, e := c.maps.Points(r.Context(), a, pathID(r), f, hash)
	if e != nil {
		c.mapFailure(w, r, e)
		return
	}
	c.JSON(w, 200, map[string]any{"data": d})
}
func (c *CampaignMapController) Export(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	f, hash, e := mapRequest(r)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	b, e := c.maps.CSV(r.Context(), a, pathID(r), f, hash)
	if e != nil {
		c.mapFailure(w, r, e)
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="campaign-%d-location-key.csv"`, pathID(r)))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Write(b)
}
func (c *CampaignMapController) mapFailure(w http.ResponseWriter, r *http.Request, e error) {
	var v *services.ValidationError
	if errors.As(e, &v) {
		if isAPI(r) || strings.HasSuffix(r.URL.Path, "/points") {
			c.JSON(w, 422, map[string]any{"error": "Narrow the map scope.", "fields": v.Fields})
			return
		}
		w.WriteHeader(422)
		c.Render(w, r, pages.WorkspaceErrorPage(422, "This map is too large for one view. Open the campaign's Markets section and view a single market."))
		return
	}
	c.failure(w, r, e)
}
