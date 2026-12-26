package controllers

import (
	"errors"
	"fmt"
	"gohst/app/maildelivery"
	"gohst/app/services"
	"gohst/views/pages"
	"net/http"
	"net/url"
	"strconv"
)

func (c *ConfirmationMailController) coordinationPage(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	q, e := coordinationPageQuery(r)
	if e != nil {
		mailOperationFailure(c.AppController, w, r, e)
		return
	}
	p, e := c.mail.CoordinationPage(r.Context(), a, pathID(r), deliveryID(r), q)
	if e != nil {
		mailOperationFailure(c.AppController, w, r, e)
		return
	}
	if isAPI(r) {
		c.JSON(w, 200, map[string]any{"data": p})
		return
	}
	p.RequestKey = commercialKey()
	c.Render(w, r, pages.MailCoordinationPage(p, r.URL.Query().Get("message"), maildelivery.CoordinationCommand{}, nil))
}
func (c *ConfirmationMailController) coordinationPrepare(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	var cmd maildelivery.CoordinationCommand
	var e error
	if isAPI(r) {
		e = decodeChanges(r, &cmd)
	} else {
		e = r.ParseForm()
		cmd.RequestKey = r.Form.Get("request_key")
		cmd.ParentDigest = r.Form.Get("parent_digest")
		cmd.Note = r.Form.Get("note")
		cmd.Reason = r.Form.Get("reason")
		cmd.Acknowledged = r.Form.Get("acknowledged") == "1"
		if e == nil {
			for _, value := range r.Form["staff"] {
				id, err := strconv.ParseInt(value, 10, 64)
				if err != nil {
					e = err
					break
				}
				cmd.Recipients = append(cmd.Recipients, maildelivery.StaffRecipient{ID: id, Proof: r.Form.Get("proof_" + value)})
			}
		}
	}
	if e != nil {
		mailOperationFailure(c.AppController, w, r, services.ErrInvalidFilter)
		return
	}
	out, e := c.mail.PrepareCoordination(r.Context(), a, pathID(r), deliveryID(r), cmd)
	if e != nil {
		var validation *services.ValidationError
		if !isAPI(r) && (errors.As(e, &validation) || errors.Is(e, services.ErrConflict)) {
			q, queryErr := coordinationPageQuery(r)
			if queryErr != nil {
				mailOperationFailure(c.AppController, w, r, queryErr)
				return
			}
			p, load := c.mail.CoordinationPage(r.Context(), a, pathID(r), deliveryID(r), q)
			if load != nil {
				mailOperationFailure(c.AppController, w, r, load)
				return
			}
			fields := map[string]string{}
			status := 422
			if validation != nil {
				fields = validation.Fields
			} else {
				status = 409
				fields["_form"] = "A staff identity or retained original changed. Your note is retained; reselect and review the current addresses before preparing notices."
				cmd.Recipients = nil
			}
			p.RequestKey = cmd.RequestKey
			cmd.Acknowledged = false
			w.WriteHeader(status)
			c.Render(w, r, pages.MailCoordinationPage(p, "", cmd, fields))
			return
		}
		mailOperationFailure(c.AppController, w, r, e)
		return
	}
	if isAPI(r) {
		c.JSON(w, 200, map[string]any{"data": out})
		return
	}
	message := fmt.Sprintf("%d staff notices prepared; %d existing notices reused. Review and approve each delivery below. No vendor email was changed.", out.Created, out.Existing)
	c.Redirect(w, r, fmt.Sprintf("/campaigns/%d/email-queue/delivery/%d/staff-copies?message=%s", pathID(r), deliveryID(r), url.QueryEscape(message)), 303)
}

func coordinationPageQuery(r *http.Request) (maildelivery.CoordinationQuery, error) {
	q := maildelivery.CoordinationQuery{Search: r.URL.Query().Get("q")}
	for _, v := range []struct {
		name string
		dest *int
	}{{"page", &q.Page}, {"history_page", &q.HistoryPage}} {
		if raw := r.URL.Query().Get(v.name); raw != "" {
			value, e := strconv.Atoi(raw)
			if e != nil {
				return q, services.ErrInvalidFilter
			}
			*v.dest = value
		}
	}

	return q, nil
}
