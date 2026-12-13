package controllers

import (
	"errors"
	"fmt"
	"gohst/app/models"
	"gohst/app/services"
	"gohst/internal/auth"
	"gohst/internal/middleware"
	"gohst/internal/ratelimit"
	"gohst/internal/session"
	"gohst/views/pages"
	"net/http"
	"strconv"
	"strings"
)

type PortalController struct {
	*AppController
	accounts *services.AccountService
	vendors  *services.VendorService
}

func NewPortalController(a *services.AccountService, v *services.VendorService) *PortalController {
	c := &PortalController{NewAppController(), a, v}
	c.View.SetLayout("layouts/portal")
	return c
}
func (c *PortalController) RegisterRoutes() http.Handler {
	mux := http.NewServeMux()
	limiter := ratelimit.NewAuthSensitiveLimiter(ratelimit.NewStore(), "email")
	for _, prefix := range []string{"", "/api/v1"} {
		mux.HandleFunc("GET "+prefix+"/portal/companies", c.Companies)
		mux.HandleFunc("GET "+prefix+"/portal/companies/{companyID}", c.Company)
		mux.HandleFunc("GET "+prefix+"/portal/account", c.Account)
		method := "POST"
		if prefix != "" {
			method = "PATCH"
		}
		mux.Handle(method+" "+prefix+"/portal/account", limiter.Middleware(http.HandlerFunc(c.UpdateAccount)))
		mux.Handle("POST "+prefix+"/portal/account/password", limiter.Middleware(http.HandlerFunc(c.Password)))
		mux.Handle("POST "+prefix+"/portal/invitations/accept", limiter.Middleware(http.HandlerFunc(c.Accept)))
	}
	mux.Handle("POST /portal/invitations/sign-out", limiter.Middleware(http.HandlerFunc(c.InvitationSignOut)))
	mux.HandleFunc("GET /portal", c.Companies)
	mux.HandleFunc("GET /portal/{$}", c.Companies)
	mux.Handle("GET /portal/invitations/accept", limiter.Middleware(http.HandlerFunc(c.Invitation)))
	return middleware.Chain(mux, session.SM.SessionMiddleware, middleware.MaxBodySize(64*1024), middleware.CSRF, middleware.NoCacheHeaders, invitationPrivacy)
}
func (c *PortalController) vendor(w http.ResponseWriter, r *http.Request) (models.StaffProfile, bool) {
	p, ok := c.signedIn(w, r, c.accounts, isAPI(r))
	if !ok {
		return p, false
	}
	if p.Role != "vendor" {
		c.vendorError(w, r, services.ErrForbidden)
		return p, false
	}
	return p, true
}
func (c *PortalController) Companies(w http.ResponseWriter, r *http.Request) {
	actor, ok := c.vendor(w, r)
	if !ok {
		return
	}
	p, err := c.vendors.Companies(r.Context(), actor)
	if err != nil {
		c.vendorError(w, r, err)
		return
	}
	if isAPI(r) {
		c.JSON(w, 200, map[string]any{"data": p})
		return
	}
	c.Render(w, r, pages.PortalCompaniesPage(p))
}
func (c *PortalController) Company(w http.ResponseWriter, r *http.Request) {
	actor, ok := c.vendor(w, r)
	if !ok {
		return
	}
	p, err := c.vendors.Home(r.Context(), actor, companyPathID(r))
	if err != nil {
		c.vendorError(w, r, err)
		return
	}
	if isAPI(r) {
		c.JSON(w, 200, map[string]any{"data": p})
		return
	}
	c.Render(w, r, pages.PortalCompanyPage(p))
}
func (c *PortalController) Account(w http.ResponseWriter, r *http.Request) {
	actor, ok := c.vendor(w, r)
	if !ok {
		return
	}
	p, err := c.vendors.Profile(r.Context(), actor)
	if err != nil {
		c.vendorError(w, r, err)
		return
	}
	if isAPI(r) {
		c.JSON(w, 200, map[string]any{"data": p})
		return
	}
	c.Render(w, r, pages.PortalAccountPage(p, ""))
}
func (c *PortalController) Invitation(w http.ResponseWriter, r *http.Request) {
	sess := session.FromContext(r.Context())
	token := r.URL.Query().Get("token")
	if token != "" {
		inv, err := c.vendors.Inspect(r.Context(), token)
		if err != nil {
			c.vendorError(w, r, err)
			return
		}
		sess.Set(fmt.Sprintf("vendor_invitation:%d", inv.ID), token)
		c.Redirect(w, r, fmt.Sprintf("/portal/invitations/accept?invitation=%d", inv.ID), 303)
		return
	}
	invitationID := parseVendorRevision(r.URL.Query().Get("invitation"))
	staged, _ := sess.Get(fmt.Sprintf("vendor_invitation:%d", invitationID))
	token, _ = staged.(string)
	p, err := c.vendors.Inspect(r.Context(), token)
	if err != nil {
		c.vendorError(w, r, err)
		return
	}
	actor := models.StaffProfile{}
	if identity, ok := auth.GetAuthData(sess).(*services.AuthData); ok && identity != nil {
		actor, err = c.accounts.SessionProfile(r.Context(), identity.UserID, identity.AuthVersion)
		if err != nil {
			if !errors.Is(err, services.ErrAccountInactive) {
				c.vendorError(w, r, err)
				return
			}
			auth.Logout(sess)
			sess.Set(fmt.Sprintf("vendor_invitation:%d", p.ID), token)
		}
	}
	signedIn := actor.ID > 0 && actor.Role == "vendor" && strings.EqualFold(strings.TrimSpace(actor.Email), p.Email)
	c.Render(w, r, pages.PortalInvitationPage(p, signedIn, actor.ID > 0, ""))
}
func (c *PortalController) Accept(w http.ResponseWriter, r *http.Request) {
	var change models.VendorAcceptChanges
	sess := session.FromContext(r.Context())
	if isAPI(r) {
		if decodeChanges(r, &change) != nil {
			c.vendorError(w, r, services.ErrInvalidFilter)
			return
		}
	} else {
		if r.ParseForm() != nil {
			c.vendorError(w, r, services.ErrInvalidFilter)
			return
		}
		change.Token = r.PostForm.Get("invitation_token")
		change.FirstName = r.PostForm.Get("first_name")
		change.LastName = r.PostForm.Get("last_name")
		change.Password = r.PostForm.Get("password")
		change.PasswordConfirmation = r.PostForm.Get("password_confirmation")
	}
	actor := models.StaffProfile{}
	if identity, ok := auth.GetAuthData(sess).(*services.AuthData); ok && identity != nil {
		var err error
		actor, err = c.accounts.SessionProfile(r.Context(), identity.UserID, identity.AuthVersion)
		if err != nil {
			c.vendorError(w, r, err)
			return
		}
	}
	p, err := c.vendors.Accept(r.Context(), actor, change)
	if err != nil {
		var validation *services.ValidationError
		if !isAPI(r) && errors.As(err, &validation) {
			if inv, readErr := c.vendors.Inspect(r.Context(), change.Token); readErr == nil {
				inv.FirstName = change.FirstName
				inv.LastName = change.LastName
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
				w.WriteHeader(422)
				c.Render(w, r, pages.PortalInvitationPage(inv, false, false, validation.Fields["_form"]))
				return
			}
		}
		c.vendorError(w, r, err)
		return
	}
	sess.Remove(fmt.Sprintf("vendor_invitation:%d", parseVendorRevision(r.PostForm.Get("invitation_id"))))
	setAccountSession(r, p)
	if isAPI(r) {
		c.JSON(w, 200, map[string]any{"data": p})
		return
	}
	sess.SetFlash("success", "Your company access is ready.")
	c.Redirect(w, r, "/portal/companies", 303)
}
func (c *PortalController) UpdateAccount(w http.ResponseWriter, r *http.Request) {
	actor, ok := c.vendor(w, r)
	if !ok {
		return
	}
	var change models.VendorProfileChanges
	if isAPI(r) {
		if decodeChanges(r, &change) != nil {
			c.vendorError(w, r, services.ErrInvalidFilter)
			return
		}
	} else {
		if r.ParseForm() != nil {
			c.vendorError(w, r, services.ErrInvalidFilter)
			return
		}
		change.Revision = parseVendorRevision(r.PostForm.Get("revision"))
		change.FirstName = r.PostForm.Get("first_name")
		change.LastName = r.PostForm.Get("last_name")
	}
	p, err := c.vendors.UpdateProfile(r.Context(), actor, change)
	if err != nil {
		var validation *services.ValidationError
		if !isAPI(r) && (errors.As(err, &validation) || errors.Is(err, services.ErrConflict)) {
			if current, readErr := c.vendors.Profile(r.Context(), actor); readErr == nil {
				current.Revision = change.Revision
				current.Account.FirstName = change.FirstName
				current.Account.LastName = change.LastName
				status, message := 422, "Enter valid first and last names."
				if errors.Is(err, services.ErrConflict) {
					status, message = 409, "Your account changed. Reload the current account before saving again."
				}
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
				w.WriteHeader(status)
				c.Render(w, r, pages.PortalAccountPage(current, message))
				return
			}
		}
		c.vendorError(w, r, err)
		return
	}
	setAccountSession(r, p.Account)
	if isAPI(r) {
		c.JSON(w, 200, map[string]any{"data": p})
		return
	}
	session.FromContext(r.Context()).SetFlash("success", "Your account name was updated.")
	c.Redirect(w, r, "/portal/account", 303)
}
func (c *PortalController) Password(w http.ResponseWriter, r *http.Request) {
	actor, ok := c.vendor(w, r)
	if !ok {
		return
	}
	var change models.VendorPasswordChanges
	if isAPI(r) {
		if decodeChanges(r, &change) != nil {
			c.vendorError(w, r, services.ErrInvalidFilter)
			return
		}
	} else {
		if r.ParseForm() != nil {
			c.vendorError(w, r, services.ErrInvalidFilter)
			return
		}
		change.CurrentPassword = r.PostForm.Get("current_password")
		change.Password = r.PostForm.Get("password")
		change.PasswordConfirmation = r.PostForm.Get("password_confirmation")
	}
	p, err := c.vendors.ChangePassword(r.Context(), actor, change)
	if err != nil {
		c.vendorError(w, r, err)
		return
	}
	setAccountSession(r, p)
	if isAPI(r) {
		c.JSON(w, 200, map[string]any{"data": p})
		return
	}
	session.FromContext(r.Context()).SetFlash("success", "Your password was changed. Other signed-in sessions have been ended.")
	c.Redirect(w, r, "/portal/account", 303)
}
func parseVendorRevision(raw string) int64 {
	v, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || v < 0 {
		return 0
	}
	return v
}

// Switching identities retains only this public invitation proof, never account state.
func (c *PortalController) InvitationSignOut(w http.ResponseWriter, r *http.Request) {
	sess := session.FromContext(r.Context())
	if r.ParseForm() != nil {
		c.vendorError(w, r, services.ErrInvalidFilter)
		return
	}
	id := parseVendorRevision(r.PostForm.Get("invitation_id"))
	value, _ := sess.Get(fmt.Sprintf("vendor_invitation:%d", id))
	token, _ := value.(string)
	inv, err := c.vendors.Inspect(r.Context(), token)
	if err != nil || inv.ID != id {
		c.vendorError(w, r, services.ErrInvitationUnavailable)
		return
	}
	auth.Logout(sess)
	sess.Set(fmt.Sprintf("vendor_invitation:%d", id), token)
	c.Redirect(w, r, fmt.Sprintf("/auth/login?next=%%2Fportal%%2Finvitations%%2Faccept%%3Finvitation%%3D%d", id), 303)
}
