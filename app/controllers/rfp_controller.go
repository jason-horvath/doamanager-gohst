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

type RFPController struct {
	*AppController
	accounts *services.AccountService
	rfps     *services.RFPService
	portal   bool
}

func NewRFPController(a *services.AccountService, s *services.RFPService, portal bool) *RFPController {
	c := &RFPController{NewAppController(), a, s, portal}
	if portal {
		c.View.SetLayout("layouts/portal")
	} else {
		c.SetWorkspaceLayout()
	}
	return c
}
func (c *RFPController) RegisterRoutes() http.Handler {
	mux := http.NewServeMux()
	limit := ratelimit.NewAPIDefaultLimiter(ratelimit.NewStore())
	for _, prefix := range []string{"", "/api/v1"} {
		if c.portal {
			base := prefix + "/portal/companies/{companyID}/rfps"
			mux.HandleFunc("GET "+base, c.List)
			mux.HandleFunc("GET "+base+"/{requestID}", c.Response)
			mux.Handle("POST "+base+"/{requestID}/draft", limit.Middleware(http.HandlerFunc(c.Save)))
			mux.Handle("POST "+base+"/{requestID}/submit", limit.Middleware(http.HandlerFunc(c.Submit)))
		} else {
			base := prefix + "/campaigns/{id}/rfp"
			mux.HandleFunc("GET "+base, c.Staff)
			mux.Handle("POST "+base+"/deadlines", limit.Middleware(http.HandlerFunc(c.Deadlines)))
			mux.Handle("POST "+base+"/publish", limit.Middleware(http.HandlerFunc(c.PublishBatch)))
			mux.HandleFunc("GET "+base+"/vendors/{companyID}", c.Staff)
			mux.Handle("POST "+base+"/vendors/{companyID}", limit.Middleware(http.HandlerFunc(c.Create)))
			mux.HandleFunc("GET "+base+"/vendors/{companyID}/response", c.Review)
			mux.Handle("POST "+base+"/vendors/{companyID}/response", limit.Middleware(http.HandlerFunc(c.Transition)))
		}
	}
	return middleware.Chain(mux, session.SM.SessionMiddleware, middleware.MaxBodySize(2*1024*1024), middleware.CSRF, middleware.NoCacheHeaders)
}
func (c *RFPController) actor(w http.ResponseWriter, r *http.Request) (models.StaffProfile, bool) {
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
func rfpID(r *http.Request) int64 {
	id, _ := strconv.ParseInt(r.PathValue("requestID"), 10, 64)
	return id
}
func rfpQuery(r *http.Request) (string, int, error) {
	p := 1
	if raw := r.URL.Query().Get("page"); raw != "" {
		n, e := strconv.Atoi(raw)
		if e != nil {
			return "", 0, services.ErrInvalidFilter
		}
		p = n
	}
	return r.URL.Query().Get("q"), p, nil
}
func (c *RFPController) Staff(w http.ResponseWriter, r *http.Request) {
	a, ok := c.actor(w, r)
	if !ok {
		return
	}
	q, p, e := rfpQuery(r)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	v, e := c.rfps.Staff(r.Context(), a, pathID(r), companyPathID(r), q, p)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	if isAPI(r) {
		c.JSON(w, 200, map[string]any{"data": v})
		return
	}
	c.Render(w, r, pages.RFPStaffPage(v, ""))
}
func (c *RFPController) Create(w http.ResponseWriter, r *http.Request) {
	a, ok := c.actor(w, r)
	if !ok {
		return
	}
	var change models.RFPCreate
	if isAPI(r) {
		if decodeChanges(r, &change) != nil {
			c.failure(w, r, services.ErrInvalidFilter)
			return
		}
	} else {
		if r.ParseForm() != nil {
			c.failure(w, r, services.ErrInvalidFilter)
			return
		}
		change.Revision = parseVendorRevision(r.PostForm.Get("revision"))
		change.Message = r.PostForm.Get("message")
		change.Subject = r.PostForm.Get("subject")
		for _, raw := range r.PostForm["contact_id"] {
			id, e := strconv.ParseInt(raw, 10, 64)
			if e != nil {
				c.failure(w, r, services.ErrInvalidFilter)
				return
			}
			change.ContactIDs = append(change.ContactIDs, id)
		}
	}
	q, e := c.rfps.Create(r.Context(), a, pathID(r), companyPathID(r), change)
	if e != nil {
		var validation *services.ValidationError
		if !isAPI(r) && errors.As(e, &validation) {
			if p, readErr := c.rfps.Staff(r.Context(), a, pathID(r), companyPathID(r), "", 1); readErr == nil {
				for i := range p.Recipients {
					p.Recipients[i].Selected = false
					for _, id := range change.ContactIDs {
						if p.Recipients[i].ID == id {
							p.Recipients[i].Selected = true
						}
					}
				}
				if p.Request == nil {
					p.Request = &models.RFPRequest{}
				}
				p.Request.Revision = change.Revision
				p.Request.Message = change.Message
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
				w.WriteHeader(422)
				c.Render(w, r, pages.RFPStaffPage(p, validation.Fields["_form"]))
				return
			}
		}
		c.problem(w, r, e)
		return
	}
	if isAPI(r) {
		c.JSON(w, 201, map[string]any{"data": q, "delivery": "held"})
		return
	}
	session.FromContext(r.Context()).SetFlash("success", "RFP published to the vendor portal. Email delivery is held; no email has been sent.")
	c.Redirect(w, r, fmt.Sprintf("/campaigns/%d/rfp/vendors/%d", q.CampaignID, q.CompanyID), 303)
}
func (c *RFPController) List(w http.ResponseWriter, r *http.Request) {
	a, ok := c.actor(w, r)
	if !ok {
		return
	}
	_, p, e := rfpQuery(r)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	list, e := c.rfps.List(r.Context(), a, companyPathID(r), p)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	if isAPI(r) {
		c.JSON(w, 200, map[string]any{"data": list})
		return
	}
	c.Render(w, r, pages.PortalRFPListPage(companyPathID(r), list, p))
}
func (c *RFPController) Response(w http.ResponseWriter, r *http.Request) {
	a, ok := c.actor(w, r)
	if !ok {
		return
	}
	q, p, e := rfpQuery(r)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	v, e := c.rfps.Workspace(r.Context(), a, companyPathID(r), rfpID(r), q, p)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	if isAPI(r) {
		c.JSON(w, 200, map[string]any{"data": v})
		return
	}
	c.Render(w, r, pages.RFPResponsePage(v, false, ""))
}
func (c *RFPController) Review(w http.ResponseWriter, r *http.Request) {
	a, ok := c.actor(w, r)
	if !ok {
		return
	}
	v, e := c.rfps.Staff(r.Context(), a, pathID(r), companyPathID(r), "", 1)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	if v.Request == nil {
		c.failure(w, r, services.ErrNotFound)
		return
	}
	q, p, e := rfpQuery(r)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	work, e := c.rfps.Workspace(r.Context(), a, v.CompanyID, v.Request.ID, q, p)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	if isAPI(r) {
		c.JSON(w, 200, map[string]any{"data": work})
		return
	}
	c.Render(w, r, pages.RFPResponsePage(work, true, ""))
}
func parseRFPForm(r *http.Request) (models.RFPEdit, error) {
	var c models.RFPEdit
	if r.ParseForm() != nil {
		return c, services.ErrInvalidFilter
	}
	c.Revision = parseVendorRevision(r.PostForm.Get("revision"))
	c.Note = r.PostForm.Get("note")
	for _, raw := range r.PostForm["unit_id"] {
		id, e := strconv.ParseInt(raw, 10, 64)
		if e != nil {
			return c, services.ErrInvalidFilter
		}
		field := func(key string) string { return r.PostForm.Get(fmt.Sprintf("unit_%d_%s", id, key)) }
		n := func(key string) (int, error) {
			v := field(key)
			if v == "" {
				return 0, nil
			}
			return strconv.Atoi(v)
		}
		available, e := n("available")
		if e != nil {
			return c, services.ErrInvalidFilter
		}
		rate, e := n("rate_type")
		if e != nil {
			return c, services.ErrInvalidFilter
		}
		spots, e := n("spots")
		if e != nil {
			return c, services.ErrInvalidFilter
		}
		c.Lines = append(c.Lines, models.RFPLine{UnitID: id, Available: available, RateType: rate, Rate: field("rate"), Production: field("production"), Installation: field("installation"), MarketRate: field("market_rate"), Discount: field("discount"), Spots: spots, FirstInstall: field("first_install") == "1", ForcedProduction: field("forced_production") == "1", Start: field("start"), End: field("end"), Notes: field("notes")})
	}
	return c, nil
}
func (c *RFPController) Save(w http.ResponseWriter, r *http.Request) {
	a, ok := c.actor(w, r)
	if !ok {
		return
	}
	var change models.RFPEdit
	var e error
	if isAPI(r) {
		e = decodeChanges(r, &change)
	} else {
		change, e = parseRFPForm(r)
	}
	if e != nil {
		c.failure(w, r, services.ErrInvalidFilter)
		return
	}
	q, e := c.rfps.Save(r.Context(), a, companyPathID(r), rfpID(r), change)
	if e != nil {
		var validation *services.ValidationError
		if !isAPI(r) && errors.As(e, &validation) {
			work, readErr := c.rfps.Workspace(r.Context(), a, companyPathID(r), rfpID(r), "", 1)
			if readErr == nil {
				for i := range work.Units {
					for _, l := range change.Lines {
						if l.UnitID == work.Units[i].ID {
							work.Units[i].Line = l
						}
					}
				}
				work.Request.Note = change.Note
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
				w.WriteHeader(422)
				c.Render(w, r, pages.RFPResponsePage(work, false, validation.Fields["_form"]))
				return
			}
		}
		c.problem(w, r, e)
		return
	}
	if isAPI(r) {
		c.JSON(w, 200, map[string]any{"data": q})
		return
	}
	session.FromContext(r.Context()).SetFlash("success", "Draft saved. Review it before submitting.")
	c.Redirect(w, r, fmt.Sprintf("/portal/companies/%d/rfps/%d", q.CompanyID, q.ID), 303)
}
func (c *RFPController) Submit(w http.ResponseWriter, r *http.Request) {
	a, ok := c.actor(w, r)
	if !ok {
		return
	}
	var change models.RFPSubmit
	if isAPI(r) {
		if decodeChanges(r, &change) != nil {
			c.failure(w, r, services.ErrInvalidFilter)
			return
		}
	} else {
		if r.ParseForm() != nil {
			c.failure(w, r, services.ErrInvalidFilter)
			return
		}
		change.Revision = parseVendorRevision(r.PostForm.Get("revision"))
		change.Decline = r.PostForm.Get("decline") == "1"
		change.Reason = r.PostForm.Get("reason")
		change.Confirmed = r.PostForm.Get("confirmed") == "1"
	}
	q, e := c.rfps.Submit(r.Context(), a, companyPathID(r), rfpID(r), change)
	if e != nil {
		c.problem(w, r, e)
		return
	}
	if isAPI(r) {
		c.JSON(w, 200, map[string]any{"data": q})
		return
	}
	session.FromContext(r.Context()).SetFlash("success", "Your response was submitted and is now locked.")
	c.Redirect(w, r, fmt.Sprintf("/portal/companies/%d/rfps/%d", q.CompanyID, q.ID), 303)
}
func (c *RFPController) Transition(w http.ResponseWriter, r *http.Request) {
	a, ok := c.actor(w, r)
	if !ok {
		return
	}
	var change models.RFPTransition
	if isAPI(r) {
		if decodeChanges(r, &change) != nil {
			c.failure(w, r, services.ErrInvalidFilter)
			return
		}
	} else {
		if r.ParseForm() != nil {
			c.failure(w, r, services.ErrInvalidFilter)
			return
		}
		change.Revision = parseVendorRevision(r.PostForm.Get("revision"))
		change.Action = r.PostForm.Get("action")
		change.Reason = r.PostForm.Get("reason")
	}
	v, e := c.rfps.Staff(r.Context(), a, pathID(r), companyPathID(r), "", 1)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	if v.Request == nil {
		c.failure(w, r, services.ErrNotFound)
		return
	}
	q, e := c.rfps.Transition(r.Context(), a, companyPathID(r), v.Request.ID, change)
	if e != nil {
		c.problem(w, r, e)
		return
	}
	if isAPI(r) {
		c.JSON(w, 200, map[string]any{"data": q})
		return
	}
	session.FromContext(r.Context()).SetFlash("success", "RFP request updated. Previous submissions remain in history.")
	c.Redirect(w, r, fmt.Sprintf("/campaigns/%d/rfp/vendors/%d/response", q.CampaignID, q.CompanyID), 303)
}
func (c *RFPController) problem(w http.ResponseWriter, r *http.Request, e error) {
	var validation *services.ValidationError
	if errors.As(e, &validation) {
		if isAPI(r) {
			c.JSON(w, 422, map[string]any{"errors": validation.Fields})
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(422)
		back := fmt.Sprintf("/campaigns/%d/rfp", pathID(r))
		if c.portal {
			back = fmt.Sprintf("/portal/companies/%d/rfps/%d", companyPathID(r), rfpID(r))
		}
		c.Render(w, r, pages.VendorErrorPage(validation.Fields["_form"], back))
		return
	}
	c.failure(w, r, e)
}

func (c *RFPController) Deadlines(w http.ResponseWriter, r *http.Request) {
	a, ok := c.actor(w, r)
	if !ok {
		return
	}
	var change models.RFPDeadlines
	if isAPI(r) {
		if decodeChanges(r, &change) != nil {
			c.failure(w, r, services.ErrInvalidFilter)
			return
		}
	} else {
		if r.ParseForm() != nil {
			c.failure(w, r, services.ErrInvalidFilter)
			return
		}
		change.Revision = parseVendorRevision(r.PostForm.Get("revision"))
		change.VendorDue = r.PostForm.Get("vendor_due")
		change.ClientDue = r.PostForm.Get("client_due")
	}
	if err := c.rfps.Deadlines(r.Context(), a, pathID(r), change); err != nil {
		c.problem(w, r, err)
		return
	}
	if isAPI(r) {
		c.JSON(w, 200, map[string]bool{"saved": true})
		return
	}
	session.FromContext(r.Context()).SetFlash("success", "RFP deadlines updated. Original source dates remain in history.")
	c.Redirect(w, r, fmt.Sprintf("/campaigns/%d/rfp", pathID(r)), 303)
}

func (c *RFPController) PublishBatch(w http.ResponseWriter, r *http.Request) {
	a, ok := c.actor(w, r)
	if !ok {
		return
	}
	var change models.RFPPublishBatch
	if isAPI(r) {
		if decodeChanges(r, &change) != nil {
			c.failure(w, r, services.ErrInvalidFilter)
			return
		}
	} else {
		if r.ParseForm() != nil {
			c.failure(w, r, services.ErrInvalidFilter)
			return
		}
		change.Message = r.PostForm.Get("message")
		change.Subject = r.PostForm.Get("subject")
		for _, raw := range r.PostForm["company_id"] {
			id, e := strconv.ParseInt(raw, 10, 64)
			if e != nil {
				c.failure(w, r, services.ErrInvalidFilter)
				return
			}
			rev, e := strconv.ParseInt(r.PostForm.Get(fmt.Sprintf("company_%d_revision", id)), 10, 64)
			if e != nil {
				c.failure(w, r, services.ErrInvalidFilter)
				return
			}
			change.Vendors = append(change.Vendors, models.RFPBatchTarget{CompanyID: id, Revision: rev})
		}
	}
	list, e := c.rfps.PublishBatch(r.Context(), a, pathID(r), change)
	if e != nil {
		c.problem(w, r, e)
		return
	}
	if isAPI(r) {
		c.JSON(w, 201, map[string]any{"data": list, "delivery": "held"})
		return
	}
	session.FromContext(r.Context()).SetFlash("success", fmt.Sprintf("Published %d vendor RFP requests. Email notices are held; no email has been sent.", len(list)))
	c.Redirect(w, r, fmt.Sprintf("/campaigns/%d/rfp", pathID(r)), 303)
}
