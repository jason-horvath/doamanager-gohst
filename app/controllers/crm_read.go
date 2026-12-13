package controllers

import (
	"gohst/app/models"
	"gohst/app/services"
	"gohst/views/components"
	"gohst/views/pages"
	"net/http"
)

func (c *CRMController) Companies(w http.ResponseWriter, r *http.Request) {
	actor, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	f, err := directoryFilter(r)
	if err != nil {
		c.failure(w, r, err)
		return
	}
	scope := models.CompanyDirectoryForPath(r.URL.Path)
	if scope.TypeID > 0 {
		f.TypeID = scope.TypeID
	}
	result, err := c.directory.Companies(r.Context(), actor, f)
	if err != nil {
		c.failure(w, r, err)
		return
	}
	if isAPI(r) {
		c.JSON(w, 200, map[string]any{"data": result})
		return
	}
	c.Render(w, r, pages.ScopedCompaniesPage(result, scope))
}

func (c *CRMController) QuickEditContact(w http.ResponseWriter, r *http.Request) {
	actor, ok := c.staff(w, r, c.accounts, true)
	if !ok {
		return
	}
	contact, err := c.directory.Contact(r.Context(), actor, pathID(r))
	if err != nil {
		c.failure(w, r, err)
		return
	}
	if contact.IsDeleted {
		c.failure(w, r, services.ErrDeleted)
		return
	}
	c.RenderPartial(w, r, components.ContactQuickEdit(contact))
}
func (c *CRMController) Company(w http.ResponseWriter, r *http.Request) {
	actor, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	item, err := c.directory.Company(r.Context(), actor, pathID(r))
	if err != nil {
		c.failure(w, r, err)
		return
	}
	if isAPI(r) {
		c.JSON(w, 200, map[string]any{"data": item})
		return
	}
	contacts, err := c.directory.Contacts(r.Context(), actor, models.DirectoryFilter{CompanyID: item.ID, Status: "all", RecordState: "all"})
	if err != nil {
		c.failure(w, r, err)
		return
	}
	c.Render(w, r, pages.CompanyPage(item, contacts))
}
func (c *CRMController) Contacts(w http.ResponseWriter, r *http.Request) {
	actor, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	f, err := directoryFilter(r)
	if err != nil {
		c.failure(w, r, err)
		return
	}
	result, err := c.directory.Contacts(r.Context(), actor, f)
	if err != nil {
		c.failure(w, r, err)
		return
	}
	if isAPI(r) {
		c.JSON(w, 200, map[string]any{"data": result})
		return
	}
	c.Render(w, r, pages.ContactsPage(result))
}
func (c *CRMController) Contact(w http.ResponseWriter, r *http.Request) {
	actor, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	item, err := c.directory.Contact(r.Context(), actor, pathID(r))
	if err != nil {
		c.failure(w, r, err)
		return
	}
	if isAPI(r) {
		c.JSON(w, 200, map[string]any{"data": item})
		return
	}
	c.Render(w, r, pages.ContactPage(item))
}
