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
	"net/http"
	"strconv"
)

type VendorNoteController struct {
	*AppController
	accounts *services.AccountService
	notes    *services.VendorNoteService
	portal   bool
}

func NewVendorNoteController(a *services.AccountService, s *services.VendorNoteService, portal bool) *VendorNoteController {
	c := &VendorNoteController{NewAppController(), a, s, portal}
	if portal {
		c.View.SetLayout("layouts/portal")
	} else {
		c.SetWorkspaceLayout()
	}
	return c
}
func (c *VendorNoteController) RegisterRoutes() http.Handler {
	mux := http.NewServeMux()
	limit := ratelimit.NewAPIDefaultLimiter(ratelimit.NewStore())
	for _, prefix := range []string{"", "/api/v1"} {
		base := prefix + "/campaigns/{id}/vendor-notes"
		if c.portal {
			base = prefix + "/portal/companies/{companyID}/campaigns/{id}/vendor-notes"
		}
		mux.HandleFunc("GET "+base, c.Index)
		mux.HandleFunc("GET "+base+"/{noteID}", c.Detail)
		if !c.portal {
			mux.HandleFunc("GET "+base+"/new", c.Form)
			mux.Handle("POST "+base, limit.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { c.change(w, r, "create") })))
			mux.HandleFunc("GET "+base+"/{noteID}/correct", c.Form)
			mux.Handle("POST "+base+"/{noteID}/correct", limit.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { c.change(w, r, "correct") })))
			mux.HandleFunc("GET "+base+"/{noteID}/source", c.Source)
			for _, action := range []string{"archive", "restore"} {
				act := action
				mux.HandleFunc("GET "+base+"/{noteID}/"+act, func(w http.ResponseWriter, r *http.Request) { c.Confirm(w, r, act) })
				mux.Handle("POST "+base+"/{noteID}/"+act, limit.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { c.change(w, r, act) })))
			}
		}
	}
	return middleware.Chain(mux, session.SM.SessionMiddleware, middleware.MaxBodySize(1<<20), middleware.CSRF, middleware.NoCacheHeaders)
}
func (c *VendorNoteController) actor(w http.ResponseWriter, r *http.Request) (models.StaffProfile, bool) {
	if !c.portal {
		return c.staff(w, r, c.accounts, isAPI(r))
	}
	a, ok := c.signedIn(w, r, c.accounts, isAPI(r))
	if ok && a.Role != "vendor" {
		c.failure(w, r, services.ErrForbidden)
		return a, false
	}
	return a, ok
}
func (c *VendorNoteController) company(r *http.Request) int64 {
	if c.portal {
		return companyPathID(r)
	}
	return 0
}
func (c *VendorNoteController) Index(w http.ResponseWriter, r *http.Request) {
	a, ok := c.actor(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	f := models.VendorNoteFilter{Query: q.Get("q"), State: q.Get("state"), Sort: q.Get("sort")}
	var e error
	f.Page, f.PageSize, e = campaignPageQuery(r)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	if raw := q.Get("vendor_id"); raw != "" {
		f.VendorID, e = strconv.ParseInt(raw, 10, 64)
		if e != nil {
			c.failure(w, r, services.ErrInvalidFilter)
			return
		}
	}
	d, e := c.notes.List(r.Context(), a, pathID(r), c.company(r), f)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	if isAPI(r) {
		c.JSON(w, 200, map[string]any{"data": d})
		return
	}
	c.Render(w, r, pages.VendorNotesPage(d))
}
func (c *VendorNoteController) Detail(w http.ResponseWriter, r *http.Request) {
	a, ok := c.actor(w, r)
	if !ok {
		return
	}
	page, _, e := campaignPageQuery(r)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	if page == 0 {
		page = 1
	}
	d, e := c.notes.Detail(r.Context(), a, pathID(r), c.company(r), noteID(r), page)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	if isAPI(r) {
		c.JSON(w, 200, map[string]any{"data": d})
		return
	}
	c.Render(w, r, pages.VendorNotePage(d))
}
func (c *VendorNoteController) formData(r *http.Request, a models.StaffProfile) (models.VendorNotes, error) {
	if noteID(r) > 0 {
		return c.notes.Detail(r.Context(), a, pathID(r), 0, noteID(r), 1)
	}
	return c.notes.List(r.Context(), a, pathID(r), 0, models.VendorNoteFilter{})
}
func (c *VendorNoteController) Form(w http.ResponseWriter, r *http.Request) {
	a, ok := c.actor(w, r)
	if !ok {
		return
	}
	c.renderForm(w, r, a, models.VendorNoteChange{}, nil, 0)
}
func (c *VendorNoteController) renderForm(w http.ResponseWriter, r *http.Request, a models.StaffProfile, v models.VendorNoteChange, problems map[string]string, status int) {
	d, e := c.formData(r, a)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	if d.Campaign.RowStatus != 1 || d.Detail.Archived {
		c.failure(w, r, services.ErrDeleted)
		return
	}
	if status == 0 {
		v.Body = d.Detail.Body
		v.Revision = d.Detail.Revision
		v.VendorID = d.Detail.VendorID
	}
	if v.RequestKey == "" {
		v.RequestKey, e = documentNonce()
		if e != nil {
			c.failure(w, r, e)
			return
		}
	}
	if status > 0 {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(status)
	}
	c.Render(w, r, pages.VendorNoteFormPage(d, v, problems))
}
func (c *VendorNoteController) Confirm(w http.ResponseWriter, r *http.Request, action string) {
	a, ok := c.actor(w, r)
	if !ok {
		return
	}
	d, e := c.formData(r, a)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	key, e := documentNonce()
	if e != nil {
		c.failure(w, r, e)
		return
	}
	c.Render(w, r, pages.VendorNoteActionPage(d, action, key, "", nil))
}
func (c *VendorNoteController) change(w http.ResponseWriter, r *http.Request, action string) {
	a, ok := c.actor(w, r)
	if !ok {
		return
	}
	var v models.VendorNoteChange
	if isAPI(r) {
		if decodeChanges(r, &v) != nil {
			c.failure(w, r, services.ErrInvalidFilter)
			return
		}
	} else {
		if r.ParseForm() != nil {
			c.failure(w, r, services.ErrInvalidFilter)
			return
		}
		v.Body = r.FormValue("body")
		v.Reason = r.FormValue("reason")
		v.RequestKey = r.FormValue("request_key")
		for k, p := range map[string]*int64{"revision": &v.Revision, "vendor_id": &v.VendorID} {
			if raw := r.FormValue(k); raw != "" {
				n, e := strconv.ParseInt(raw, 10, 64)
				if e != nil {
					c.failure(w, r, services.ErrInvalidFilter)
					return
				}
				*p = n
			}
		}
	}
	n, e := c.notes.Change(r.Context(), a, pathID(r), noteID(r), action, v)
	if e != nil {
		var invalid *services.ValidationError
		problems := map[string]string{}
		status := 422
		if errors.As(e, &invalid) {
			problems = invalid.Fields
		} else if errors.Is(e, services.ErrConflict) {
			status = 409
			problems["_form"] = "This note changed. Your entries are preserved below; reload the current note before saving again."
		} else {
			c.failure(w, r, e)
			return
		}
		if isAPI(r) {
			c.JSON(w, status, map[string]any{"error": "Check the note fields.", "fields": problems})
			return
		}
		if action == "create" || action == "correct" {
			c.renderForm(w, r, a, v, problems, status)
		} else {
			d, er := c.formData(r, a)
			if er != nil {
				c.failure(w, r, er)
				return
			}
			w.WriteHeader(status)
			c.Render(w, r, pages.VendorNoteActionPage(d, action, v.RequestKey, v.Reason, problems))
		}
		return
	}
	if isAPI(r) {
		status := 200
		if action == "create" {
			status = 201
		}
		c.JSON(w, status, map[string]any{"data": n})
		return
	}
	session.FromContext(r.Context()).SetFlash("success", map[string]string{"create": "Internal vendor note added. It is visible to staff only.", "correct": "Correction saved. The original note and receipt are preserved.", "archive": "Note archived from the staff list. Its original evidence is retained.", "restore": "Note restored to the staff list."}[action])
	c.Redirect(w, r, fmt.Sprintf("/campaigns/%d/vendor-notes/%d", pathID(r), n.ID), http.StatusSeeOther)
}
func (c *VendorNoteController) Source(w http.ResponseWriter, r *http.Request) {
	a, ok := c.actor(w, r)
	if !ok {
		return
	}
	d, e := c.notes.Detail(r.Context(), a, pathID(r), 0, noteID(r), 1)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	c.JSON(w, 200, map[string]any{"data": d.Detail.Source, "submission_id": d.Detail.SubmissionID})
}
