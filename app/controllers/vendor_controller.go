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
	"strings"
)

type VendorAccessController struct {
	*AppController
	accounts  *services.AccountService
	vendors   *services.VendorService
	directory *services.DirectoryService
}

func NewVendorAccessController(a *services.AccountService, v *services.VendorService, d *services.DirectoryService) *VendorAccessController {
	c := &VendorAccessController{NewAppController(), a, v, d}
	c.SetWorkspaceLayout()
	return c
}
func (c *VendorAccessController) RegisterRoutes() http.Handler {
	mux := http.NewServeMux()
	limiter := ratelimit.NewAPIDefaultLimiter(ratelimit.NewStore())
	for _, prefix := range []string{"", "/api/v1"} {
		mux.HandleFunc("GET "+prefix+"/vendor-access", c.Index)
		mux.HandleFunc("GET "+prefix+"/vendor-access/companies/{companyID}", c.Index)
		mux.Handle("POST "+prefix+"/vendor-access/companies/{companyID}/invitations", limiter.Middleware(http.HandlerFunc(c.Issue)))
		mux.Handle("POST "+prefix+"/vendor-access/companies/{companyID}/memberships/{id}/revoke", limiter.Middleware(http.HandlerFunc(c.Revoke)))
	}
	return middleware.Chain(mux, session.SM.SessionMiddleware, middleware.MaxBodySize(64*1024), middleware.CSRF, middleware.NoCacheHeaders, invitationPrivacy)
}
func (c *VendorAccessController) Index(w http.ResponseWriter, r *http.Request) {
	actor, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	raw := r.PathValue("companyID")
	if raw == "" {
		raw = r.URL.Query().Get("company_id")
	}
	if raw != "" {
		id, err := strconv.ParseInt(raw, 10, 64)
		if err != nil {
			c.failure(w, r, services.ErrInvalidFilter)
			return
		}
		p, err := c.vendors.Access(r.Context(), actor, id)
		if err != nil {
			c.vendorError(w, r, err)
			return
		}
		if isAPI(r) {
			c.JSON(w, 200, map[string]any{"data": p})
			return
		}
		c.Render(w, r, pages.VendorAccessPage(p, nil))
		return
	}
	f := models.DirectoryFilter{TypeID: 3, Query: r.URL.Query().Get("q")}
	if raw := r.URL.Query().Get("page"); raw != "" {
		f.Page, _ = strconv.Atoi(raw)
	}
	p, err := c.directory.Companies(r.Context(), actor, f)
	if err != nil {
		c.failure(w, r, err)
		return
	}
	if isAPI(r) {
		c.JSON(w, 200, map[string]any{"data": p})
		return
	}
	c.Render(w, r, pages.VendorAccessIndexPage(p))
}
func companyPathID(r *http.Request) int64 {
	id, _ := strconv.ParseInt(r.PathValue("companyID"), 10, 64)
	return id
}
func (c *VendorAccessController) Issue(w http.ResponseWriter, r *http.Request) {
	actor, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	var change models.VendorInviteChanges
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
		change.ContactID, _ = strconv.ParseInt(r.PostForm.Get("contact_id"), 10, 64)
		change.Revision, _ = strconv.ParseInt(r.PostForm.Get("revision"), 10, 64)
	}
	issued, err := c.vendors.Issue(r.Context(), actor, companyPathID(r), change)
	if err != nil {
		c.vendorError(w, r, err)
		return
	}
	if isAPI(r) {
		c.JSON(w, 201, map[string]any{"data": issued})
		return
	}
	p, err := c.vendors.Access(r.Context(), actor, companyPathID(r))
	if err != nil {
		c.vendorError(w, r, err)
		return
	}
	c.Render(w, r, pages.VendorAccessPage(p, &issued))
}
func (c *VendorAccessController) Revoke(w http.ResponseWriter, r *http.Request) {
	actor, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	var change struct {
		Revision int64 `json:"revision"`
	}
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
		change.Revision, _ = strconv.ParseInt(r.PostForm.Get("revision"), 10, 64)
	}
	if err := c.vendors.Revoke(r.Context(), actor, companyPathID(r), pathID(r), change.Revision); err != nil {
		c.vendorError(w, r, err)
		return
	}
	if isAPI(r) {
		c.JSON(w, 200, map[string]bool{"revoked": true})
		return
	}
	session.FromContext(r.Context()).SetFlash("success", "Vendor access revoked. Other company memberships are unchanged.")
	c.Redirect(w, r, fmt.Sprintf("/vendor-access/companies/%d", companyPathID(r)), 303)
}
func (c *AppController) vendorError(w http.ResponseWriter, r *http.Request, err error) {
	var v *services.ValidationError
	status, message := 0, ""
	switch {
	case errors.As(err, &v):
		status, message = 422, v.Fields["_form"]
	case errors.Is(err, services.ErrInvitationUnavailable):
		status, message = 410, "This invitation is unavailable or expired. Ask your DOA contact for a new invitation."
	case errors.Is(err, services.ErrInvitationSignIn):
		status, message = 403, "Sign in with the invited vendor account before accepting. Existing account passwords are unchanged."
	case errors.Is(err, services.ErrForbidden):
		status, message = 403, "You do not have access to this company or workspace."
	case errors.Is(err, services.ErrNotFound):
		status, message = 404, "This company or membership could not be found."
	case errors.Is(err, services.ErrConflict):
		status, message = 409, "This record changed. Reload the current page before saving again."
	case errors.Is(err, services.ErrAccountInactive):
		status, message = 401, "Your sign-in is no longer current. Sign in again to continue."
	case errors.Is(err, services.ErrInvalidCredentials):
		status, message = 422, "The current password could not be verified."
	}
	if status == 0 {
		c.failure(w, r, err)
		return
	}
	if isAPI(r) {
		c.JSON(w, status, map[string]string{"error": message})
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	back := "/portal/companies"
	if strings.HasPrefix(r.URL.Path, "/vendor-access") {
		back = "/vendor-access"
		if id := companyPathID(r); id > 0 {
			back = fmt.Sprintf("/vendor-access/companies/%d", id)
		}
	} else if strings.HasPrefix(r.URL.Path, "/portal/invitations") {
		back = "/portal/invitations/accept"
	} else if strings.HasPrefix(r.URL.Path, "/portal/account") {
		back = "/portal/account"
	}
	c.Render(w, r, pages.VendorErrorPage(message, back))
}
func invitationPrivacy(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Referrer-Policy", "no-referrer")
		next.ServeHTTP(w, r)
	})
}
