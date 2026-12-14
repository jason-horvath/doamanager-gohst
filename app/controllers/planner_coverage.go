package controllers

import (
	"gohst/app/planner"
	"gohst/app/services"
	"net/http"
	"strconv"
)

func (c *PlannerController) Coverage(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, true)
	if !ok {
		return
	}
	v := r.URL.Query()
	q := planner.CoverageQuery{Variant: v.Get("variant"), Basis: v.Get("basis"), State: v.Get("state"), Eligibility: v.Get("eligibility"), Query: v.Get("q")}
	var e error
	if raw := v.Get("page"); raw != "" {
		q.Page, e = strconv.Atoi(raw)
		if e != nil {
			c.failure(w, r, services.ErrInvalidFilter)
			return
		}
	}
	if raw := v.Get("market_id"); raw != "" {
		q.MarketID, e = strconv.ParseInt(raw, 10, 64)
		if e != nil {
			c.failure(w, r, services.ErrInvalidFilter)
			return
		}
	}
	out, e := c.planner.Coverage(r.Context(), a, pathID(r), plannerID(r), q)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	c.JSON(w, 200, map[string]any{"data": out})
}
