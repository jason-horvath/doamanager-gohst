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

func (c *CampaignController) EditBrief(w http.ResponseWriter, r *http.Request) {
	actor, ok := c.staff(w, r, c.accounts, false)
	if !ok {
		return
	}
	c.renderBriefEdit(w, r, actor, nil, nil, 0, 0)
}
func (c *CampaignController) renderBriefEdit(w http.ResponseWriter, r *http.Request, actor models.StaffProfile, values, problems map[string]string, revision int64, status int) {
	data, err := c.campaigns.Workspace(r.Context(), actor, pathID(r), models.CampaignSectionQuery{})
	if err != nil {
		c.failure(w, r, err)
		return
	}
	if data.Campaign.RowStatus != 1 {
		c.failure(w, r, services.ErrDeleted)
		return
	}
	if status > 0 {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(status)
	}
	c.Render(w, r, pages.CampaignBriefEditPage(data, values, problems, revision))
}
func (c *CampaignController) UpdateBrief(w http.ResponseWriter, r *http.Request) {
	actor, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	var change models.CampaignBriefChanges
	if isAPI(r) {
		if decodeChanges(r, &change) != nil {
			c.JSON(w, 400, map[string]string{"error": "Send revision and supported brief fields."})
			return
		}
	} else {
		if r.ParseForm() != nil {
			c.failure(w, r, services.ErrInvalidFilter)
			return
		}
		change.Revision, _ = strconv.ParseInt(r.PostForm.Get("revision"), 10, 64)
		change.Fields = map[string]string{}
		for _, field := range services.BriefFields {
			if r.PostForm.Has(field.Key) {
				change.Fields[field.Key] = r.PostForm.Get(field.Key)
			}
		}
	}
	result, err := c.campaigns.UpdateBrief(r.Context(), actor, pathID(r), change)
	if err != nil {
		var invalid *services.ValidationError
		if errors.As(err, &invalid) {
			if isAPI(r) {
				c.JSON(w, 422, map[string]any{"error": invalid.Error(), "fields": invalid.Fields})
			} else {
				c.renderBriefEdit(w, r, actor, change.Fields, invalid.Fields, change.Revision, 422)
			}
			return
		}
		if errors.Is(err, services.ErrConflict) && !isAPI(r) {
			c.renderBriefEdit(w, r, actor, change.Fields, map[string]string{"_form": "The brief changed. Reload the current version before saving again."}, change.Revision, 409)
			return
		}
		c.failure(w, r, err)
		return
	}
	if isAPI(r) {
		c.JSON(w, 200, map[string]any{"data": result})
		return
	}
	session.FromContext(r.Context()).SetFlash("success", "Campaign brief saved.")
	c.Redirect(w, r, "/campaigns/"+strconv.FormatInt(pathID(r), 10), http.StatusSeeOther)
}
func (c *CampaignController) BriefHistory(w http.ResponseWriter, r *http.Request) {
	actor, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	page := 1
	var err error
	if raw := r.URL.Query().Get("page"); raw != "" {
		page, err = strconv.Atoi(raw)
		if err != nil {
			c.failure(w, r, services.ErrInvalidFilter)
			return
		}
	}
	h, err := c.campaigns.BriefHistory(r.Context(), actor, pathID(r), page)
	if err != nil {
		c.failure(w, r, err)
		return
	}
	if isAPI(r) {
		c.JSON(w, 200, map[string]any{"data": h})
		return
	}
	c.Render(w, r, pages.CRMHistoryPage("campaign", pathID(r), h))
}
