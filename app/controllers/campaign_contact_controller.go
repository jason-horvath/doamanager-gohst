package controllers

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"gohst/app/models"
	"gohst/app/services"
	"gohst/internal/middleware"
	"gohst/internal/session"
	"gohst/views/pages"
	"net/http"
	"strconv"
)

type CampaignContactController struct {
	*AppController
	accounts *services.AccountService
	contacts *services.CampaignContactService
}

func NewCampaignContactController(accounts *services.AccountService, contacts *services.CampaignContactService) *CampaignContactController {
	c := &CampaignContactController{AppController: NewAppController(), accounts: accounts, contacts: contacts}
	c.SetWorkspaceLayout()
	return c
}
func (c *CampaignContactController) RegisterRoutes() http.Handler {
	mux := http.NewServeMux()
	for _, prefix := range []string{"", "/api/v1"} {
		mux.HandleFunc("GET "+prefix+"/campaigns/{id}/contacts", c.Index)
		mux.HandleFunc("GET "+prefix+"/campaigns/{id}/contacts/history", c.History)
		mux.HandleFunc("POST "+prefix+"/campaigns/{id}/contacts/new", c.Create)
	}
	mux.HandleFunc("GET /campaigns/{id}/contacts/new", c.New)
	mux.HandleFunc("POST /campaigns/{id}/contacts", c.Update)
	mux.HandleFunc("PATCH /api/v1/campaigns/{id}/contacts", c.Update)
	return middleware.Chain(mux, session.SM.SessionMiddleware, middleware.MaxBodySize(2*1024*1024), middleware.CSRF, middleware.NoCacheHeaders)
}
func campaignContactFilter(r *http.Request) (models.CampaignContactFilter, error) {
	f := models.CampaignContactFilter{Query: r.URL.Query().Get("q"), Scope: r.URL.Query().Get("scope")}
	var err error
	f.Page, f.PageSize, err = campaignPageQuery(r)
	return f, err
}
func (c *CampaignContactController) Index(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	c.renderIndex(w, r, a, nil, "", 0)
}
func (c *CampaignContactController) renderIndex(w http.ResponseWriter, r *http.Request, a models.StaffProfile, pending []models.CampaignContactChange, problem string, status int) {
	f, err := campaignContactFilter(r)
	if err != nil {
		c.failure(w, r, err)
		return
	}
	out, err := c.contacts.List(r.Context(), a, pathID(r), f)
	if err != nil {
		c.failure(w, r, err)
		return
	}
	if isAPI(r) {
		c.JSON(w, 200, map[string]any{"data": out})
		return
	}
	if status > 0 {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(status)
	}
	c.Render(w, r, pages.CampaignContactsPage(out, pending, problem))
}
func contactFormRoles(r *http.Request, suffix string) models.CampaignContactRoles {
	return models.CampaignContactRoles{Availability: r.PostForm.Get("availability"+suffix) == "1", Production: r.PostForm.Get("production"+suffix) == "1", Contracts: r.PostForm.Get("contracts"+suffix) == "1", POP: r.PostForm.Get("pop"+suffix) == "1"}
}
func (c *CampaignContactController) Update(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	var changes models.CampaignContactChanges
	if isAPI(r) {
		if decodeChanges(r, &changes) != nil {
			c.JSON(w, 400, map[string]string{"error": "Send contact items with contact_id, revision and roles."})
			return
		}
	} else {
		if r.ParseForm() != nil {
			c.failure(w, r, services.ErrInvalidFilter)
			return
		}
		for _, raw := range r.PostForm["contact_id"] {
			id, err := strconv.ParseInt(raw, 10, 64)
			if err != nil {
				c.failure(w, r, services.ErrInvalidFilter)
				return
			}
			rev, err := strconv.ParseInt(r.PostForm.Get("revision_"+raw), 10, 64)
			if err != nil {
				c.failure(w, r, services.ErrInvalidFilter)
				return
			}
			changes.Items = append(changes.Items, models.CampaignContactChange{ContactID: id, Revision: rev, Roles: contactFormRoles(r, "_"+raw)})
		}
	}
	out, err := c.contacts.Update(r.Context(), a, pathID(r), changes)
	if err != nil {
		var invalid *services.ValidationError
		if errors.As(err, &invalid) {
			if isAPI(r) {
				c.JSON(w, 422, map[string]any{"error": invalid.Error(), "fields": invalid.Fields})
			} else {
				c.renderIndex(w, r, a, changes.Items, invalid.Fields["_form"], 422)
			}
			return
		}
		if errors.Is(err, services.ErrConflict) && !isAPI(r) {
			c.renderIndex(w, r, a, changes.Items, "Some selections changed while you were editing. Your choices are kept below. Reload current selections before saving again.", 409)
			return
		}
		c.failure(w, r, err)
		return
	}
	if isAPI(r) {
		c.JSON(w, 200, map[string]any{"data": out})
		return
	}
	session.FromContext(r.Context()).SetFlash("success", "Campaign contact selections saved.")
	c.Redirect(w, r, r.URL.RequestURI(), http.StatusSeeOther)
}
func (c *CampaignContactController) New(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, false)
	if !ok {
		return
	}
	change := models.CampaignContactCreate{Roles: models.CampaignContactRoles{Availability: true, Production: true, Contracts: true, POP: true}}
	if raw := r.URL.Query().Get("company_id"); raw != "" {
		var err error
		change.CompanyID, err = strconv.ParseInt(raw, 10, 64)
		if err != nil || change.CompanyID <= 0 {
			c.failure(w, r, services.ErrInvalidFilter)
			return
		}
	}
	var token [24]byte
	if _, err := rand.Read(token[:]); err != nil {
		c.failure(w, r, err)
		return
	}
	change.RequestKey = hex.EncodeToString(token[:])
	c.renderNew(w, r, a, change, nil, 0)
}
func (c *CampaignContactController) renderNew(w http.ResponseWriter, r *http.Request, a models.StaffProfile, change models.CampaignContactCreate, problems map[string]string, status int) {
	page, err := c.contacts.List(r.Context(), a, pathID(r), models.CampaignContactFilter{Scope: "assigned"})
	if err != nil {
		c.failure(w, r, err)
		return
	}
	if page.Campaign.RowStatus != 1 {
		c.failure(w, r, services.ErrDeleted)
		return
	}
	q := r.URL.Query().Get("q")
	vendors, err := c.contacts.Vendors(r.Context(), a, q, change.CompanyID)
	if err != nil {
		c.failure(w, r, err)
		return
	}
	if status > 0 {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(status)
	}
	c.Render(w, r, pages.CampaignContactNewPage(page.Campaign, change, vendors, q, problems))
}
func (c *CampaignContactController) Create(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	var change models.CampaignContactCreate
	if isAPI(r) {
		if decodeChanges(r, &change) != nil {
			c.JSON(w, 400, map[string]string{"error": "Send contact details, explicit vendor identity, roles and request_key."})
			return
		}
	} else {
		if r.ParseForm() != nil {
			c.failure(w, r, services.ErrInvalidFilter)
			return
		}
		raw := r.PostForm.Get("company_id")
		if raw != "" {
			var err error
			change.CompanyID, err = strconv.ParseInt(raw, 10, 64)
			if err != nil {
				c.failure(w, r, services.ErrInvalidFilter)
				return
			}
		}
		change.NewCompanyName = r.PostForm.Get("new_company_name")
		change.FirstName = r.PostForm.Get("first_name")
		change.LastName = r.PostForm.Get("last_name")
		change.Email = r.PostForm.Get("email")
		change.OfficePhone = r.PostForm.Get("office_phone")
		change.MobilePhone = r.PostForm.Get("mobile_phone")
		change.RequestKey = r.PostForm.Get("request_key")
		change.AllowDuplicate = r.PostForm.Get("allow_duplicate") == "1"
		change.Roles = contactFormRoles(r, "")
	}
	out, err := c.contacts.Create(r.Context(), a, pathID(r), change)
	if err != nil {
		var invalid *services.ValidationError
		if errors.As(err, &invalid) {
			if isAPI(r) {
				c.JSON(w, 422, map[string]any{"error": invalid.Error(), "fields": invalid.Fields})
			} else {
				c.renderNew(w, r, a, change, invalid.Fields, 422)
			}
			return
		}
		if errors.Is(err, services.ErrConflict) && !isAPI(r) {
			c.renderNew(w, r, a, change, map[string]string{"_form": "This add-contact request was already used. Your details are kept below; start a fresh form before adding another contact."}, 409)
			return
		}

		c.failure(w, r, err)
		return
	}
	if isAPI(r) {
		c.JSON(w, 201, map[string]any{"data": out})
		return
	}
	session.FromContext(r.Context()).SetFlash("success", "Contact added to this campaign.")
	c.Redirect(w, r, "/campaigns/"+strconv.FormatInt(pathID(r), 10)+"/contacts?scope=assigned", http.StatusSeeOther)
}
func (c *CampaignContactController) History(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	page, _, err := campaignPageQuery(r)
	if err != nil {
		c.failure(w, r, err)
		return
	}
	if page == 0 {
		page = 1
	}
	h, err := c.contacts.History(r.Context(), a, pathID(r), page)
	if err != nil {
		c.failure(w, r, err)
		return
	}
	if isAPI(r) {
		c.JSON(w, 200, map[string]any{"data": h})
		return
	}
	c.Render(w, r, pages.CampaignContactHistoryPage(h))
}
