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

type LocationsController struct {
	*AppController
	accounts *services.AccountService
	service  *services.LocationsService
}

func NewLocationsController(a *services.AccountService, s *services.LocationsService) *LocationsController {
	c := &LocationsController{NewAppController(), a, s}
	c.SetWorkspaceLayout()
	return c
}
func (c *LocationsController) RegisterRoutes() http.Handler {
	m := http.NewServeMux()
	limit := ratelimit.NewAPIDefaultLimiter(ratelimit.NewStore())
	for _, p := range []string{"", "/api/v1"} {
		base := p + "/campaigns/{id}/locations"
		m.HandleFunc("GET "+base, c.Page)
		m.Handle("POST "+base+"/actions", limit.Middleware(http.HandlerFunc(c.Command)))
		m.Handle("POST "+base+"/imports", limit.Middleware(http.HandlerFunc(c.Upload)))
		m.HandleFunc("GET "+base+"/imports/{importID}", c.Import)
		m.HandleFunc("GET "+base+"/imports/{importID}/original", c.Original)
		m.HandleFunc("GET "+base+"/export.csv", c.Export)
		m.HandleFunc("GET "+base+"/template.csv", c.Export)
	}
	return middleware.Chain(m, session.SM.SessionMiddleware, middleware.MaxBodySize(11<<20), middleware.CSRF, middleware.NoCacheHeaders)
}
func locationQuery(r *http.Request) (locations.Query, error) {
	v := r.URL.Query()
	q := locations.Query{Search: v.Get("q"), State: v.Get("state"), Scope: v.Get("scope"), Category: v.Get("category"), PointSearch: v.Get("point_q"), PointState: v.Get("point_state")}
	var e error
	for k, target := range map[string]*int{"page": &q.Page, "point_page": &q.PointPage} {
		if v.Get(k) != "" {
			*target, e = strconv.Atoi(v.Get(k))
			if e != nil {
				return q, services.ErrInvalidFilter
			}
		}
	}
	if v.Get("list_id") != "" {
		q.ListID, e = strconv.ParseInt(v.Get("list_id"), 10, 64)
		if e != nil {
			return q, services.ErrInvalidFilter
		}
	}
	return services.NormalizeLocations(q)
}
func (c *LocationsController) Page(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	q, e := locationQuery(r)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	d, e := c.service.Workspace(r.Context(), a, pathID(r), q)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	if isAPI(r) {
		c.JSON(w, 200, map[string]any{"data": d})
		return
	}
	c.Render(w, r, pages.LocationsPage(d))
}
func decodeLocationCommand(r *http.Request) (locations.Command, error) {
	var cmd locations.Command
	if strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		dec := json.NewDecoder(io.LimitReader(r.Body, 1<<20))
		dec.DisallowUnknownFields()
		e := dec.Decode(&cmd)
		if e == nil {
			var extra any
			if dec.Decode(&extra) != io.EOF {
				e = fmt.Errorf("Use one command")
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
	for k, v := range map[string]*string{"title": &cmd.Title, "description": &cmd.Description, "scope": &cmd.Scope, "category": &cmd.Category, "reason": &cmd.Reason, "mode": &cmd.Mode} {
		if _, ok := r.Form[k]; ok {
			*v = r.FormValue(k)
		}
	}
	for k, v := range map[string]*bool{"shared_ack": &cmd.SharedAck, "duplicate_ack": &cmd.DuplicateAck, "link": &cmd.Link, "replace_link": &cmd.ReplaceLink, "reviewed": &cmd.Reviewed} {
		if _, ok := r.Form[k]; ok {
			*v = r.FormValue(k) == "on" || r.FormValue(k) == "true"
		}
	}
	for k, v := range map[string]*string{"name": &cmd.Point.Name, "number": &cmd.Point.Number, "address": &cmd.Point.Address, "city": &cmd.Point.City, "state": &cmd.Point.State, "postal": &cmd.Point.Postal, "country": &cmd.Point.Country, "latitude": &cmd.Point.Latitude, "longitude": &cmd.Point.Longitude} {
		if _, ok := r.Form["point."+k]; ok {
			*v = r.FormValue("point." + k)
		}
	}
	var e error
	if r.FormValue("point.kind") != "" {
		cmd.Point.Kind, e = strconv.Atoi(r.FormValue("point.kind"))
		if e != nil {
			return cmd, e
		}
	}
	if r.FormValue("point.market_id") != "" {
		cmd.Point.MarketID, e = strconv.ParseInt(r.FormValue("point.market_id"), 10, 64)
		if e != nil {
			return cmd, e
		}
	}
	if r.FormValue("worksheet") != "" {
		cmd.Worksheet, e = strconv.Atoi(r.FormValue("worksheet"))
		if e != nil {
			return cmd, e
		}
	}
	cmd.Mapping = map[string]int{}
	for _, f := range locations.Fields {
		v := r.FormValue("mapping." + f)
		if v != "" && v != "-1" {
			cmd.Mapping[f], e = strconv.Atoi(v)
			if e != nil {
				return cmd, e
			}
		}
	}
	for _, raw := range r.Form["selection"] {
		var s locations.SelectedPoint
		if e = json.Unmarshal([]byte(raw), &s); e != nil {
			return cmd, e
		}
		cmd.Selection = append(cmd.Selection, s)
	}
	return cmd, nil
}
func (c *LocationsController) Command(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	cmd, e := decodeLocationCommand(r)
	if e != nil {
		c.failure(w, r, services.ErrInvalidFilter)
		return
	}
	d, e := c.service.Command(r.Context(), a, pathID(r), cmd)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	c.result(w, r, d)
}
func (c *LocationsController) Upload(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	if e := r.ParseMultipartForm(1 << 20); e != nil {
		c.failure(w, r, services.ErrInvalidFilter)
		return
	}
	defer r.MultipartForm.RemoveAll()
	var cmd locations.Command
	if e := json.Unmarshal([]byte(r.FormValue("command")), &cmd); e != nil {
		c.failure(w, r, services.ErrInvalidFilter)
		return
	}
	cmd.Reason = r.FormValue("reason")
	file, header, e := r.FormFile("file")
	if e != nil {
		c.failure(w, r, services.ErrInvalidFilter)
		return
	}
	defer file.Close()
	d, e := c.service.Upload(r.Context(), a, pathID(r), cmd, header.Filename, file)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	c.result(w, r, d)
}
func (c *LocationsController) result(w http.ResponseWriter, r *http.Request, d locations.Result) {
	if isAPI(r) {
		c.JSON(w, 200, map[string]any{"data": d})
		return
	}
	to := fmt.Sprintf("/campaigns/%d/locations?list_id=%d", pathID(r), d.ListID)
	if d.ImportID > 0 {
		to = fmt.Sprintf("/campaigns/%d/locations/imports/%d", pathID(r), d.ImportID)
	}
	http.Redirect(w, r, to, 303)
}
func (c *LocationsController) Import(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	id, e := strconv.ParseInt(r.PathValue("importID"), 10, 64)
	page := 1
	if r.URL.Query().Get("page") != "" {
		page, e = strconv.Atoi(r.URL.Query().Get("page"))
	}
	if e != nil {
		c.failure(w, r, services.ErrInvalidFilter)
		return
	}
	d, e := c.service.Import(r.Context(), a, pathID(r), id, page)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	if isAPI(r) {
		c.JSON(w, 200, map[string]any{"data": d})
		return
	}
	c.Render(w, r, pages.LocationImportPage(d, page))
}
func (c *LocationsController) Original(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	id, e := strconv.ParseInt(r.PathValue("importID"), 10, 64)
	if e != nil {
		c.failure(w, r, services.ErrNotFound)
		return
	}
	file, info, e := c.service.Original(r.Context(), a, pathID(r), id)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	defer file.Close()
	w.Header().Set("Content-Type", info.MIME)
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename=%q`, strings.Map(func(c rune) rune {
		if c == '\r' || c == '\n' || c == '"' {
			return '-'
		}
		return c
	}, info.Name)))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeContent(w, r, info.Name, info.Modified, file)
}
func (c *LocationsController) Export(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	id := int64(0)
	var e error
	if !strings.HasSuffix(r.URL.Path, "template.csv") {
		id, e = strconv.ParseInt(r.URL.Query().Get("list_id"), 10, 64)
		if e != nil || id <= 0 {
			c.failure(w, r, services.ErrInvalidFilter)
			return
		}
	}
	body, e := c.service.CSV(r.Context(), a, pathID(r), id)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="locations-%d.csv"`, id))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Write(body)
}
func (c *LocationsController) failure(w http.ResponseWriter, r *http.Request, e error) {
	var v *services.ValidationError
	if !errors.As(e, &v) {
		c.AppController.failure(w, r, e)
		return
	}
	if isAPI(r) {
		c.JSON(w, 422, map[string]any{"error": "Review the submitted change", "fields": v.Fields})
		return
	}
	w.WriteHeader(422)
	c.Render(w, r, pages.WorkspaceErrorPage(422, v.Error()))
}
