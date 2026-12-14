package controllers

import (
	"encoding/json"
	"fmt"
	"gohst/app/issuance"
	"gohst/app/services"
	"gohst/internal/middleware"
	"gohst/internal/ratelimit"
	"gohst/internal/session"
	"gohst/views/pages"
	"io"
	"net/http"
	"strconv"
)

type IssuanceController struct {
	*AppController
	accounts *services.AccountService
	issuance *services.IssuanceService
}

func NewIssuanceController(a *services.AccountService, s *services.IssuanceService) *IssuanceController {
	c := &IssuanceController{NewAppController(), a, s}
	c.SetWorkspaceLayout()
	return c
}
func (c *IssuanceController) RegisterRoutes() http.Handler {
	m := http.NewServeMux()
	limit := ratelimit.NewAPIDefaultLimiter(ratelimit.NewStore())
	for _, prefix := range []string{"", "/api/v1"} {
		base := prefix + "/campaigns/{id}/issuance"
		m.HandleFunc("GET "+base, c.Page)
		m.Handle("POST "+base, limit.Middleware(http.HandlerFunc(c.Prepare)))
		m.HandleFunc("GET "+base+"/groups/{key}", c.Group)
		m.HandleFunc("GET "+base+"/batches/{batchID}", c.Batch)
		m.Handle("POST "+base+"/batches/{batchID}", limit.Middleware(http.HandlerFunc(c.Command)))
		m.HandleFunc("GET "+base+"/documents/{documentID}", c.Document)
		m.HandleFunc("GET "+base+"/documents/{documentID}/request.json", c.Request)
		m.HandleFunc("GET "+base+"/documents/{documentID}/attempts/{attemptID}/response.json", c.Attempt)
	}
	return middleware.Chain(m, session.SM.SessionMiddleware, middleware.CSRF, middleware.MaxBodySize(2<<20), middleware.NoCacheHeaders)
}
func issuanceQuery(r *http.Request) (issuance.Query, error) {
	v := r.URL.Query()
	q := issuance.Query{Search: v.Get("q"), From: v.Get("from"), Until: v.Get("until"), Kind: v.Get("kind")}
	if v.Get("page") != "" {
		n, e := strconv.Atoi(v.Get("page"))
		if e != nil {
			return q, services.ErrInvalidFilter
		}
		q.Page = n
	}
	q, e := issuance.ValidateQuery(q)
	if e != nil {
		return q, services.ErrInvalidFilter
	}
	return q, nil
}
func issuanceID(r *http.Request, name string) int64 {
	v, _ := strconv.ParseInt(r.PathValue(name), 10, 64)
	return v
}
func (c *IssuanceController) Page(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	q, e := issuanceQuery(r)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	p, e := c.issuance.Page(r.Context(), a, pathID(r), q)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	if isAPI(r) {
		c.JSON(w, 200, map[string]any{"data": p})
		return
	}
	c.Render(w, r, pages.IssuancePage(p, a.ID))
}
func (c *IssuanceController) Group(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	p, e := c.issuance.Page(r.Context(), a, pathID(r), issuance.Query{})
	if e != nil {
		c.failure(w, r, e)
		return
	}
	if r.URL.Query().Get("fingerprint") != p.Fingerprint {
		c.failure(w, r, services.ErrConflict)
		return
	}
	for _, g := range p.All {
		if g.Key == r.PathValue("key") {
			if isAPI(r) {
				c.JSON(w, 200, map[string]any{"data": g})
				return
			}
			c.Render(w, r, pages.IssuanceGroupPage(p, g))
			return
		}
	}
	c.failure(w, r, services.ErrNotFound)
}
func decodeIssuance(r *http.Request) (issuance.Command, error) {
	cmd := issuance.Command{}
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	e := d.Decode(&cmd)
	if e != nil {
		return cmd, services.ErrInvalidFilter
	}
	var extra any
	if d.Decode(&extra) != io.EOF {
		return cmd, services.ErrInvalidFilter
	}
	return cmd, nil
}
func (c *IssuanceController) Prepare(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, true)
	if !ok {
		return
	}
	cmd, e := decodeIssuance(r)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	id, e := c.issuance.Prepare(r.Context(), a, pathID(r), cmd)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	c.JSON(w, 200, map[string]any{"data": map[string]any{"batch_id": id, "saved": true}})
}
func (c *IssuanceController) Batch(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	var p issuance.Batch
	var e error
	if isAPI(r) && r.URL.Query().Get("status") == "1" {
		p, e = c.issuance.Status(r.Context(), a, pathID(r), issuanceID(r, "batchID"))
	} else {
		p, e = c.issuance.Batch(r.Context(), a, pathID(r), issuanceID(r, "batchID"))
	}
	if e != nil {
		c.failure(w, r, e)
		return
	}
	if isAPI(r) {
		c.JSON(w, 200, map[string]any{"data": p})
		return
	}
	page := 1
	if raw := r.URL.Query().Get("page"); raw != "" {
		page, e = strconv.Atoi(raw)
		if e != nil || page < 1 || page > 100000 {
			c.failure(w, r, services.ErrInvalidFilter)
			return
		}
	}
	c.Render(w, r, pages.IssuanceBatchPage(p, page))
}
func (c *IssuanceController) Command(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, true)
	if !ok {
		return
	}
	cmd, e := decodeIssuance(r)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	if e = c.issuance.Command(r.Context(), a, pathID(r), issuanceID(r, "batchID"), cmd); e != nil {
		c.failure(w, r, e)
		return
	}
	c.JSON(w, 200, map[string]any{"data": map[string]bool{"saved": true}})
}
func (c *IssuanceController) Document(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	p, e := c.issuance.Document(r.Context(), a, pathID(r), issuanceID(r, "documentID"))
	if e != nil {
		c.failure(w, r, e)
		return
	}
	if isAPI(r) {
		c.JSON(w, 200, map[string]any{"data": p})
		return
	}
	c.Render(w, r, pages.IssuanceDocumentPage(p))
}
func (c *IssuanceController) Request(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	p, e := c.issuance.Document(r.Context(), a, pathID(r), issuanceID(r, "documentID"))
	if e != nil {
		c.failure(w, r, e)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s-request.json"`, p.Number))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Write(p.Payload)
}

func (c *IssuanceController) Attempt(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	raw, e := c.issuance.Attempt(r.Context(), a, pathID(r), issuanceID(r, "documentID"), issuanceID(r, "attemptID"))
	if e != nil {
		c.failure(w, r, e)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="accounting-attempt-%d.json"`, issuanceID(r, "attemptID")))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Write(raw)
}
