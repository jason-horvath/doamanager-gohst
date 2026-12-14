package controllers

import (
	"encoding/json"
	"fmt"
	"gohst/app/billingprep"
	"gohst/app/services"
	"gohst/internal/middleware"
	"gohst/internal/session"
	"gohst/views/pages"
	"net/http"
	"strconv"
	"strings"
)

type BillingPreparationController struct {
	*AppController
	accounts    *services.AccountService
	preparation *services.BillingPreparationService
}

func NewBillingPreparationController(a *services.AccountService, s *services.BillingPreparationService) *BillingPreparationController {
	c := &BillingPreparationController{NewAppController(), a, s}
	c.SetWorkspaceLayout()
	return c
}
func (c *BillingPreparationController) RegisterRoutes() http.Handler {
	m := http.NewServeMux()
	for _, prefix := range []string{"", "/api/v1"} {
		base := prefix + "/campaigns/{id}/billing-preparation"
		m.HandleFunc("GET "+base, c.Page)
		m.HandleFunc("POST "+base, c.Save)
		m.HandleFunc("GET "+base+"/export.csv", c.CSV)
		m.HandleFunc("GET "+base+"/source/{sourceID}", c.Source)
	}
	return middleware.Chain(m, session.SM.SessionMiddleware, middleware.CSRF, middleware.MaxBodySize(2<<20), middleware.NoCacheHeaders)
}
func preparationQuery(r *http.Request) (billingprep.Query, error) {
	v := r.URL.Query()
	q := billingprep.Query{Search: v.Get("q"), From: v.Get("from"), Until: v.Get("until"), Kind: v.Get("kind"), State: v.Get("state"), Sort: v.Get("sort")}
	var e error
	if v.Get("page") != "" {
		q.Page, e = strconv.Atoi(v.Get("page"))
	}
	if e != nil {
		return q, services.ErrInvalidFilter
	}
	q, e = billingprep.ValidateQuery(q)
	if e != nil {
		return q, services.ErrInvalidFilter
	}
	return q, nil
}
func (c *BillingPreparationController) Page(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	q, e := preparationQuery(r)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	d, e := c.preparation.Page(r.Context(), a, pathID(r), q)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	if isAPI(r) {
		c.JSON(w, 200, map[string]any{"data": d})
		return
	}
	c.Render(w, r, pages.BillingPreparationPage(d))
}
func (c *BillingPreparationController) Save(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	cmd := billingprep.Command{}
	if strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		decoder := json.NewDecoder(r.Body)
		decoder.DisallowUnknownFields()
		if decoder.Decode(&cmd) != nil {
			c.failure(w, r, services.ErrInvalidFilter)
			return
		}
	} else {
		if r.ParseForm() != nil {
			c.failure(w, r, services.ErrInvalidFilter)
			return
		}
		cmd.Action = "profile"
		cmd.Fingerprint = r.FormValue("fingerprint")
		cmd.Reason = r.FormValue("reason")
		p := billingprep.Profile{Mode: r.FormValue("mode"), Template: r.FormValue("template"), UnitPreference: r.FormValue("unit_preference")}
		var e error
		p.Revision, e = strconv.ParseInt(r.FormValue("revision"), 10, 64)
		if e != nil {
			c.failure(w, r, services.ErrInvalidFilter)
			return
		}
		if r.FormValue("parent_id") != "" {
			p.ParentID, e = strconv.ParseInt(r.FormValue("parent_id"), 10, 64)
			if e != nil {
				c.failure(w, r, services.ErrInvalidFilter)
				return
			}
		}
		p.Columns = []int64{}
		for _, raw := range r.Form["columns"] {
			id, err := strconv.ParseInt(raw, 10, 64)
			if err != nil {
				c.failure(w, r, services.ErrInvalidFilter)
				return
			}
			p.Columns = append(p.Columns, id)
		}
		cmd.Profile = &p
	}
	if e := c.preparation.Command(r.Context(), a, pathID(r), cmd); e != nil {
		c.failure(w, r, e)
		return
	}
	if isAPI(r) {
		c.JSON(w, 200, map[string]any{"data": map[string]bool{"saved": true}})
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/campaigns/%d/billing-preparation", pathID(r)), http.StatusSeeOther)
}
func (c *BillingPreparationController) CSV(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	q, e := preparationQuery(r)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	raw, e := c.preparation.CSV(r.Context(), a, pathID(r), q, r.URL.Query().Get("fingerprint"))
	if e != nil {
		c.failure(w, r, e)
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="proposal-%d-billing-preparation.csv"`, pathID(r)))
	w.Write(raw)
}
func (c *BillingPreparationController) Source(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	id, e := strconv.ParseInt(r.PathValue("sourceID"), 10, 64)
	if e != nil {
		c.failure(w, r, services.ErrInvalidFilter)
		return
	}
	raw, e := c.preparation.Source(r.Context(), a, pathID(r), id)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="source-billing-code-%d.json"`, id))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Write(raw)
}
