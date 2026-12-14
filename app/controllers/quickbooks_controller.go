package controllers

import (
	"fmt"
	qb "gohst/app/integrations/quickbooks"
	"gohst/app/services"
	"gohst/internal/middleware"
	"gohst/internal/ratelimit"
	"gohst/internal/session"
	"gohst/views/pages"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

type QuickBooksController struct {
	*AppController
	accounts   *services.AccountService
	quickbooks *services.QuickBooksService
}

func NewQuickBooksController(a *services.AccountService, q *services.QuickBooksService) *QuickBooksController {
	c := &QuickBooksController{NewAppController(), a, q}
	c.SetWorkspaceLayout()
	return c
}
func (c *QuickBooksController) RegisterRoutes() http.Handler {
	root := http.NewServeMux()
	root.HandleFunc("GET /integrations/quickbooks/callback", c.Callback)
	m := http.NewServeMux()
	limit := ratelimit.NewAPIDefaultLimiter(ratelimit.NewStore())
	for _, prefix := range []string{"", "/api/v1"} {
		m.HandleFunc("GET "+prefix+"/admin/quickbooks", c.Page)
		m.Handle("POST "+prefix+"/admin/quickbooks/connect", limit.Middleware(http.HandlerFunc(c.Connect)))
		m.HandleFunc("POST "+prefix+"/admin/quickbooks/manage", c.Manage)
		base := prefix + "/campaigns/{id}/reconciliation/quickbooks"
		m.HandleFunc("GET "+base, c.Page)
		m.Handle("POST "+base, limit.Middleware(http.HandlerFunc(c.Sync)))
		m.HandleFunc("POST "+base+"/cancel", c.Cancel)
	}
	root.Handle("/", middleware.Chain(m, session.SM.SessionMiddleware, middleware.CSRF, middleware.MaxBodySize(32<<10), middleware.NoCacheHeaders))
	return root
}
func (c *QuickBooksController) Page(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	d, e := c.quickbooks.Page(r.Context(), a, pathID(r))
	if e != nil {
		c.failure(w, r, e)
		return
	}
	if isAPI(r) {
		c.JSON(w, 200, map[string]any{"data": d})
		return
	}
	c.Render(w, r, pages.QuickBooksPage(d, contractKey()))
}
func (c *QuickBooksController) Connect(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	authorization, cookie, e := c.quickbooks.Connect(r.Context(), a)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	u, _ := url.Parse(authorization)
	redirect, _ := url.Parse(u.Query().Get("redirect_uri"))
	http.SetCookie(w, &http.Cookie{Name: "doa_qbo_oauth", Value: cookie, Path: "/integrations/quickbooks/callback", HttpOnly: true, Secure: redirect.Scheme == "https", SameSite: http.SameSiteLaxMode, MaxAge: 600})
	if isAPI(r) {
		c.JSON(w, 200, map[string]any{"data": map[string]string{"authorization_url": authorization}})
		return
	}
	http.Redirect(w, r, authorization, http.StatusSeeOther)
}
func (c *QuickBooksController) Callback(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	cookie, e := r.Cookie("doa_qbo_oauth")
	value := ""
	if e == nil {
		value = cookie.Value
	}
	http.SetCookie(w, &http.Cookie{Name: "doa_qbo_oauth", Value: "", Path: "/integrations/quickbooks/callback", HttpOnly: true, Secure: r.TLS != nil, SameSite: http.SameSiteLaxMode, MaxAge: -1})
	q := r.URL.Query()
	if q.Get("error") != "" || c.quickbooks.Callback(r.Context(), q.Get("state"), value, q.Get("code"), q.Get("realmId")) != nil {
		http.Error(w, "QuickBooks could not be connected. Return to the application, check its settings and start Connect again. No financial records were changed.", http.StatusBadRequest)
		return
	}
	http.Redirect(w, r, "/admin/quickbooks", http.StatusSeeOther)
}
func (c *QuickBooksController) Manage(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	if r.ParseForm() != nil {
		c.failure(w, r, services.ErrInvalidFilter)
		return
	}
	revision, e := strconv.ParseInt(r.FormValue("revision"), 10, 64)
	if e == nil {
		e = c.quickbooks.Manage(r.Context(), a, revision, r.FormValue("action"), r.FormValue("reason"), r.FormValue("legacy_alias") == "1")
	}
	if e != nil {
		c.failure(w, r, e)
		return
	}
	if isAPI(r) {
		c.JSON(w, 200, map[string]any{"data": map[string]bool{"saved": true}})
		return
	}
	http.Redirect(w, r, "/admin/quickbooks", http.StatusSeeOther)
}
func (c *QuickBooksController) Sync(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	if r.ParseForm() != nil {
		c.failure(w, r, services.ErrInvalidFilter)
		return
	}
	ids := func(v string) []string {
		return strings.FieldsFunc(v, func(r rune) bool { return r == ',' || r == ';' || r == '\n' || r == '\r' || r == ' ' })
	}
	q := qb.Criteria{Invoices: ids(r.FormValue("invoice_ids")), Bills: ids(r.FormValue("bill_ids")), From: r.FormValue("from"), Until: r.FormValue("until"), Complete: r.FormValue("complete_history") == "1"}
	d, e := c.quickbooks.Request(r.Context(), a, pathID(r), r.FormValue("request_key"), q)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	if isAPI(r) {
		c.JSON(w, 202, map[string]any{"data": d})
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/campaigns/%d/reconciliation/quickbooks", pathID(r)), http.StatusSeeOther)
}
func (c *QuickBooksController) Cancel(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	r.ParseForm()
	id, e := strconv.ParseInt(r.FormValue("job_id"), 10, 64)
	if e == nil {
		e = c.quickbooks.Cancel(r.Context(), a, pathID(r), id)
	}
	if e != nil {
		c.failure(w, r, e)
		return
	}
	if isAPI(r) {
		c.JSON(w, 200, map[string]any{"data": map[string]bool{"cancelled": true}})
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/campaigns/%d/reconciliation/quickbooks", pathID(r)), http.StatusSeeOther)
}
