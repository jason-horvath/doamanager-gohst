package controllers

import (
	"errors"
	"gohst/app/integrationconfig"
	"gohst/app/services"
	"gohst/internal/middleware"
	"gohst/internal/ratelimit"
	"gohst/internal/session"
	"gohst/views/pages"
	"net/http"
)

type IntegrationSettingsController struct {
	*AppController
	accounts *services.AccountService
	settings *services.IntegrationSettingsService
}

func NewIntegrationSettingsController(a *services.AccountService, s *services.IntegrationSettingsService) *IntegrationSettingsController {
	c := &IntegrationSettingsController{NewAppController(), a, s}
	c.SetWorkspaceLayout()
	return c
}
func (c *IntegrationSettingsController) RegisterRoutes() http.Handler {
	m := http.NewServeMux()
	limiter := ratelimit.NewAPIDefaultLimiter(ratelimit.NewStore())
	for _, p := range []string{"", "/api/v1"} {
		m.HandleFunc("GET "+p+"/admin/integrations", c.Index)
		m.HandleFunc("POST "+p+"/admin/integrations", c.Save)
		m.Handle("POST "+p+"/admin/integrations/test", limiter.Middleware(http.HandlerFunc(c.Test)))
	}
	return middleware.Chain(m, session.SM.SessionMiddleware, middleware.MaxBodySize(64<<10), middleware.CSRF, middleware.NoCacheHeaders)
}
func (c *IntegrationSettingsController) Index(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	d, e := c.settings.Page(r.Context(), a)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	if isAPI(r) {
		c.JSON(w, 200, map[string]any{"data": d})
		return
	}
	c.Render(w, r, pages.IntegrationSettingsPage(d))
}
func (c *IntegrationSettingsController) Save(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, true)
	if !ok {
		return
	}
	var cmd integrationconfig.Command
	if e := decodeChanges(r, &cmd); e != nil {
		c.failure(w, r, services.ErrInvalidFilter)
		return
	}
	result, e := c.settings.Save(r.Context(), a, cmd)
	if e != nil {
		var validation *services.ValidationError
		if errors.As(e, &validation) {
			c.JSON(w, 422, map[string]any{"error": "Review the integration settings.", "fields": validation.Fields})
			return
		}
		c.failure(w, r, e)
		return
	}
	c.JSON(w, 200, map[string]any{"data": result})
}

func (c *IntegrationSettingsController) Test(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, true)
	if !ok {
		return
	}
	var command integrationconfig.ProbeCommand
	if e := decodeChanges(r, &command); e != nil {
		c.failure(w, r, services.ErrInvalidFilter)
		return
	}
	out, e := c.settings.Probe(r.Context(), a, command)
	if e != nil {
		mailOperationFailure(c.AppController, w, r, e)
		return
	}
	c.JSON(w, 200, map[string]any{"data": out})
}
