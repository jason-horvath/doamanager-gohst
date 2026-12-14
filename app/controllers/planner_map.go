package controllers

import "net/http"

func (c *PlannerController) MapWorkbench(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, true)
	if !ok {
		return
	}
	v, e := c.planner.MapWorkbench(r.Context(), a, pathID(r), plannerID(r), r.URL.Query().Get("variant"))
	if e != nil {
		c.failure(w, r, e)
		return
	}
	c.JSON(w, 200, map[string]any{"data": v})
}
