package controllers

import (
	"errors"
	"gohst/app/models"
	"gohst/app/recordaudit"
	"gohst/app/services"
	"gohst/internal/auth"
	"gohst/internal/session"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

func (c *AppController) signedIn(w http.ResponseWriter, r *http.Request, accounts *services.AccountService, api bool) (models.StaffProfile, bool) {
	sess := session.FromContext(r.Context())
	identity, ok := auth.GetAuthData(sess).(*services.AuthData)
	if !ok || identity == nil {
		c.staffUnauthenticated(w, r, api)
		return models.StaffProfile{}, false
	}
	p, err := accounts.SessionProfile(r.Context(), identity.UserID, identity.AuthVersion)
	if errors.Is(err, services.ErrAccountInactive) {
		auth.Logout(sess)
		c.staffUnauthenticated(w, r, api)
		return models.StaffProfile{}, false
	}
	if err != nil {
		slog.Error("account lookup unavailable", "error", err)
		if api {
			c.JSON(w, 503, map[string]string{"error": "Account service unavailable"})
		} else {
			http.Error(w, "Your workspace is temporarily unavailable. Please try again.", 503)
		}
		return models.StaffProfile{}, false
	}
	recordaudit.BindAuthenticated(r.Context(), p)
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	for i, s := range parts {
		if s == "campaigns" && i+1 < len(parts) {
			if id, e := strconv.ParseInt(parts[i+1], 10, 64); e == nil && id > 0 {
				recordaudit.BindCampaign(r.Context(), id)
			}
			break
		}
	}
	return p, true
}
func (c *AppController) staffUnauthenticated(w http.ResponseWriter, r *http.Request, api bool) {
	if api {
		c.JSON(w, 401, map[string]string{"error": "Authentication required"})
		return
	}
	c.Redirect(w, r, "/auth/login?next="+url.QueryEscape(services.ReturnPath(r.URL.RequestURI())), http.StatusSeeOther)
}

func (c *AppController) staff(w http.ResponseWriter, r *http.Request, accounts *services.AccountService, api bool) (models.StaffProfile, bool) {
	p, ok := c.signedIn(w, r, accounts, api)
	if !ok {
		return p, false
	}
	if p.Role != "admin" {
		if api {
			c.JSON(w, 403, map[string]string{"error": "Staff administrator access required"})
		} else {
			http.Error(w, "Staff administrator access required", 403)
		}
		return models.StaffProfile{}, false
	}
	return p, true
}
