package controllers

import (
	"gohst/app/planner"
	"gohst/app/services"
	"net/http"
	"strconv"
)

func (c *PlannerController) Discovery(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, true)
	if !ok {
		return
	}
	v := r.URL.Query()
	q := planner.DiscoveryQuery{Anchor: -2, RadiusMiles: 75, Status: v.Get("status"), Reference: v.Get("reference"), Scope: v.Get("scope"), Query: v.Get("q"), Sort: v.Get("sort"), Fingerprint: v.Get("fingerprint")}
	var e error
	for k, p := range map[string]*int64{"market_id": &q.MarketID, "vendor_id": &q.VendorID} {
		if raw := v.Get(k); raw != "" {
			*p, e = strconv.ParseInt(raw, 10, 64)
			if e != nil {
				c.failure(w, r, services.ErrInvalidFilter)
				return
			}
		}
	}
	for k, p := range map[string]*int{"anchor": &q.Anchor, "page": &q.Page} {
		if raw := v.Get(k); raw != "" {
			*p, e = strconv.Atoi(raw)
			if e != nil {
				c.failure(w, r, services.ErrInvalidFilter)
				return
			}
		}
	}
	if raw := v.Get("radius_miles"); raw != "" {
		q.RadiusMiles, e = strconv.ParseFloat(raw, 64)
		if e != nil {
			c.failure(w, r, services.ErrInvalidFilter)
			return
		}
	}
	out, e := c.planner.Discovery(r.Context(), a, pathID(r), plannerID(r), q)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	c.JSON(w, 200, map[string]any{"data": out})
}

func (c *PlannerController) DiscoveryNearby(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, true)
	if !ok {
		return
	}
	v := r.URL.Query()
	scope := planner.DiscoveryQuery{Anchor: -2, RadiusMiles: 75, Fingerprint: v.Get("fingerprint"), Sort: "distance"}
	q := planner.NearbyQuery{RadiusMiles: 1, Limit: 50}
	var e error
	for key, p := range map[string]*int64{"board_id": &q.BoardID, "market_id": &scope.MarketID, "vendor_id": &scope.VendorID} {
		if raw := v.Get(key); raw != "" {
			*p, e = strconv.ParseInt(raw, 10, 64)
			if e != nil {
				c.failure(w, r, services.ErrInvalidFilter)
				return
			}
		}
	}
	for key, p := range map[string]*int{"anchor": &scope.Anchor, "limit": &q.Limit} {
		if raw := v.Get(key); raw != "" {
			*p, e = strconv.Atoi(raw)
			if e != nil {
				c.failure(w, r, services.ErrInvalidFilter)
				return
			}
		}
	}
	for key, p := range map[string]*float64{"context_radius_miles": &scope.RadiusMiles, "radius_miles": &q.RadiusMiles} {
		if raw := v.Get(key); raw != "" {
			*p, e = strconv.ParseFloat(raw, 64)
			if e != nil {
				c.failure(w, r, services.ErrInvalidFilter)
				return
			}
		}
	}
	out, e := c.planner.DiscoveryNearby(r.Context(), a, pathID(r), plannerID(r), scope, q)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	c.JSON(w, 200, map[string]any{"data": out})
}
