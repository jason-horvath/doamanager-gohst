package controllers

import (
	"gohst/app/models"
	"gohst/app/services"
	"gohst/internal/middleware"
	"gohst/internal/session"
	"gohst/views/pages"
	"net/http"
	"strconv"
)

type CampaignController struct {
	*AppController
	accounts  *services.AccountService
	campaigns *services.CampaignService
}

func NewCampaignController(accounts *services.AccountService, campaigns *services.CampaignService) *CampaignController {
	c := &CampaignController{AppController: NewAppController(), accounts: accounts, campaigns: campaigns}
	c.SetWorkspaceLayout()
	return c
}
func (c *CampaignController) RegisterRoutes() http.Handler {
	mux := http.NewServeMux()
	for _, prefix := range []string{"", "/api/v1"} {
		mux.HandleFunc("GET "+prefix+"/campaigns/{id}/formats", c.Formats)
		mux.HandleFunc("POST "+prefix+"/campaigns/{id}/formats", c.ChangeFormats)
		mux.HandleFunc("GET "+prefix+"/campaigns/{id}/brief/history", c.BriefHistory)
		if prefix == "" {
			mux.HandleFunc("GET /campaigns/{id}/brief/edit", c.EditBrief)
			mux.HandleFunc("POST /campaigns/{id}/brief/edit", c.UpdateBrief)
		} else {
			mux.HandleFunc("PATCH /api/v1/campaigns/{id}/brief", c.UpdateBrief)
		}
		mux.HandleFunc("GET "+prefix+"/campaigns", c.Index)
		mux.HandleFunc("GET "+prefix+"/campaigns/{id}", c.Overview)
		for _, section := range []string{"markets", "flights", "media", "exclusions"} {
			mux.HandleFunc("GET "+prefix+"/campaigns/{id}/"+section, func(w http.ResponseWriter, r *http.Request) { c.section(w, r, section) })
		}
	}
	return middleware.Chain(mux, session.SM.SessionMiddleware, middleware.MaxBodySize(4*1024*1024), middleware.CSRF, middleware.NoCacheHeaders)
}
func campaignPageQuery(r *http.Request) (int, int, error) {
	page, size := 0, 0
	for key, target := range map[string]*int{"page": &page, "page_size": &size} {
		if raw := r.URL.Query().Get(key); raw != "" {
			value, err := strconv.Atoi(raw)
			if err != nil {
				return 0, 0, services.ErrInvalidFilter
			}
			*target = value
		}
	}
	return page, size, nil
}
func (c *CampaignController) Index(w http.ResponseWriter, r *http.Request) {
	actor, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	q := r.URL.Query()
	f := models.CampaignFilter{Query: q.Get("q"), RecordState: q.Get("record_state")}
	var err error
	f.Page, f.PageSize, err = campaignPageQuery(r)
	if err != nil {
		c.failure(w, r, err)
		return
	}
	if q.Get("stage_id") != "" {
		f.StageID, err = strconv.Atoi(q.Get("stage_id"))
		if err != nil {
			c.failure(w, r, services.ErrInvalidFilter)
			return
		}
	}
	if q.Get("company_id") != "" {
		f.CompanyID, err = strconv.ParseInt(q.Get("company_id"), 10, 64)
		if err != nil {
			c.failure(w, r, services.ErrInvalidFilter)
			return
		}
	}
	result, err := c.campaigns.List(r.Context(), actor, f)
	if err != nil {
		c.failure(w, r, err)
		return
	}
	if isAPI(r) {
		c.JSON(w, 200, map[string]any{"data": result})
		return
	}
	c.Render(w, r, pages.CampaignIndexPage(result))
}
func (c *CampaignController) Overview(w http.ResponseWriter, r *http.Request) {
	c.section(w, r, "overview")
}
func (c *CampaignController) section(w http.ResponseWriter, r *http.Request, section string) {
	actor, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	q := models.CampaignSectionQuery{Section: section, State: r.URL.Query().Get("state"), Query: r.URL.Query().Get("q")}
	var err error
	if raw := r.URL.Query().Get("market_id"); raw != "" {
		value, parseErr := strconv.ParseInt(raw, 10, 64)
		if parseErr != nil {
			c.failure(w, r, services.ErrInvalidFilter)
			return
		}
		q.MarketID = &value
	}
	q.Page, q.PageSize, err = campaignPageQuery(r)
	if err != nil {
		c.failure(w, r, err)
		return
	}
	result, err := c.campaigns.Workspace(r.Context(), actor, pathID(r), q)
	if err != nil {
		c.failure(w, r, err)
		return
	}
	if isAPI(r) {
		c.JSON(w, 200, map[string]any{"data": result})
		return
	}
	c.Render(w, r, pages.CampaignWorkspacePage(result))
}
