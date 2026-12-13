package controllers

import (
	"encoding/json"
	"errors"
	"fmt"
	"gohst/app/models"
	"gohst/app/services"
	"gohst/internal/middleware"
	"gohst/internal/session"
	"gohst/views/pages"
	"net/http"
	"strconv"
	"strings"
)

type CampaignMediaController struct {
	*AppController
	accounts *services.AccountService
	media    *services.CampaignMediaService
}

func NewCampaignMediaController(a *services.AccountService, s *services.CampaignMediaService) *CampaignMediaController {
	c := &CampaignMediaController{NewAppController(), a, s}
	c.SetWorkspaceLayout()
	return c
}
func (c *CampaignMediaController) RegisterRoutes() http.Handler {
	m := http.NewServeMux()
	for _, prefix := range []string{"", "/api/v1"} {
		base := prefix + "/campaigns/{id}/media"
		m.HandleFunc("GET "+base, c.Index)
		m.HandleFunc("GET "+base+"/add", c.Candidates)
		m.HandleFunc("GET "+base+"/history", c.History)
		m.HandleFunc("GET "+base+"/{entryID}", c.Detail)
		m.HandleFunc("POST "+base+"/preview", c.Preview)
		m.HandleFunc("POST "+base+"/actions", c.Apply)
	}
	return middleware.Chain(m, session.SM.SessionMiddleware, middleware.MaxBodySize(1<<20), middleware.CSRF, middleware.NoCacheHeaders)
}
func mediaEntryID(r *http.Request) int64 {
	id, _ := strconv.ParseInt(r.PathValue("entryID"), 10, 64)
	return id
}
func mediaHTTPQuery(r *http.Request) (models.MediaQuery, error) {
	v := r.URL.Query()
	q := models.MediaQuery{Query: v.Get("q"), State: v.Get("state"), Sort: v.Get("sort"), Source: v.Get("source"), Target: v.Get("target"), RequestedOnly: v.Get("requested_only") != "0"}
	var e error
	q.Page, q.PageSize, e = campaignPageQuery(r)
	if e != nil {
		return q, e
	}
	for key, target := range map[string]*int64{"vendor_id": &q.VendorID, "format_id": &q.FormatID} {
		if raw := v.Get(key); raw != "" {
			*target, e = strconv.ParseInt(raw, 10, 64)
			if e != nil {
				return q, e
			}
		}
	}
	if raw := v.Get("market_id"); raw != "" {
		id, err := strconv.ParseInt(raw, 10, 64)
		if err != nil {
			return q, err
		}
		q.MarketID = &id
	}
	return q, nil
}
func (c *CampaignMediaController) Index(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	q, e := mediaHTTPQuery(r)
	if e != nil {
		c.failure(w, r, services.ErrInvalidFilter)
		return
	}
	d, e := c.media.Browse(r.Context(), a, pathID(r), q)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	if isAPI(r) {
		c.JSON(w, 200, map[string]any{"data": d})
		return
	}
	d.RequestKey = contractKey()
	c.Render(w, r, pages.CampaignMediaPage(d, nil))
}
func (c *CampaignMediaController) Candidates(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	q, e := mediaHTTPQuery(r)
	if e != nil {
		c.failure(w, r, services.ErrInvalidFilter)
		return
	}
	d, e := c.media.Candidates(r.Context(), a, pathID(r), q)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	if isAPI(r) {
		c.JSON(w, 200, map[string]any{"data": d})
		return
	}
	d.RequestKey = contractKey()
	c.Render(w, r, pages.CampaignMediaCandidatesPage(d, nil))
}
func (c *CampaignMediaController) Detail(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	page, purchases := 1, 1
	for key, p := range map[string]*int{"page": &page, "purchase_page": &purchases} {
		if v := r.URL.Query().Get(key); v != "" {
			n, e := strconv.Atoi(v)
			if e != nil {
				c.failure(w, r, services.ErrInvalidFilter)
				return
			}
			*p = n
		}
	}
	d, e := c.media.Detail(r.Context(), a, pathID(r), mediaEntryID(r), page, purchases)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	if isAPI(r) {
		c.JSON(w, 200, map[string]any{"data": d})
		return
	}
	d.RequestKey = contractKey()
	c.Render(w, r, pages.CampaignMediaDetailPage(d, nil))
}
func mediaHTTPCommand(r *http.Request) (models.MediaCommand, error) {
	var c models.MediaCommand
	if isAPI(r) {
		e := decodeChanges(r, &c)
		return c, e
	}
	if e := r.ParseForm(); e != nil {
		return c, e
	}
	if raw := r.PostForm.Get("command"); raw != "" {
		decoder := json.NewDecoder(strings.NewReader(raw))
		decoder.DisallowUnknownFields()
		e := decoder.Decode(&c)
		return c, e
	}
	c.Action = r.PostForm.Get("action")
	c.RequestKey = r.PostForm.Get("request_key")
	c.Reason = r.PostForm.Get("reason")
	c.Source = r.PostForm.Get("source")
	c.UseHistory = r.PostForm.Get("use_history") == "1"
	c.AgencyFingerprint = r.PostForm.Get("agency_fingerprint")
	if c.Action == "remove-map" {
		c.Action = "remove"
		v := true
		c.LeaveOnMap = &v
	} else if c.Action == "remove" {
		v := false
		c.LeaveOnMap = &v
	}
	for _, v := range r.PostForm["choice_id"] {
		id, e := strconv.ParseInt(v, 10, 64)
		if e != nil {
			return c, e
		}
		choice := models.MediaChoice{ID: id, Fingerprint: r.PostForm.Get(fmt.Sprintf("choice_%d_fingerprint", id))}
		if raw := r.PostForm.Get(fmt.Sprintf("choice_%d_revision", id)); raw != "" {
			choice.Revision, e = strconv.ParseInt(raw, 10, 64)
			if e != nil {
				return c, e
			}
		}
		if c.Action == "update" {
			choice.Fields = map[string]string{}
			for key, values := range r.PostForm {
				if strings.HasPrefix(key, "field_") && len(values) > 0 && strings.TrimSpace(values[0]) != "" {
					choice.Fields[strings.TrimPrefix(key, "field_")] = values[0]
				}
			}
		}
		c.Choices = append(c.Choices, choice)
	}
	c.Pricing = models.MediaPricing{MediaMargin: r.PostForm.Get("media_margin"), ProductionMargin: r.PostForm.Get("production_margin"), InstallMargin: r.PostForm.Get("install_margin"), Commission: r.PostForm.Get("commission"), CommissionOnlyZero: r.PostForm.Get("commission_only_zero") == "1", Rule: r.PostForm.Get("pricing_rule"), IncludeInstall: r.PostForm.Get("include_install") == "1", IncludeProduction: r.PostForm.Get("include_production") == "1", IncludePhoto: r.PostForm.Get("include_photo") == "1"}
	return c, nil
}
func (c *CampaignMediaController) Preview(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	cmd, e := mediaHTTPCommand(r)
	if e != nil {
		c.failure(w, r, services.ErrInvalidFilter)
		return
	}
	d, e := c.media.Preview(r.Context(), a, pathID(r), cmd)
	if e != nil {
		c.commandFailure(w, r, a, cmd, e)
		return
	}
	if isAPI(r) {
		c.JSON(w, 200, map[string]any{"data": d})
		return
	}
	c.Render(w, r, pages.CampaignMediaPreviewPage(d))
}
func (c *CampaignMediaController) Apply(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	cmd, e := mediaHTTPCommand(r)
	if e != nil {
		c.failure(w, r, services.ErrInvalidFilter)
		return
	}
	result, e := c.media.Apply(r.Context(), a, pathID(r), cmd)
	if e != nil {
		c.commandFailure(w, r, a, cmd, e)
		return
	}
	if isAPI(r) {
		c.JSON(w, 200, map[string]any{"data": result})
		return
	}
	session.FromContext(r.Context()).SetFlash("success", fmt.Sprintf("Media saved: %d entries changed.", result.Changed))
	target := fmt.Sprintf("/campaigns/%d/media", pathID(r))
	if len(result.IDs) == 1 && cmd.Action != "exclude" && cmd.Action != "unexclude" {
		target += fmt.Sprintf("/%d", result.IDs[0])
	}
	if cmd.Action == "remove" && len(result.IDs) != 1 {
		target = fmt.Sprintf("/campaigns/%d/media?state=removed", pathID(r))
	}
	if cmd.Action == "exclude" || cmd.Action == "unexclude" {
		target = fmt.Sprintf("/campaigns/%d/media?state=excluded", pathID(r))
	}
	c.Redirect(w, r, target, 303)
}
func (c *CampaignMediaController) commandFailure(w http.ResponseWriter, r *http.Request, a models.StaffProfile, cmd models.MediaCommand, e error) {
	var validation *services.ValidationError
	if isAPI(r) {
		if errors.As(e, &validation) {
			c.JSON(w, 422, map[string]any{"error": "Check the submitted fields.", "fields": validation.Fields})
		} else {
			c.failure(w, r, e)
		}
		return
	}

	if errors.As(e, &validation) {
		q := models.MediaQuery{Page: 1, PageSize: 25}
		if cmd.Action == "add" {
			q.Source = cmd.Source
			d, readErr := c.media.Candidates(r.Context(), a, pathID(r), q)
			if readErr == nil {
				d.RequestKey = contractKey()
				w.WriteHeader(422)
				c.Render(w, r, pages.CampaignMediaCandidatesPage(d, validation.Fields))
				return
			}
		} else if len(cmd.Choices) == 1 && cmd.Action == "update" {
			d, readErr := c.media.Detail(r.Context(), a, pathID(r), cmd.Choices[0].ID, 1, 1)
			if readErr == nil {
				for k, v := range cmd.Choices[0].Fields {
					d.Detail.Values[k] = v
				}
				d.RequestKey = cmd.RequestKey
				w.WriteHeader(422)
				c.Render(w, r, pages.CampaignMediaDetailPage(d, validation.Fields))
				return
			}
		} else {
			d, readErr := c.media.Browse(r.Context(), a, pathID(r), q)
			if readErr == nil {
				d.RequestKey = contractKey()
				w.WriteHeader(422)
				c.Render(w, r, pages.CampaignMediaPage(d, validation.Fields))
				return
			}
		}
	}
	c.failure(w, r, e)
}

func (c *CampaignMediaController) History(w http.ResponseWriter, r *http.Request) {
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
	d, e := c.media.History(r.Context(), a, pathID(r), page)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	if isAPI(r) {
		c.JSON(w, 200, map[string]any{"data": d})
		return
	}
	c.Render(w, r, pages.CampaignMediaHistoryPage(d))
}

// Media filter prerequisites are user-correctable validation failures.
func (c *CampaignMediaController) failure(w http.ResponseWriter, r *http.Request, err error) {
	var validation *services.ValidationError
	if !errors.As(err, &validation) {
		c.AppController.failure(w, r, err)
		return
	}
	if isAPI(r) {
		c.JSON(w, 422, map[string]any{"error": "Check the submitted fields.", "fields": validation.Fields})
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusUnprocessableEntity)
	c.Render(w, r, pages.WorkspaceErrorPage(http.StatusUnprocessableEntity, validation.Error()))
}
