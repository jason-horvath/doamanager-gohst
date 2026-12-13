package controllers

import (
	"errors"
	"fmt"
	"gohst/app/models"
	"gohst/app/services"
	"gohst/internal/middleware"
	"gohst/internal/ratelimit"
	"gohst/internal/session"
	"gohst/views/pages"
	"mime"
	"net/http"
	"strconv"
)

type CampaignPDFController struct {
	*AppController
	accounts *services.AccountService
	pdfs     *services.CampaignPDFService
}

func NewCampaignPDFController(a *services.AccountService, s *services.CampaignPDFService) *CampaignPDFController {
	c := &CampaignPDFController{NewAppController(), a, s}
	c.SetWorkspaceLayout()
	return c
}
func (c *CampaignPDFController) RegisterRoutes() http.Handler {
	m := http.NewServeMux()
	limit := ratelimit.NewAPIDefaultLimiter(ratelimit.NewStore())
	for _, prefix := range []string{"", "/api/v1"} {
		base := prefix + "/campaigns/{id}/pdfs"
		m.HandleFunc("GET "+base, c.Index)
		m.Handle("POST "+base, limit.Middleware(http.HandlerFunc(c.Create)))
		m.HandleFunc("POST "+base+"/format", c.Format)
		m.HandleFunc("GET "+base+"/{jobID}", c.Detail)
		m.HandleFunc("GET "+base+"/{jobID}/download", c.Download)
		m.HandleFunc("POST "+base+"/{jobID}/cancel", c.Cancel)
		m.Handle("POST "+base+"/{jobID}/retry", limit.Middleware(http.HandlerFunc(c.Retry)))
	}
	return middleware.Chain(m, session.SM.SessionMiddleware, middleware.MaxBodySize(1<<20), middleware.CSRF, middleware.NoCacheHeaders)
}
func pdfJobID(r *http.Request) int64 {
	id, _ := strconv.ParseInt(r.PathValue("jobID"), 10, 64)
	return id
}
func (c *CampaignPDFController) Index(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	page := 1
	var e error
	if raw := r.URL.Query().Get("page"); raw != "" {
		page, e = strconv.Atoi(raw)
		if e != nil {
			c.failure(w, r, services.ErrInvalidFilter)
			return
		}
	}
	o := models.CampaignPDFOptions{UseDefaults: true}
	if raw := r.URL.Query().Get("market_id"); raw != "" {
		o.MarketID, e = strconv.ParseInt(raw, 10, 64)
		if e != nil {
			c.failure(w, r, services.ErrInvalidFilter)
			return
		}
	}
	if raw := r.URL.Query().Get("entry_id"); raw != "" {
		o.EntryID, e = strconv.ParseInt(raw, 10, 64)
		if e != nil {
			c.failure(w, r, services.ErrInvalidFilter)
			return
		}
	}
	d, e := c.pdfs.Page(r.Context(), a, pathID(r), o, page)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	if isAPI(r) {
		c.JSON(w, 200, map[string]any{"data": d})
		return
	}
	d.Snapshot.Options.RequestKey = contractKey()
	c.Render(w, r, pages.CampaignPDFPage(d, nil))
}
func (c *CampaignPDFController) Create(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	var o models.CampaignPDFOptions
	if isAPI(r) {
		if decodeChanges(r, &o) != nil {
			c.failure(w, r, services.ErrInvalidFilter)
			return
		}
	} else {
		if r.ParseForm() != nil {
			c.failure(w, r, services.ErrInvalidFilter)
			return
		}
		var e error
		o.MarketID, e = strconv.ParseInt(r.PostForm.Get("market_id"), 10, 64)
		if e != nil {
			c.failure(w, r, services.ErrInvalidFilter)
			return
		}
		if raw := r.PostForm.Get("entry_id"); raw != "" {
			o.EntryID, e = strconv.ParseInt(raw, 10, 64)
			if e != nil {
				c.failure(w, r, services.ErrInvalidFilter)
				return
			}
		}
		o.Format = r.PostForm.Get("format")
		o.RequestKey = r.PostForm.Get("request_key")
		o.MapStyle = r.PostForm.Get("map_style")
		o.Draft = r.PostForm.Get("draft") == "1"
		o.Cover = r.PostForm.Get("cover") == "1"
		o.Key = r.PostForm.Get("key") == "1"
		o.MapOnly = r.PostForm.Get("map_only") == "1"
	}
	j, e := c.pdfs.Request(r.Context(), a, pathID(r), o)
	if e != nil {
		var validation *services.ValidationError
		if !isAPI(r) && errors.As(e, &validation) {
			d, readErr := c.pdfs.Page(r.Context(), a, pathID(r), o, 1)
			if readErr == nil {
				d.Snapshot.Options = o
				w.WriteHeader(422)
				c.Render(w, r, pages.CampaignPDFPage(d, validation.Fields))
				return
			}
		}
		c.failure(w, r, e)
		return
	}
	if isAPI(r) {
		c.JSON(w, 202, map[string]any{"data": j})
		return
	}
	c.Redirect(w, r, fmt.Sprintf("/campaigns/%d/pdfs/%d", pathID(r), j.ID), 303)
}
func (c *CampaignPDFController) Detail(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	j, e := c.pdfs.Job(r.Context(), a, pathID(r), pdfJobID(r))
	if e != nil {
		c.failure(w, r, e)
		return
	}
	if isAPI(r) {
		c.JSON(w, 200, map[string]any{"data": j})
		return
	}
	c.Render(w, r, pages.CampaignPDFJobPage(j, contractKey()))
}
func (c *CampaignPDFController) Download(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	j, f, info, e := c.pdfs.Download(r.Context(), a, pathID(r), pdfJobID(r))
	if e != nil {
		c.failure(w, r, e)
		return
	}
	defer f.Close()
	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": j.Name}))
	w.Header().Set("ETag", `"`+j.Digest+`"`)
	http.ServeContent(w, r, j.Name, info.Modified, f)
}
func (c *CampaignPDFController) Cancel(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	if e := c.pdfs.Cancel(r.Context(), a, pathID(r), pdfJobID(r)); e != nil {
		c.failure(w, r, e)
		return
	}
	if isAPI(r) {
		c.JSON(w, 200, map[string]any{"state": "cancelled"})
		return
	}
	c.Redirect(w, r, fmt.Sprintf("/campaigns/%d/pdfs/%d", pathID(r), pdfJobID(r)), 303)
}
func (c *CampaignPDFController) Retry(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	if r.ParseForm() != nil {
		c.failure(w, r, services.ErrInvalidFilter)
		return
	}
	key := r.PostForm.Get("request_key")
	if isAPI(r) {
		var body struct {
			RequestKey string `json:"request_key"`
		}
		if decodeChanges(r, &body) != nil {
			c.failure(w, r, services.ErrInvalidFilter)
			return
		}
		key = body.RequestKey
	}
	j, e := c.pdfs.Retry(r.Context(), a, pathID(r), pdfJobID(r), key)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	if isAPI(r) {
		c.JSON(w, 202, map[string]any{"data": j})
		return
	}
	c.Redirect(w, r, fmt.Sprintf("/campaigns/%d/pdfs/%d", pathID(r), j.ID), 303)
}
func (c *CampaignPDFController) Format(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	var body struct {
		Format   string `json:"format"`
		Revision int64  `json:"revision"`
	}
	if isAPI(r) {
		if decodeChanges(r, &body) != nil {
			c.failure(w, r, services.ErrInvalidFilter)
			return
		}
	} else {
		if r.ParseForm() != nil {
			c.failure(w, r, services.ErrInvalidFilter)
			return
		}
		body.Format = r.PostForm.Get("format")
		var e error
		body.Revision, e = strconv.ParseInt(r.PostForm.Get("revision"), 10, 64)
		if e != nil {
			c.failure(w, r, services.ErrInvalidFilter)
			return
		}
	}
	if e := c.pdfs.SetFormat(r.Context(), a, pathID(r), body.Format, body.Revision); e != nil {
		c.failure(w, r, e)
		return
	}
	if isAPI(r) {
		c.JSON(w, 200, map[string]any{"saved": true})
		return
	}
	session.FromContext(r.Context()).SetFlash("success", "Default PDF identifier format saved.")
	c.Redirect(w, r, fmt.Sprintf("/campaigns/%d/pdfs", pathID(r)), 303)
}
