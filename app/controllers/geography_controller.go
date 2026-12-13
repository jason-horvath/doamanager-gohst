package controllers

import (
	"encoding/json"
	"errors"
	"gohst/app/models"
	"gohst/app/services"
	"gohst/internal/middleware"
	"gohst/internal/ratelimit"
	"gohst/internal/session"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

type GeographyController struct {
	*AppController
	accounts  *services.AccountService
	geography *services.GeographyService
}

func NewGeographyController(a *services.AccountService, s *services.GeographyService) *GeographyController {
	return &GeographyController{NewAppController(), a, s}
}
func (c *GeographyController) RegisterRoutes() http.Handler {
	m := http.NewServeMux()
	limit := ratelimit.NewAPIDefaultLimiter(ratelimit.NewStore())
	base := "/api/v1/campaigns/{id}/geography"
	m.HandleFunc("GET "+base, c.Status)
	m.Handle("POST "+base+"/classify", limit.Middleware(http.HandlerFunc(c.Classify)))
	m.Handle("GET "+base+"/query", limit.Middleware(http.HandlerFunc(c.Query)))
	return middleware.Chain(m, session.SM.SessionMiddleware, middleware.CSRF, middleware.NoCacheHeaders)
}
func (c *GeographyController) Status(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, true)
	if !ok {
		return
	}
	d, e := c.geography.Status(r.Context(), a, pathID(r))
	if e != nil {
		c.failure(w, r, e)
		return
	}
	c.JSON(w, 200, map[string]any{"data": d})
}
func geographyRequest(r *http.Request) (models.GeographyQuery, error) {
	q := models.GeographyQuery{}
	values, e := url.ParseQuery(r.URL.RawQuery)
	if e != nil {
		return q, services.ErrInvalidFilter
	}
	for name, target := range map[string]*int64{"snapshot_id": &q.SnapshotID, "dataset_id": &q.DatasetID} {
		*target, e = strconv.ParseInt(values.Get(name), 10, 64)
		if e != nil {
			return q, services.ErrInvalidFilter
		}
	}
	q.Mode = values.Get("mode")
	q.Kind = values.Get("kind")
	if raw := values.Get("codes"); raw != "" {
		q.Codes = strings.FieldsFunc(raw, func(c rune) bool { return c == ',' || c == ' ' || c == '\n' || c == '\t' })
	}
	q.BorderMiles = 2
	if raw := values.Get("border_miles"); raw != "" {
		q.BorderMiles, e = strconv.ParseFloat(raw, 64)
		if e != nil {
			return q, services.ErrInvalidFilter
		}
	}
	if raw := values.Get("offset"); raw != "" {
		q.Offset, e = strconv.Atoi(raw)
		if e != nil {
			return q, services.ErrInvalidFilter
		}
	}
	if raw := values.Get("bounds"); raw != "" {
		parts := strings.Split(raw, ",")
		if len(parts) != 4 {
			return q, services.ErrInvalidFilter
		}
		b := models.GeographyBounds{}
		for i, target := range []*float64{&b.West, &b.South, &b.East, &b.North} {
			*target, e = strconv.ParseFloat(parts[i], 64)
			if e != nil {
				return q, services.ErrInvalidFilter
			}
		}
		q.Bounds = &b
	}
	for name, target := range map[string]**float64{"latitude": &q.Latitude, "longitude": &q.Longitude} {
		if raw := values.Get(name); raw != "" {
			v, err := strconv.ParseFloat(raw, 64)
			if err != nil {
				return q, services.ErrInvalidFilter
			}
			*target = &v
		}
	}
	return q, nil
}
func (c *GeographyController) Query(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, true)
	if !ok {
		return
	}
	q, e := geographyRequest(r)
	if e == nil {
		var d models.GeographyResult
		d, e = c.geography.Query(r.Context(), a, pathID(r), q)
		if e == nil {
			c.JSON(w, 200, map[string]any{"data": d})
			return
		}
	}
	var v *services.ValidationError
	if errors.As(e, &v) {
		c.JSON(w, 422, map[string]any{"error": "Review the geographic selection.", "fields": v.Fields})
		return
	}
	c.failure(w, r, e)
}

func (c *GeographyController) Classify(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, true)
	if !ok {
		return
	}
	media, _, e := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if e != nil || media != "application/json" {
		c.JSON(w, 415, map[string]string{"error": "Send a JSON classification request."})
		return
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256<<10))
	decoder.DisallowUnknownFields()
	var input models.GeographyBatch
	if e = decoder.Decode(&input); e != nil {
		c.failure(w, r, services.ErrInvalidFilter)
		return
	}
	var extra any
	if decoder.Decode(&extra) != io.EOF {
		c.failure(w, r, services.ErrInvalidFilter)
		return
	}
	d, e := c.geography.Classify(r.Context(), a, pathID(r), input)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	c.JSON(w, 200, map[string]any{"data": d})
}
