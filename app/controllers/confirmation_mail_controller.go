package controllers

import (
	"encoding/json"
	"errors"
	"fmt"
	"gohst/app/maildelivery"
	"gohst/app/services"
	"gohst/internal/middleware"
	"gohst/internal/session"
	"gohst/views/pages"
	"net/http"
	"strconv"
	"strings"
	"time"
)

type ConfirmationMailController struct {
	*AppController
	accounts *services.AccountService
	mail     *services.ConfirmationMailService
}

func NewConfirmationMailController(a *services.AccountService, s *services.ConfirmationMailService) *ConfirmationMailController {
	c := &ConfirmationMailController{NewAppController(), a, s}
	c.SetWorkspaceLayout()
	return c
}
func (c *ConfirmationMailController) RegisterRoutes() http.Handler {
	m := http.NewServeMux()
	for _, prefix := range []string{"", "/api/v1"} {
		for _, suffix := range []string{"/confirmations/delivery", "/email-queue/delivery"} {
			base := prefix + "/campaigns/{id}" + suffix
			m.HandleFunc("GET "+base, c.page)
			m.HandleFunc("GET "+base+"/{noticeID}", c.page)
			m.HandleFunc("GET "+base+"/{noticeID}/message", c.message)
			m.HandleFunc("GET "+base+"/{noticeID}/staff-copies", c.coordinationPage)
			m.HandleFunc("POST "+base+"/{noticeID}/staff-copies", c.coordinationPrepare)
			m.HandleFunc("GET "+base+"/{noticeID}/attachments", c.attachmentPage)
			m.HandleFunc("POST "+base+"/{noticeID}/attachments", c.attachmentSave)
			m.HandleFunc("POST "+base+"/{noticeID}/attachments/upload", c.attachmentUpload)
			m.HandleFunc("GET "+base+"/{noticeID}/attachments/{fileID}", c.attachmentDownload)
			m.HandleFunc("GET "+base+"/{noticeID}/request", c.providerRequest)
			m.HandleFunc("GET "+base+"/{noticeID}/preview", c.preview)
			m.HandleFunc("POST "+base+"/commands", c.command)
		}
	}
	return middleware.Chain(m, session.SM.SessionMiddleware, middleware.MaxBodySize(3<<20), middleware.CSRF, middleware.NoCacheHeaders)
}
func deliveryQuery(r *http.Request) (maildelivery.Query, int, error) {
	q := maildelivery.Query{State: r.URL.Query().Get("state"), Kind: r.URL.Query().Get("kind"), Search: r.URL.Query().Get("q"), Page: 1}
	history := 1
	var e error
	if v := r.URL.Query().Get("vendor"); v != "" {
		q.Vendor, e = strconv.ParseInt(v, 10, 64)
		if e != nil {
			return q, 0, services.ErrInvalidFilter
		}
	}
	for _, field := range []struct {
		name string
		dest *int
	}{{"provider_page", &q.ProviderPage}, {"page", &q.Page}, {"history_page", &history}} {
		if v := r.URL.Query().Get(field.name); v != "" {
			*field.dest, e = strconv.Atoi(v)
			if e != nil {
				return q, 0, services.ErrInvalidFilter
			}
		}
	}
	return q, history, nil
}
func deliveryID(r *http.Request) int64 {
	id, _ := strconv.ParseInt(r.PathValue("noticeID"), 10, 64)
	return id
}
func (c *ConfirmationMailController) page(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	q, h, e := deliveryQuery(r)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	if r.PathValue("noticeID") != "" && deliveryID(r) <= 0 {
		c.failure(w, r, services.ErrNotFound)
		return
	}
	p, e := c.mail.Page(r.Context(), a, pathID(r), q, deliveryID(r), h)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	if isAPI(r) {
		c.JSON(w, 200, map[string]any{"data": p})
		return
	}
	cmd := maildelivery.Command{Action: "send", RequestKey: commercialKey()}
	if p.Detail != nil {
		cmd.RetryLimit = p.Detail.RetryRemaining
		switch p.Detail.State {
		case "failed", "blocked":
			cmd.Action = "retry"
		case "uncertain":
			cmd.Action = "resolve_accepted"
		case "scheduled":
			cmd.Action = "schedule"
			if p.Detail.AvailableAt != nil {
				zone, _ := time.LoadLocation("America/New_York")
				cmd.ScheduleAt = p.Detail.AvailableAt.In(zone).Format("2006-01-02T15:04")
			}
		case "queued", "checking", "sending":
			cmd.Action = "cancel"
		}
	}
	p.Generic = strings.Contains(r.URL.Path, "/email-queue/")
	c.Render(w, r, pages.ConfirmationMailPage(p, cmd, nil))
}
func deliveryForm(r *http.Request) (maildelivery.Command, error) {
	cmd := maildelivery.Command{Action: r.Form.Get("action"), Preview: r.Form.Get("mode") == "preview", RequestKey: r.Form.Get("request_key"), ReviewToken: r.Form.Get("review_token"), Reason: r.Form.Get("reason"), Evidence: r.Form.Get("evidence"), Acknowledged: r.Form.Get("acknowledged") == "1", ScheduleAt: r.Form.Get("schedule_at")}
	retry, e := strconv.Atoi(r.Form.Get("retry_limit"))
	if r.Form.Get("retry_limit") != "" && e != nil {
		return cmd, e
	}
	cmd.RetryLimit = retry
	for _, value := range r.Form["selected"] {
		id, e := strconv.ParseInt(value, 10, 64)
		if e != nil {
			return cmd, e
		}
		revision, e := strconv.ParseInt(r.Form.Get("revision_"+value), 10, 64)
		if e != nil {
			return cmd, e
		}
		cmd.Targets = append(cmd.Targets, maildelivery.Target{ID: id, Revision: revision, Proof: r.Form.Get("proof_" + value)})
	}
	return cmd, nil
}
func (c *ConfirmationMailController) command(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	var cmd maildelivery.Command
	var e error
	if isAPI(r) {
		d := json.NewDecoder(r.Body)
		d.DisallowUnknownFields()
		e = d.Decode(&cmd)
	} else {
		e = r.ParseForm()
		if e == nil {
			cmd, e = deliveryForm(r)
		}
	}
	if e != nil {
		c.failure(w, r, services.ErrInvalidFilter)
		return
	}
	out, e := c.mail.Command(r.Context(), a, pathID(r), cmd)
	if isAPI(r) {
		if e != nil {
			c.failure(w, r, e)
		} else {
			c.JSON(w, 200, map[string]any{"data": out})
		}
		return
	}
	if e == nil && out.Result != nil {
		destination := fmt.Sprintf("/campaigns/%d/confirmations/delivery", pathID(r))
		if strings.Contains(r.URL.Path, "/email-queue/") {
			destination = fmt.Sprintf("/campaigns/%d/email-queue", pathID(r))
		}
		c.Redirect(w, r, destination, 303)
		return
	}
	q, h, queryError := deliveryQuery(r)
	if queryError != nil {
		c.failure(w, r, queryError)
		return
	}
	detailID := int64(0)
	if len(cmd.Targets) == 1 {
		detailID = cmd.Targets[0].ID
	}
	p, load := c.mail.Page(r.Context(), a, pathID(r), q, detailID, h)
	if load != nil {
		c.failure(w, r, load)
		return
	}
	p.Review = out.Review
	fields := map[string]string{}
	status := 200
	if e != nil {
		var validation *services.ValidationError
		if errors.As(e, &validation) {
			fields = validation.Fields
			status = 422
		} else if errors.Is(e, services.ErrConflict) {
			fields["_form"] = "The notice, task, lease or reviewed settings changed. Reload and review again; nothing new was queued."
			status = 409
		} else {
			c.failure(w, r, e)
			return
		}
	} else if out.Review != nil {
		cmd.ReviewToken = out.Review.Token
	}
	w.WriteHeader(status)
	p.Generic = strings.Contains(r.URL.Path, "/email-queue/")
	c.Render(w, r, pages.ConfirmationMailPage(p, cmd, fields))
}
func (c *ConfirmationMailController) message(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	if deliveryID(r) <= 0 {
		c.failure(w, r, services.ErrNotFound)
		return
	}
	m, e := c.mail.Message(r.Context(), a, pathID(r), deliveryID(r))
	if e != nil {
		c.failure(w, r, e)
		return
	}
	w.Header().Set("Content-Type", "message/rfc822")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="confirmation-%d.eml"`, deliveryID(r)))
	w.Write(m.MIME)
}

func (c *ConfirmationMailController) preview(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	if deliveryID(r) <= 0 {
		c.failure(w, r, services.ErrNotFound)
		return
	}
	p, e := c.mail.Page(r.Context(), a, pathID(r), maildelivery.Query{}, deliveryID(r), 1)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	if p.Detail.Content == nil {
		c.failure(w, r, services.ErrNotFound)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Frame-Options", "SAMEORIGIN")
	w.Header().Set("Content-Security-Policy", "sandbox; default-src 'none'; style-src 'unsafe-inline'; frame-ancestors 'self'; base-uri 'none'; form-action 'none'")
	w.Write([]byte(p.Detail.Content.HTML))
}

func (c *ConfirmationMailController) providerRequest(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	m, e := c.mail.Message(r.Context(), a, pathID(r), deliveryID(r))
	if e != nil {
		c.failure(w, r, e)
		return
	}
	if m.Transport != "sendgrid" || len(m.ProviderRequest) == 0 {
		c.failure(w, r, services.ErrNotFound)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="retained-sendgrid-request.json"`)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Write(m.ProviderRequest)
}
