package controllers

import (
	"errors"
	"gohst/app/mailoperations"
	"gohst/app/services"
	"gohst/internal/middleware"
	"gohst/internal/session"
	"gohst/views/pages"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
)

type MailOperationsController struct {
	*AppController
	accounts   *services.AccountService
	operations *services.MailOperationsService
	assets     *services.ArchiveAssetsService
}

func NewMailOperationsController(a *services.AccountService, o *services.MailOperationsService, s *services.ArchiveAssetsService) *MailOperationsController {
	c := &MailOperationsController{NewAppController(), a, o, s}
	c.SetWorkspaceLayout()
	return c
}
func (c *MailOperationsController) RegisterRoutes() http.Handler {
	admin := http.NewServeMux()
	for _, prefix := range []string{"", "/api/v1"} {
		base := prefix + "/admin/email"
		admin.HandleFunc("GET "+base, c.index)
		admin.HandleFunc("POST "+base+"/commands", c.command)
		admin.HandleFunc("POST "+base+"/transfers", c.transfer)
	}
	protected := middleware.Chain(admin, session.SM.SessionMiddleware, middleware.CSRF, middleware.MaxBodySize(64<<10), middleware.NoCacheHeaders)
	outer := http.NewServeMux()
	for _, base := range []string{"/admin/email", "/api/v1/admin/email"} {
		outer.Handle(base, protected)
		outer.Handle(base+"/", protected)
	}
	outer.Handle("POST /integrations/sendgrid/events", middleware.Chain(http.HandlerFunc(c.webhook), middleware.MaxBodySize(4<<20), middleware.NoCacheHeaders))
	return outer
}
func (c *MailOperationsController) index(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	page := 1
	if value := r.URL.Query().Get("page"); value != "" {
		var e error
		page, e = strconv.Atoi(value)
		if e != nil {
			c.failure(w, r, services.ErrInvalidFilter)
			return
		}
	}
	p, e := c.operations.Page(r.Context(), a, r.URL.Query().Get("q"), page)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	files, e := c.assets.Page(r.Context(), a)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	if isAPI(r) {
		c.JSON(w, 200, map[string]any{"data": p, "assets": files})
		return
	}
	c.Render(w, r, pages.MailOperationsPage(p, files, r.URL.Query().Get("message")))
}
func (c *MailOperationsController) respond(w http.ResponseWriter, r *http.Request, out mailoperations.Result, e error) {
	if e != nil {
		c.failure(w, r, e)
		return
	}
	if isAPI(r) {
		c.JSON(w, 200, map[string]any{"data": out})
		return
	}
	c.Redirect(w, r, "/admin/email?message="+url.QueryEscape(out.Message), 303)
}
func (c *MailOperationsController) command(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	var cmd mailoperations.Command
	var e error
	if isAPI(r) {
		e = decodeChanges(r, &cmd)
	} else {
		e = r.ParseForm()
		cmd = mailoperations.Command{Action: r.Form.Get("action"), RequestKey: r.Form.Get("request_key"), Email: r.Form.Get("email"), Scope: r.Form.Get("scope"), Reason: r.Form.Get("reason"), Evidence: r.Form.Get("evidence"), Acknowledged: r.Form.Get("acknowledged") == "1"}
		cmd.Revision, _ = strconv.ParseInt(r.Form.Get("revision"), 10, 64)
	}
	if e != nil {
		c.failure(w, r, services.ErrInvalidFilter)
		return
	}
	out, e := c.operations.Command(r.Context(), a, cmd)
	c.respond(w, r, out, e)
}
func (c *MailOperationsController) transfer(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	var cmd mailoperations.AssetCommand
	var e error
	if isAPI(r) {
		e = decodeChanges(r, &cmd)
	} else {
		e = r.ParseForm()
		cmd = mailoperations.AssetCommand{Action: r.Form.Get("action"), RequestKey: r.Form.Get("request_key"), Reason: r.Form.Get("reason"), Acknowledged: r.Form.Get("acknowledged") == "1"}
		cmd.ID, _ = strconv.ParseInt(r.Form.Get("id"), 10, 64)
		cmd.Revision, _ = strconv.ParseInt(r.Form.Get("revision"), 10, 64)
	}
	if e != nil {
		c.failure(w, r, services.ErrInvalidFilter)
		return
	}
	out, e := c.assets.Command(r.Context(), a, cmd)
	c.respond(w, r, out, e)
}
func (c *MailOperationsController) failure(w http.ResponseWriter, r *http.Request, e error) {
	mailOperationFailure(c.AppController, w, r, e)
}
func mailOperationFailure(c *AppController, w http.ResponseWriter, r *http.Request, e error) {
	var validation *services.ValidationError
	if errors.As(e, &validation) {
		if isAPI(r) {
			c.JSON(w, 422, map[string]any{"error": "Review this email operation", "fields": validation.Fields})
		} else {
			message := validation.Fields["_form"]
			if message == "" {
				keys := []string{}
				for key := range validation.Fields {
					keys = append(keys, key)
				}
				sort.Strings(keys)
				messages := []string{}
				for _, key := range keys {
					messages = append(messages, validation.Fields[key])
				}
				message = strings.Join(messages, " ")
			}
			w.WriteHeader(422)
			c.Render(w, r, pages.WorkspaceErrorPage(422, message))
		}
		return
	}
	c.failure(w, r, e)
}
func (c *MailOperationsController) webhook(w http.ResponseWriter, r *http.Request) {
	raw, e := io.ReadAll(r.Body)
	if e != nil {
		c.JSON(w, 413, map[string]string{"error": "Webhook request exceeds the limit."})
		return
	}
	out, e := c.operations.Webhook(r.Context(), r.Header.Get("X-Twilio-Email-Event-Webhook-Timestamp"), r.Header.Get("X-Twilio-Email-Event-Webhook-Signature"), raw)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	c.JSON(w, 200, map[string]any{"data": out})
}
