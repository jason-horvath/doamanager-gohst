package controllers

import (
	"encoding/json"
	"fmt"
	"gohst/app/finance"
	"gohst/app/services"
	"gohst/internal/middleware"
	"gohst/internal/ratelimit"
	"gohst/internal/session"
	"gohst/views/components"
	"gohst/views/pages"
	"net/http"
	"strconv"
	"strings"
)

type FinancialController struct {
	*AppController
	accounts  *services.AccountService
	financial *services.FinancialService
}

func NewFinancialController(a *services.AccountService, f *services.FinancialService) *FinancialController {
	c := &FinancialController{NewAppController(), a, f}
	c.SetWorkspaceLayout()
	return c
}
func (c *FinancialController) RegisterRoutes() http.Handler {
	m := http.NewServeMux()
	limit := ratelimit.NewAPIDefaultLimiter(ratelimit.NewStore())
	for _, prefix := range []string{"", "/api/v1"} {
		base := prefix + "/campaigns/{id}/reconciliation"
		m.HandleFunc("GET "+base, c.Page)
		m.HandleFunc("GET "+prefix+"/finance/reconciliation", c.Page)
		m.HandleFunc("GET "+prefix+"/finance/reconciliation/documents/{key}", c.Detail)
		m.HandleFunc("GET "+base+"/documents/{key}", c.Detail)
		m.Handle("GET "+base+"/export.csv", limit.Middleware(http.HandlerFunc(c.Export)))
		m.HandleFunc("GET "+base+"/statement-template.csv", c.Template)
		m.Handle("POST "+base+"/statements", limit.Middleware(http.HandlerFunc(c.Preview)))
		m.HandleFunc("GET "+base+"/statements/{statementID}", c.Statement)
		m.Handle("POST "+base+"/actions", limit.Middleware(http.HandlerFunc(c.Command)))
		m.HandleFunc("GET "+prefix+"/finance/reconciliation/exports/{sourceID}", c.Source)
	}
	return middleware.Chain(m, session.SM.SessionMiddleware, middleware.MaxBodySize(5<<20), middleware.CSRF, middleware.NoCacheHeaders)
}
func financialQuery(r *http.Request) (finance.Query, error) {
	v := r.URL.Query()
	q := finance.Query{Search: v.Get("q"), State: v.Get("state"), Kind: v.Get("kind"), Currency: v.Get("currency"), Fingerprint: v.Get("fingerprint"), Key: v.Get("key")}
	if raw := v.Get("page"); raw != "" {
		n, e := strconv.Atoi(raw)
		if e != nil {
			return q, services.ErrInvalidFilter
		}
		q.Page = n
	}
	return q, nil
}
func (c *FinancialController) Page(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	q, e := financialQuery(r)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	d, e := c.financial.Page(r.Context(), a, pathID(r), q)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	if isAPI(r) {
		c.JSON(w, 200, map[string]any{"data": d})
		return
	}
	c.Render(w, r, pages.FinancialPage(d, contractKey()))
}
func (c *FinancialController) Detail(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	d, e := c.financial.Page(r.Context(), a, pathID(r), finance.Query{Key: r.PathValue("key")})
	if e != nil {
		c.failure(w, r, e)
		return
	}
	if isAPI(r) {
		c.JSON(w, 200, map[string]any{"data": map[string]any{"document": d.Detail, "evidence": d.Evidence}})
		return
	}
	c.RenderPartial(w, r, components.FinancialDocumentDetails(*d.Detail, d.Evidence, d.Campaign.ID))
}
func (c *FinancialController) Preview(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	if e := r.ParseMultipartForm(5 << 20); e != nil {
		c.failure(w, r, services.ErrInvalidFilter)
		return
	}
	if r.MultipartForm != nil {
		defer r.MultipartForm.RemoveAll()
	}
	file, header, e := r.FormFile("statement")
	if e != nil {
		c.failure(w, r, services.ErrInvalidFilter)
		return
	}
	defer file.Close()
	d, e := c.financial.Preview(r.Context(), a, pathID(r), header.Filename, file, r.FormValue("namespace"), r.FormValue("observed_on"), r.FormValue("request_key"), r.FormValue("complete_history") == "1")
	if e != nil {
		c.failure(w, r, e)
		return
	}
	if isAPI(r) {
		c.JSON(w, 200, map[string]any{"data": d})
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/campaigns/%d/reconciliation/statements/%d", pathID(r), d.ID), http.StatusSeeOther)
}
func (c *FinancialController) Statement(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	id, _ := strconv.ParseInt(r.PathValue("statementID"), 10, 64)
	d, e := c.financial.Statement(r.Context(), a, pathID(r), id)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	if isAPI(r) {
		c.JSON(w, 200, map[string]any{"data": d})
		return
	}
	c.Render(w, r, pages.FinancialStatementPage(d, a.ID))
}
func (c *FinancialController) Command(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	var v finance.Command
	if strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		decoder := json.NewDecoder(r.Body)
		decoder.DisallowUnknownFields()
		if decoder.Decode(&v) != nil {
			c.failure(w, r, services.ErrInvalidFilter)
			return
		}
	} else {
		if e := r.ParseForm(); e != nil {
			c.failure(w, r, services.ErrInvalidFilter)
			return
		}
		v.Action = r.FormValue("action")
		v.Key = r.FormValue("key")
		v.Fingerprint = r.FormValue("fingerprint")
		v.State = r.FormValue("state")
		v.Reason = r.FormValue("reason")
		v.Reviewed = r.FormValue("reviewed") == "1"
		var e error
		v.Revision, e = strconv.ParseInt(r.FormValue("revision"), 10, 64)
		if e != nil {
			c.failure(w, r, services.ErrInvalidFilter)
			return
		}
		if raw := r.FormValue("statement_id"); raw != "" {
			v.StatementID, e = strconv.ParseInt(raw, 10, 64)
			if e != nil {
				c.failure(w, r, services.ErrInvalidFilter)
				return
			}
		}
	}
	if e := c.financial.Command(r.Context(), a, pathID(r), v); e != nil {
		c.failure(w, r, e)
		return
	}
	if isAPI(r) {
		c.JSON(w, 200, map[string]any{"data": map[string]bool{"saved": true}})
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/campaigns/%d/reconciliation", pathID(r)), http.StatusSeeOther)
}
func (c *FinancialController) Export(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, true)
	if !ok {
		return
	}
	q, e := financialQuery(r)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	raw, e := c.financial.CSV(r.Context(), a, pathID(r), q, r.URL.Query().Get("fingerprint"))
	if e != nil {
		c.failure(w, r, e)
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="financial-reconciliation.csv"`)
	w.Write(raw)
}
func (c *FinancialController) Template(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, true)
	if !ok {
		return
	}
	if _, e := c.financial.Page(r.Context(), a, pathID(r), finance.Query{}); e != nil {
		c.failure(w, r, e)
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="statement-template.csv"`)
	w.Write(services.StatementTemplate(pathID(r)))
}
func (c *FinancialController) Source(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, true)
	if !ok {
		return
	}
	id, _ := strconv.ParseInt(r.PathValue("sourceID"), 10, 64)
	raw, e := c.financial.Source(r.Context(), a, id)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Disposition", `attachment; filename="original-financial-export.json"`)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Write(raw)
}
