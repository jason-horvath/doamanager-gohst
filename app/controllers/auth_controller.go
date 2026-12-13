package controllers

import (
	"errors"
	"gohst/app/models"
	"gohst/app/recordaudit"
	"gohst/app/services"
	"gohst/internal/auth"
	"gohst/internal/forms"
	"gohst/internal/middleware"
	"gohst/internal/ratelimit"
	"gohst/internal/session"
	authviews "gohst/views/auth"
	"log/slog"
	"net/http"
	"net/url"
)

type AuthController struct {
	*AppController
	accounts *services.AccountService
}

func NewAuthController(accounts *services.AccountService) *AuthController {
	c := &AuthController{AppController: NewAppController(), accounts: accounts}
	c.View.SetLayout("layouts/auth")
	return c
}
func (c *AuthController) RegisterRoutes() http.Handler {
	mux := http.NewServeMux()
	limiter := ratelimit.NewAuthSensitiveLimiter(ratelimit.NewStore(), "email")
	mux.HandleFunc("GET /login", c.Login)
	mux.Handle("POST /login", limiter.Middleware(http.HandlerFunc(c.HandleLogin)))
	mux.HandleFunc("POST /logout", c.HandleLogout)
	return middleware.Chain(mux, session.SM.SessionMiddleware, middleware.MaxBodySize(64*1024), middleware.CSRF, middleware.NoCacheHeaders)
}
func (c *AuthController) Login(w http.ResponseWriter, r *http.Request) {
	sess := session.FromContext(r.Context())
	next := services.ReturnPath(r.URL.Query().Get("next"))
	if auth.IsAuthenticated(sess) {
		if p, ok := c.signedIn(w, r, c.accounts, false); ok {
			c.Redirect(w, r, services.AccountReturnPath(p, next), http.StatusSeeOther)
		}
		return
	}
	email, _ := sess.PeekOld("email")
	value, _ := email.(string)
	c.Render(w, r, authviews.LoginPage(authviews.LoginPageData{
		Next: next,
		Form: forms.Form{Fields: forms.Fields{
			"email":    {Label: forms.Label{For: "email", Text: "Email address"}, Input: forms.Text{Element: forms.Element{Attrs: map[string]string{"autocomplete": "username", "required": "required"}}, Name: "email", ID: "email", Type: "email", Value: value, Placeholder: "you@company.com"}},
			"password": {Label: forms.Label{For: "password", Text: "Password"}, Input: forms.Text{Element: forms.Element{Attrs: map[string]string{"autocomplete": "current-password", "required": "required", "maxlength": "1024"}}, Name: "password", ID: "password", Type: "password"}},
		}, Buttons: map[string]forms.Button{"submit": {Type: "submit", Text: "Sign in"}}},
	}))
}
func (c *AuthController) HandleLogin(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Invalid sign-in request", http.StatusBadRequest)
		return
	}
	sess := session.FromContext(r.Context())
	next := services.ReturnPath(r.PostForm.Get("next"))
	email, password := r.PostForm.Get("email"), r.PostForm.Get("password")
	sess.SetOld("email", email)
	if len(email) > 255 || len(password) > 1024 || email == "" || password == "" {
		sess.SetFlash("login_error", "Enter your email address and password.")
		c.Redirect(w, r, "/auth/login?next="+url.QueryEscape(next), http.StatusSeeOther)
		return
	}
	p, err := c.accounts.Authenticate(r.Context(), email, password)
	if err != nil {
		if !errors.Is(err, services.ErrInvalidCredentials) {
			slog.Error("sign-in unavailable", "error", err)
			w.WriteHeader(http.StatusServiceUnavailable)
		} else {
			sess.SetFlash("login_error", "We couldn't sign you in with those details.")
			c.Redirect(w, r, "/auth/login?next="+url.QueryEscape(next), http.StatusSeeOther)
			return
		}
		c.Render(w, r, authviews.UnavailablePage())
		return
	}
	setAccountSession(r, p)
	sess.GetOld("email")
	c.Redirect(w, r, services.AccountReturnPath(p, next), http.StatusSeeOther)
}
func (c *AuthController) HandleLogout(w http.ResponseWriter, r *http.Request) {
	sess := session.FromContext(r.Context())
	if identity, ok := auth.GetAuthData(sess).(*services.AuthData); ok && identity != nil {
		if p, e := c.accounts.SessionProfile(r.Context(), identity.UserID, identity.AuthVersion); e == nil {
			recordaudit.BindAuthenticated(r.Context(), p)
		}
	}
	auth.Logout(sess)
	c.Redirect(w, r, "/auth/login", http.StatusSeeOther)
}

func setAccountSession(r *http.Request, p models.StaffProfile) {
	recordaudit.BindAuthenticated(r.Context(), p)
	sess := session.FromContext(r.Context())
	sess.Regenerate()
	sess.Set(auth.AuthKey, &services.AuthData{UserID: p.ID, Email: p.Email, Name: p.FirstName, Role: p.Role, AuthVersion: p.AuthVersion})
	sess.Set("user_id", p.ID)
}
