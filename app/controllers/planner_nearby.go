package controllers

import (
	"gohst/app/planner"
	"gohst/app/services"
	"net/http"
	"strconv"
)

func (c *PlannerController) Nearby(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, true)
	if !ok {
		return
	}
	q := planner.NearbyQuery{RadiusMiles: 1, Limit: 50}
	var e error
	q.BoardID, e = strconv.ParseInt(r.URL.Query().Get("board_id"), 10, 64)
	if e != nil {
		c.failure(w, r, services.ErrInvalidFilter)
		return
	}
	if raw := r.URL.Query().Get("radius_miles"); raw != "" {
		q.RadiusMiles, e = strconv.ParseFloat(raw, 64)
		if e != nil {
			c.failure(w, r, services.ErrInvalidFilter)
			return
		}
	}
	if raw := r.URL.Query().Get("limit"); raw != "" {
		q.Limit, e = strconv.Atoi(raw)
		if e != nil {
			c.failure(w, r, services.ErrInvalidFilter)
			return
		}
	}
	d, e := c.planner.Nearby(r.Context(), a, pathID(r), plannerID(r), q)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	c.JSON(w, 200, map[string]any{"data": d})
}
