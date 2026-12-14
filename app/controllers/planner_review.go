package controllers

import (
	"gohst/app/planner"
	"gohst/app/services"
	"net/http"
	"strconv"
)

func (c *PlannerController) Review(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, true)
	if !ok {
		return
	}
	out, e := c.planner.Review(r.Context(), a, pathID(r), plannerID(r))
	if e != nil {
		c.failure(w, r, e)
		return
	}
	c.JSON(w, 200, map[string]any{"data": out})
}
func (c *PlannerController) SaveReview(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, true)
	if !ok {
		return
	}
	var input planner.ReviewCommand
	if e := decodeChanges(r, &input); e != nil {
		c.failure(w, r, services.ErrInvalidFilter)
		return
	}
	out, e := c.planner.SaveReview(r.Context(), a, pathID(r), plannerID(r), input)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	c.JSON(w, 200, map[string]any{"data": out})
}
func (c *PlannerController) Compare(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, true)
	if !ok {
		return
	}
	q := planner.ComparisonQuery{Basis: r.URL.Query().Get("basis"), State: r.URL.Query().Get("state"), Query: r.URL.Query().Get("q")}
	var e error
	q.OtherRun, e = strconv.ParseInt(r.URL.Query().Get("other_run"), 10, 64)
	if e != nil {
		c.failure(w, r, services.ErrInvalidFilter)
		return
	}
	if raw := r.URL.Query().Get("page"); raw != "" {
		q.Page, e = strconv.Atoi(raw)
		if e != nil {
			c.failure(w, r, services.ErrInvalidFilter)
			return
		}
	}
	out, e := c.planner.Compare(r.Context(), a, pathID(r), plannerID(r), q)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	c.JSON(w, 200, map[string]any{"data": out})
}

func (c *PlannerController) EngineComparison(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, true)
	if !ok {
		return
	}
	q := planner.ComparisonQuery{State: r.URL.Query().Get("state"), Query: r.URL.Query().Get("q")}
	if raw := r.URL.Query().Get("page"); raw != "" {
		var e error
		q.Page, e = strconv.Atoi(raw)
		if e != nil {
			c.failure(w, r, services.ErrInvalidFilter)
			return
		}
	}
	out, e := c.planner.EngineComparison(r.Context(), a, pathID(r), plannerID(r), q)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	c.JSON(w, 200, map[string]any{"data": out})
}
