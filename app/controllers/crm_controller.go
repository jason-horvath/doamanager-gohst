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
	"io"
	"net/http"
	"strconv"
)

type CRMController struct {
	*AppController
	accounts  *services.AccountService
	directory *services.DirectoryService
	crm       *services.CRMService
}

func NewCRMController(accounts *services.AccountService, directory *services.DirectoryService, crm *services.CRMService) *CRMController {
	c := &CRMController{AppController: NewAppController(), accounts: accounts, directory: directory, crm: crm}
	c.SetWorkspaceLayout()
	return c
}
func (c *CRMController) RegisterRoutes() http.Handler {
	mux := http.NewServeMux()
	for _, prefix := range []string{"", "/api/v1"} {
		mux.HandleFunc("GET "+prefix+"/companies", c.Companies)
		for _, scope := range models.CompanyDirectories() {
			if scope.TypeID > 0 {
				mux.HandleFunc("GET "+prefix+scope.Path, c.Companies)
			}
		}
		mux.HandleFunc("GET "+prefix+"/companies/{id}", c.Company)
		mux.HandleFunc("GET "+prefix+"/contacts", c.Contacts)
		mux.HandleFunc("GET "+prefix+"/contacts/{id}", c.Contact)
		for _, resource := range []string{"companies", "contacts"} {
			kind := "company"
			if resource == "contacts" {
				kind = "contact"
			}
			mux.HandleFunc("GET "+prefix+"/"+resource+"/{id}/history", func(w http.ResponseWriter, r *http.Request) { c.History(w, r, kind) })
			if prefix == "" {
				mux.HandleFunc("GET /"+resource+"/{id}/edit", func(w http.ResponseWriter, r *http.Request) { c.Edit(w, r, kind, nil, nil, 0) })
				mux.HandleFunc("POST /"+resource+"/{id}/edit", func(w http.ResponseWriter, r *http.Request) { c.Update(w, r, kind) })
			} else {
				mux.HandleFunc("PATCH "+prefix+"/"+resource+"/{id}", func(w http.ResponseWriter, r *http.Request) { c.Update(w, r, kind) })
			}
			for _, action := range []string{"delete", "restore"} {
				mux.HandleFunc("POST "+prefix+"/"+resource+"/{id}/"+action, func(w http.ResponseWriter, r *http.Request) { c.Lifecycle(w, r, kind, action == "delete") })
			}
		}
	}
	mux.HandleFunc("GET /contacts/{id}/quick-edit", c.QuickEditContact)
	return middleware.Chain(mux, session.SM.SessionMiddleware, middleware.MaxBodySize(256*1024), middleware.CSRF, middleware.NoCacheHeaders)
}
func decodeChanges(r *http.Request, value any) error {
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(value); err != nil {
		return err
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return errors.New("one JSON object is required")
	}
	return nil
}
func resourcePath(kind string, id int64) string {
	base := "companies"
	if kind == "contact" {
		base = "contacts"
	}
	return fmt.Sprintf("/%s/%d", base, id)
}
func (c *CRMController) Edit(w http.ResponseWriter, r *http.Request, kind string, values map[string]string, fieldErrors map[string]string, expected int64) {
	actor, ok := c.staff(w, r, c.accounts, false)
	if !ok {
		return
	}
	c.renderEdit(w, r, kind, values, fieldErrors, expected, actor, 0)
}
func (c *CRMController) renderEdit(w http.ResponseWriter, r *http.Request, kind string, values map[string]string, fieldErrors map[string]string, expected int64, actor models.StaffProfile, status int) {
	id := pathID(r)
	states, err := c.crm.States(r.Context(), actor)
	if err != nil {
		c.failure(w, r, err)
		return
	}
	data := pages.CRMEditData{Kind: kind, States: states, Values: values, Errors: fieldErrors, ExpectedRevision: expected}
	if kind == "company" {
		item, err := c.directory.Company(r.Context(), actor, id)
		if err != nil {
			c.failure(w, r, err)
			return
		}
		if item.IsDeleted {
			c.failure(w, r, services.ErrDeleted)
			return
		}
		data.Company = item
	} else {
		item, err := c.directory.Contact(r.Context(), actor, id)
		if err != nil {
			c.failure(w, r, err)
			return
		}
		if item.IsDeleted {
			c.failure(w, r, services.ErrDeleted)
			return
		}
		data.Contact = item
	}
	if status > 0 {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(status)
	}
	c.Render(w, r, pages.CRMEditPage(data))
}
func (c *CRMController) Update(w http.ResponseWriter, r *http.Request, kind string) {
	actor, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	id := pathID(r)
	values := map[string]string{}
	revision := int64(0)
	var result any
	var err error
	if isAPI(r) {
		if kind == "company" {
			var change models.CompanyChanges
			if decodeChanges(r, &change) != nil {
				c.JSON(w, 400, map[string]string{"error": "Invalid company changes; send supported fields and revision."})
				return
			}
			revision = change.Revision
			result, err = c.crm.UpdateCompany(r.Context(), actor, id, change)
		} else {
			var change models.ContactChanges
			if decodeChanges(r, &change) != nil {
				c.JSON(w, 400, map[string]string{"error": "Invalid contact changes; send supported fields and revision."})
				return
			}
			revision = change.Revision
			result, err = c.crm.UpdateContact(r.Context(), actor, id, change)
		}
	} else {
		if r.ParseForm() != nil {
			c.failure(w, r, services.ErrInvalidFilter)
			return
		}
		for key := range r.PostForm {
			values[key] = r.PostForm.Get(key)
		}
		revision, _ = strconv.ParseInt(values["revision"], 10, 64)
		state, parseErr := strconv.ParseInt(values["state_id"], 10, 64)
		if parseErr != nil {
			state = -1
		}
		for _, key := range []string{"availability", "production", "contracts", "billing", "pop", "programmatic"} {
			if !r.PostForm.Has(key) {
				values[key] = "0"
			}
		}
		billingState, billingErr := strconv.ParseInt(values["billing_state_id"], 10, 64)
		if billingErr != nil {
			billingState = -1
		}
		flag := func(key string) *bool { v := values[key] == "1"; return &v }
		get := func(key string) *string {
			if !r.PostForm.Has(key) {
				return nil
			}
			v := values[key]
			return &v
		}
		if kind == "company" {
			result, err = c.crm.UpdateCompany(r.Context(), actor, id, models.CompanyChanges{BillingAddress: get("billing_address"), BillingCity: get("billing_city"), BillingStateID: &billingState, BillingPostalCode: get("billing_postal_code"), BillingEmail: get("billing_email"), BillingPhone: get("billing_phone"), Revision: revision, Name: get("name"), Email: get("email"), Phone: get("phone"), Address: get("address"), Address2: get("address2"), City: get("city"), StateID: &state, PostalCode: get("postal_code"), InternalNote: get("internal_note")})
		} else {
			result, err = c.crm.UpdateContact(r.Context(), actor, id, models.ContactChanges{ResponsibilityText: get("responsibility_text"), Availability: flag("availability"), Production: flag("production"), Contracts: flag("contracts"), Billing: flag("billing"), POP: flag("pop"), Programmatic: flag("programmatic"), Revision: revision, FirstName: get("first_name"), LastName: get("last_name"), Title: get("title"), Email: get("email"), OfficePhone: get("office_phone"), MobilePhone: get("mobile_phone"), HomePhone: get("home_phone"), FaxPhone: get("fax_phone"), Address: get("address"), Address2: get("address2"), City: get("city"), StateID: &state, PostalCode: get("postal_code"), InternalNote: get("internal_note")})
		}
	}
	if err != nil {
		var invalid *services.ValidationError
		if errors.As(err, &invalid) {
			if isAPI(r) {
				c.JSON(w, 422, map[string]any{"error": invalid.Error(), "fields": invalid.Fields})
			} else {
				c.renderEdit(w, r, kind, values, invalid.Fields, revision, actor, 422)
			}
			return
		}
		if errors.Is(err, services.ErrConflict) && !isAPI(r) {
			c.renderEdit(w, r, kind, values, map[string]string{"_form": "This record changed. Reload the current version before saving again."}, revision, actor, 409)
			return
		}
		c.failure(w, r, err)
		return
	}
	if isAPI(r) {
		c.JSON(w, 200, map[string]any{"data": result})
		return
	}
	session.FromContext(r.Context()).SetFlash("success", "Profile saved.")
	c.Redirect(w, r, resourcePath(kind, id), http.StatusSeeOther)
}
func (c *CRMController) Lifecycle(w http.ResponseWriter, r *http.Request, kind string, deleted bool) {
	actor, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	id := pathID(r)
	var command struct {
		Revision int64 `json:"revision"`
	}
	if isAPI(r) {
		if decodeChanges(r, &command) != nil {
			c.JSON(w, 400, map[string]string{"error": "Send the current revision."})
			return
		}
	} else {
		if r.ParseForm() != nil {
			c.failure(w, r, services.ErrInvalidFilter)
			return
		}
		command.Revision, _ = strconv.ParseInt(r.PostForm.Get("revision"), 10, 64)
	}
	var result any
	var err error
	if kind == "company" {
		result, err = c.crm.SetCompanyDeleted(r.Context(), actor, id, command.Revision, deleted)
	} else {
		result, err = c.crm.SetContactDeleted(r.Context(), actor, id, command.Revision, deleted)
	}
	if err != nil {
		c.failure(w, r, err)
		return
	}
	if isAPI(r) {
		c.JSON(w, 200, map[string]any{"data": result})
		return
	}
	message := "Record restored."
	if deleted {
		message = "Record moved to deleted records. Business status and history were retained."
	}
	session.FromContext(r.Context()).SetFlash("success", message)
	c.Redirect(w, r, resourcePath(kind, id), http.StatusSeeOther)
}
func (c *CRMController) History(w http.ResponseWriter, r *http.Request, kind string) {
	actor, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	page := 1
	if raw := r.URL.Query().Get("page"); raw != "" {
		var err error
		page, err = strconv.Atoi(raw)
		if err != nil {
			c.failure(w, r, services.ErrInvalidFilter)
			return
		}
	}
	history, err := c.crm.History(r.Context(), actor, kind, pathID(r), page)
	if err != nil {
		c.failure(w, r, err)
		return
	}
	if isAPI(r) {
		c.JSON(w, 200, map[string]any{"data": history})
		return
	}
	c.Render(w, r, pages.CRMHistoryPage(kind, pathID(r), history))
}
