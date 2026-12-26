package controllers

import (
	"encoding/json"
	"errors"
	"fmt"
	"gohst/app/locations"
	"gohst/app/services"
	"gohst/internal/middleware"
	"gohst/internal/ratelimit"
	"gohst/internal/session"
	"gohst/views/pages"
	"io"
	"net/http"
	"strconv"
	"strings"
)

type GeocodingController struct {
	*AppController
	accounts *services.AccountService
	service  *services.GeocodingService
}

func NewGeocodingController(a *services.AccountService, s *services.GeocodingService) *GeocodingController {
	c := &GeocodingController{NewAppController(), a, s}
	c.SetWorkspaceLayout()
	return c
}
func (c *GeocodingController) RegisterRoutes() http.Handler {
	m := http.NewServeMux()
	limit := ratelimit.NewAPIDefaultLimiter(ratelimit.NewStore())
	for _, p := range []string{"", "/api/v1"} {
		base := p + "/campaigns/{id}/locations/geocoding"
		m.HandleFunc("GET "+base, c.Page)
		m.HandleFunc("GET "+base+"/jobs/{jobID}", c.Job)
		m.HandleFunc("GET "+base+"/jobs/{jobID}/status", c.Status)
		m.Handle("POST "+base+"/actions", limit.Middleware(http.HandlerFunc(c.Command)))
	}
	return middleware.Chain(m, session.SM.SessionMiddleware, middleware.MaxBodySize(1<<20), middleware.CSRF, middleware.NoCacheHeaders)
}
func geocodingInt(r *http.Request, key string, defaultValue int64) (int64, error) {
	v := r.URL.Query().Get(key)
	if v == "" {
		return defaultValue, nil
	}
	n, e := strconv.ParseInt(v, 10, 64)
	if e != nil {
		return 0, services.ErrInvalidFilter
	}
	return n, nil
}
func (c *GeocodingController) Page(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	list, e := geocodingInt(r, "list_id", 0)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	point, e := geocodingInt(r, "point_id", 0)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	page, e := geocodingInt(r, "page", 1)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	selected := []int64{}
	if value := r.URL.Query().Get("point_ids"); value != "" {
		tokens := strings.Split(value, ",")
		if len(tokens) > 500 {
			c.failure(w, r, services.ErrInvalidFilter)
			return
		}
		for _, token := range tokens {
			id, err := strconv.ParseInt(token, 10, 64)
			if err != nil {
				c.failure(w, r, services.ErrInvalidFilter)
				return
			}
			selected = append(selected, id)
		}
	}
	d, e := c.service.Page(r.Context(), a, pathID(r), list, point, int(page), selected...)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	if isAPI(r) {
		c.JSON(w, 200, map[string]any{"data": d})
		return
	}
	c.Render(w, r, pages.GeocodingPage(d))
}
func (c *GeocodingController) Job(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	id, e := strconv.ParseInt(r.PathValue("jobID"), 10, 64)
	if e != nil {
		c.failure(w, r, services.ErrInvalidFilter)
		return
	}
	page, e := geocodingInt(r, "page", 1)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	d, e := c.service.Job(r.Context(), a, pathID(r), id, int(page), r.URL.Query().Get("state"))
	if e != nil {
		c.failure(w, r, e)
		return
	}
	if isAPI(r) {
		c.JSON(w, 200, map[string]any{"data": d})
		return
	}
	c.Render(w, r, pages.GeocodingJobPage(d))
}
func (c *GeocodingController) Status(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, true)
	if !ok {
		return
	}
	id, e := strconv.ParseInt(r.PathValue("jobID"), 10, 64)
	if e != nil {
		c.failure(w, r, services.ErrInvalidFilter)
		return
	}
	d, e := c.service.Status(r.Context(), a, pathID(r), id)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	c.JSON(w, 200, map[string]any{"data": d})
}
func decodeGeoCommand(r *http.Request) (locations.GeoCommand, error) {
	var cmd locations.GeoCommand
	if strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		dec := json.NewDecoder(r.Body)
		dec.DisallowUnknownFields()
		e := dec.Decode(&cmd)
		if e == nil {
			var extra any
			if dec.Decode(&extra) != io.EOF {
				e = services.ErrInvalidFilter
			}
		}
		return cmd, e
	}
	if e := r.ParseForm(); e != nil {
		return cmd, e
	}
	if e := json.Unmarshal([]byte(r.FormValue("command")), &cmd); e != nil {
		return cmd, e
	}
	cmd.Reason = r.FormValue("reason")
	for name, v := range map[string]*bool{"shared_ack": &cmd.SharedAck, "replace_ack": &cmd.ReplaceAck, "approximate_ack": &cmd.ApproximateAck, "retry_ack": &cmd.RetryAck} {
		if r.Form.Has(name) {
			*v = r.FormValue(name) == "on"
		}
	}
	if r.Form.Has("mode") {
		cmd.Mode = r.FormValue("mode")
	}
	if r.Form.Has("country") {
		cmd.Country = r.FormValue("country")
	}
	for _, raw := range r.Form["selection"] {
		var selected locations.SelectedPoint
		if e := json.Unmarshal([]byte(raw), &selected); e != nil {
			return cmd, e
		}
		cmd.Selection = append(cmd.Selection, selected)
	}
	for _, raw := range r.Form["choice"] {
		var choice locations.GeoChoice
		if e := json.Unmarshal([]byte(raw), &choice); e != nil {
			return cmd, e
		}
		if cmd.Action == "apply" {
			candidate, e := strconv.Atoi(r.FormValue(fmt.Sprintf("candidate.%d", choice.ItemID)))
			if e != nil {
				return cmd, services.ErrInvalidFilter
			}
			choice.Candidate = &candidate
		}
		cmd.Choices = append(cmd.Choices, choice)
	}
	return cmd, nil
}
func (c *GeocodingController) Command(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	cmd, e := decodeGeoCommand(r)
	if e != nil {
		c.failure(w, r, services.ErrInvalidFilter)
		return
	}
	d, e := c.service.Command(r.Context(), a, pathID(r), cmd)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	if isAPI(r) {
		c.JSON(w, 200, map[string]any{"data": d})
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/campaigns/%d/locations/geocoding/jobs/%d", pathID(r), d.GeocodingJobID), 303)
}
func (c *GeocodingController) failure(w http.ResponseWriter, r *http.Request, e error) {
	var validation *services.ValidationError
	if !errors.As(e, &validation) {
		c.AppController.failure(w, r, e)
		return
	}
	if isAPI(r) {
		c.JSON(w, 422, map[string]any{"error": "Review this coordinate request", "fields": validation.Fields})
		return
	}
	w.WriteHeader(422)
	c.Render(w, r, pages.WorkspaceErrorPage(422, validation.Error()))
}
