package controllers

import (
	"gohst/app/purchases"
	"gohst/app/services"
	"gohst/internal/middleware"
	"gohst/internal/ratelimit"
	"gohst/internal/session"
	"gohst/views/pages"
	"net/http"
	"strconv"
)

type PurchaseHistoryController struct {
	*AppController
	accounts *services.AccountService
	history  *services.PurchaseHistoryService
}

func NewPurchaseHistoryController(a *services.AccountService, s *services.PurchaseHistoryService) *PurchaseHistoryController {
	c := &PurchaseHistoryController{NewAppController(), a, s}
	c.SetWorkspaceLayout()
	return c
}
func (c *PurchaseHistoryController) RegisterRoutes() http.Handler {
	m := http.NewServeMux()
	limit := ratelimit.NewAPIDefaultLimiter(ratelimit.NewStore())
	for _, prefix := range []string{"", "/api/v1"} {
		base := prefix + "/campaigns/{id}/purchase-history"
		m.HandleFunc("GET "+base, c.Page)
		m.Handle("GET "+base+"/inspect", limit.Middleware(http.HandlerFunc(c.Inspect)))
	}
	return middleware.Chain(m, session.SM.SessionMiddleware, middleware.CSRF, middleware.NoCacheHeaders)
}
func (c *PurchaseHistoryController) Page(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	v := r.URL.Query()
	page := 1
	var board int64
	var e error
	if raw := v.Get("page"); raw != "" {
		page, e = strconv.Atoi(raw)
	}
	if e == nil && v.Get("board_id") != "" {
		board, e = strconv.ParseInt(v.Get("board_id"), 10, 64)
	}
	if e != nil {
		c.failure(w, r, services.ErrInvalidFilter)
		return
	}
	out, e := c.history.Page(r.Context(), a, pathID(r), page, v.Get("q"), v.Get("state"), board)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	if isAPI(r) {
		c.JSON(w, 200, map[string]any{"data": out})
		return
	}
	c.Render(w, r, pages.PurchaseHistoryPage(out))
}
func (c *PurchaseHistoryController) Inspect(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, true)
	if !ok {
		return
	}
	v := r.URL.Query()
	q := purchases.Query{Scope: v.Get("scope"), RelationshipState: v.Get("relationship_state"), Party: v.Get("party"), State: v.Get("state"), From: v.Get("from"), To: v.Get("to"), Search: v.Get("q"), Sort: v.Get("sort"), Fingerprint: v.Get("fingerprint")}
	var e error
	for key, target := range map[string]*int64{"board_id": &q.BoardID, "run_id": &q.RunID, "agency_parent_id": &q.AgencyParentID, "client_parent_id": &q.ClientParentID} {
		if v.Get(key) != "" {
			*target, e = strconv.ParseInt(v.Get(key), 10, 64)
			if e != nil {
				break
			}
		}
	}
	if e == nil && v.Get("page") != "" {
		q.Page, e = strconv.Atoi(v.Get("page"))
	}
	if e != nil {
		c.failure(w, r, services.ErrInvalidFilter)
		return
	}
	out, e := c.history.Inspect(r.Context(), a, pathID(r), q)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	c.JSON(w, 200, map[string]any{"data": out})
}
