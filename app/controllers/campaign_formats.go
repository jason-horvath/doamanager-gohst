package controllers

import (
	"errors"
	"gohst/app/models"
	"gohst/app/services"
	"gohst/internal/session"
	"gohst/views/pages"
	"net/http"
	"strconv"
)

func (c *CampaignController) Formats(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	d, e := c.campaigns.Formats(r.Context(), a, pathID(r))
	if e != nil {
		c.failure(w, r, e)
		return
	}
	if isAPI(r) {
		c.JSON(w, 200, map[string]any{"data": d})
		return
	}
	c.Render(w, r, pages.CampaignFormatsPage(d, "", nil))
}
func (c *CampaignController) ChangeFormats(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	var cmd models.CampaignFormatCommand
	if isAPI(r) {
		if decodeChanges(r, &cmd) != nil {
			c.failure(w, r, services.ErrInvalidFilter)
			return
		}
	} else {
		if r.ParseForm() != nil {
			c.failure(w, r, services.ErrInvalidFilter)
			return
		}
		var e error
		cmd.Revision, e = strconv.ParseInt(r.PostForm.Get("revision"), 10, 64)
		if e != nil {
			c.failure(w, r, services.ErrInvalidFilter)
			return
		}
		cmd.Action = r.PostForm.Get("action")
		cmd.Proof = r.PostForm.Get("proof")
		cmd.Reason = r.PostForm.Get("reason")
		cmd.PreviewToken = r.PostForm.Get("preview_token")
		cmd.IDs = []int64{}
		for _, v := range r.PostForm["ids"] {
			id, e := strconv.ParseInt(v, 10, 64)
			if e != nil {
				c.failure(w, r, services.ErrInvalidFilter)
				return
			}
			cmd.IDs = append(cmd.IDs, id)
		}
	}
	d, e := c.campaigns.ChangeFormats(r.Context(), a, pathID(r), cmd)
	if e != nil {
		var invalid *services.ValidationError
		problems := map[string]string{}
		status := 422
		if errors.As(e, &invalid) {
			problems = invalid.Fields
		} else if errors.Is(e, services.ErrConflict) {
			problems["_form"] = "The preferences or source catalog changed. Reload current preferences before saving."
			status = 409
		} else {
			c.failure(w, r, e)
			return
		}
		if isAPI(r) {
			c.JSON(w, status, map[string]any{"error": "Preferences were not saved.", "fields": problems})
			return
		}
		current, readErr := c.campaigns.Formats(r.Context(), a, pathID(r))
		if readErr != nil {
			c.failure(w, r, readErr)
			return
		}
		// Retain submitted choices, but retain the submitted revision/proof too: a
		// conflict must never quietly turn a stale form into an authorized overwrite.
		current.Revision = cmd.Revision
		current.Proof = cmd.Proof
		for i := range current.Options {
			current.Options[i].Selected = false
			for _, id := range cmd.IDs {
				if current.Options[i].ID == id {
					current.Options[i].Selected = true
				}
			}
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(status)
		c.Render(w, r, pages.CampaignFormatsPage(current, cmd.Reason, problems))
		return
	}
	if isAPI(r) {
		c.JSON(w, 200, map[string]any{"data": d})
		return
	}
	if cmd.Action == "preview" {
		c.Render(w, r, pages.CampaignFormatsPage(d, cmd.Reason, nil))
		return
	}
	message := "Media format preferences saved. Existing quotes, selected media and contacts are preserved."
	if !d.Changed {
		message = "No preference changes were needed."
	}
	session.FromContext(r.Context()).SetFlash("success", message)
	c.Redirect(w, r, "/campaigns/"+strconv.FormatInt(pathID(r), 10)+"/formats", http.StatusSeeOther)
}
