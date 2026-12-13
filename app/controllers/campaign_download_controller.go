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
	"strings"
	"time"
)

type CampaignDownloadController struct {
	*AppController
	accounts  *services.AccountService
	downloads *services.CampaignDownloadService
}

func NewCampaignDownloadController(a *services.AccountService, s *services.CampaignDownloadService) *CampaignDownloadController {
	c := &CampaignDownloadController{NewAppController(), a, s}
	c.SetWorkspaceLayout()
	return c
}
func (c *CampaignDownloadController) RegisterRoutes() http.Handler {
	m := http.NewServeMux()
	limit := ratelimit.NewAPIDefaultLimiter(ratelimit.NewStore())
	for _, p := range []string{"", "/api/v1"} {
		for _, b := range []string{p + "/downloads", p + "/campaigns/{id}/downloads"} {
			m.HandleFunc("GET "+b, c.Index)
			m.HandleFunc("GET "+b+"/{jobID}", c.Detail)
			m.HandleFunc("GET "+b+"/{jobID}/download", c.Download)
			m.HandleFunc("POST "+b+"/{jobID}/cancel", c.Cancel)
			m.Handle("POST "+b+"/{jobID}/retry", limit.Middleware(http.HandlerFunc(c.Retry)))
		}
		m.Handle("POST "+p+"/campaigns/{id}/downloads", limit.Middleware(http.HandlerFunc(c.Create)))
	}
	return middleware.Chain(m, session.SM.SessionMiddleware, middleware.MaxBodySize(1<<20), middleware.CSRF, middleware.NoCacheHeaders)
}
func downloadCampaignID(r *http.Request) int64 {
	if r.PathValue("id") == "" {
		return 0
	}
	return pathID(r)
}
func (c *CampaignDownloadController) Index(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	page := 1
	var entry int64
	var e error
	if raw := r.URL.Query().Get("page"); raw != "" {
		page, e = strconv.Atoi(raw)
		if e != nil {
			c.failure(w, r, services.ErrInvalidFilter)
			return
		}
	}
	if raw := r.URL.Query().Get("entry_id"); raw != "" {
		entry, e = strconv.ParseInt(raw, 10, 64)
		if e != nil {
			c.failure(w, r, services.ErrInvalidFilter)
			return
		}
	}
	d, e := c.downloads.Page(r.Context(), a, downloadCampaignID(r), entry, page)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	if isAPI(r) {
		c.JSON(w, 200, map[string]any{"data": d})
		return
	}
	d.RequestKey = contractKey()
	c.Render(w, r, pages.CampaignDownloadsPage(d, nil))
}
func (c *CampaignDownloadController) Create(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	var o models.DownloadOptions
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
		o.Kind = r.PostForm.Get("kind")
		o.Format = r.PostForm.Get("format")
		o.RequestKey = r.PostForm.Get("request_key")
		o.MapStyle = r.PostForm.Get("map_style")
		o.Draft = r.PostForm.Get("draft") == "1"
		if raw := r.PostForm.Get("entry_id"); raw != "" {
			var e error
			o.EntryID, e = strconv.ParseInt(raw, 10, 64)
			if e != nil {
				c.failure(w, r, services.ErrInvalidFilter)
				return
			}
		}
		choices := r.PostForm["choice"]
		if single := r.PostForm.Get("document"); single != "" {
			o.Kind = "pdf"
			choices = []string{single}
		}
		if o.Kind != "photos" {
			for _, choice := range choices {
				pair := strings.Split(choice, ":")
				if len(pair) != 2 {
					c.failure(w, r, services.ErrInvalidFilter)
					return
				}
				id, e := strconv.ParseInt(pair[0], 10, 64)
				if e != nil {
					c.failure(w, r, services.ErrInvalidFilter)
					return
				}
				o.Selections = append(o.Selections, models.DownloadSelection{MarketID: id, Types: []string{pair[1]}})
			}
		}
	}
	j, e := c.downloads.Request(r.Context(), a, pathID(r), o)
	if e != nil {
		var v *services.ValidationError
		if !isAPI(r) && errors.As(e, &v) {
			d, err := c.downloads.Page(r.Context(), a, pathID(r), o.EntryID, 1)
			if err == nil {
				d.RequestKey = o.RequestKey
				d.Input = &o
				d.Format = o.Format
				w.WriteHeader(422)
				c.Render(w, r, pages.CampaignDownloadsPage(d, v.Fields))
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
	c.Redirect(w, r, fmt.Sprintf("/downloads/%d", j.ID), 303)
}
func (c *CampaignDownloadController) Detail(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	j, e := c.downloads.Job(r.Context(), a, downloadCampaignID(r), pdfJobID(r))
	if e != nil {
		c.failure(w, r, e)
		return
	}
	if isAPI(r) {
		c.JSON(w, 200, map[string]any{"data": j})
		return
	}
	c.Render(w, r, pages.CampaignDownloadJobPage(j, contractKey()))
}
func (c *CampaignDownloadController) Download(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	j, f, info, e := c.downloads.Download(r.Context(), a, downloadCampaignID(r), pdfJobID(r))
	if errors.Is(e, services.ErrDownloadExpired) {
		http.Error(w, e.Error(), http.StatusGone)
		return
	}
	if e != nil {
		c.failure(w, r, e)
		return
	}
	defer f.Close()
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(30 * time.Minute))
	mimeType := "application/zip"
	if j.Kind == "pdf" {
		mimeType = "application/pdf"
	}
	w.Header().Set("Content-Type", mimeType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": j.Name}))
	w.Header().Set("ETag", `"`+j.Asset.Digest+`"`)
	http.ServeContent(w, r, j.Name, info.Modified, f)
}
func (c *CampaignDownloadController) Cancel(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	if e := c.downloads.Cancel(r.Context(), a, downloadCampaignID(r), pdfJobID(r)); e != nil {
		c.failure(w, r, e)
		return
	}
	if isAPI(r) {
		c.JSON(w, 200, map[string]any{"state": "cancelled"})
		return
	}
	c.Redirect(w, r, fmt.Sprintf("/downloads/%d", pdfJobID(r)), 303)
}
func (c *CampaignDownloadController) Retry(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	var body struct {
		RequestKey string `json:"request_key"`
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
		body.RequestKey = r.PostForm.Get("request_key")
	}
	j, e := c.downloads.Retry(r.Context(), a, downloadCampaignID(r), pdfJobID(r), body.RequestKey)
	if errors.Is(e, services.ErrDownloadExpired) {
		http.Error(w, e.Error(), 410)
		return
	}
	if e != nil {
		c.failure(w, r, e)
		return
	}
	if isAPI(r) {
		c.JSON(w, 202, map[string]any{"data": j})
		return
	}
	c.Redirect(w, r, fmt.Sprintf("/downloads/%d", j.ID), 303)
}
