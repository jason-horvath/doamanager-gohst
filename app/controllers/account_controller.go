package controllers

import (
	"gohst/app/services"
	"gohst/internal/middleware"
	"gohst/internal/session"
	"gohst/views/pages"
	"net/http"
)

type AccountController struct {
	*AppController
	accounts *services.AccountService
}

func NewAccountController(accounts *services.AccountService) *AccountController {
	c := &AccountController{AppController: NewAppController(), accounts: accounts}
	c.SetWorkspaceLayout()
	return c
}
func (c *AccountController) RegisterRoutes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /account", c.Account)
	mux.HandleFunc("GET /api/v1/account", c.Profile)
	return middleware.Chain(mux, session.SM.SessionMiddleware, middleware.CSRF, middleware.NoCacheHeaders)
}
func (c *AccountController) Account(w http.ResponseWriter, r *http.Request) {
	if p, ok := c.staff(w, r, c.accounts, false); ok {
		c.Render(w, r, pages.AccountPage(p))
	}
}
func (c *AccountController) Profile(w http.ResponseWriter, r *http.Request) {
	if p, ok := c.staff(w, r, c.accounts, true); ok {
		c.JSON(w, 200, map[string]any{"data": p})
	}
}
