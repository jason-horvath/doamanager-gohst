package controllers

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"gohst/app/models"
	"gohst/app/services"
	"gohst/internal/middleware"
	"gohst/internal/session"
	"gohst/views/pages"
	"net/http"
	"strconv"
)

type CampaignNoteController struct {
	*AppController
	accounts *services.AccountService
	notes    *services.NoteService
}

func NewCampaignNoteController(accounts *services.AccountService, notes *services.NoteService) *CampaignNoteController {
	c := &CampaignNoteController{AppController: NewAppController(), accounts: accounts, notes: notes}
	c.SetWorkspaceLayout()
	return c
}
func (c *CampaignNoteController) RegisterRoutes() http.Handler {
	mux := http.NewServeMux()
	for _, prefix := range []string{"", "/api/v1"} {
		mux.HandleFunc("GET "+prefix+"/campaigns/{id}/notes", c.Index)
		mux.HandleFunc("POST "+prefix+"/campaigns/{id}/notes", func(w http.ResponseWriter, r *http.Request) { c.change(w, r, "created") })
		mux.HandleFunc("GET "+prefix+"/campaigns/{id}/notes/{noteID}/history", c.History)
		mux.HandleFunc("POST "+prefix+"/campaigns/{id}/notes/{noteID}/delete", func(w http.ResponseWriter, r *http.Request) { c.change(w, r, "deleted") })
		mux.HandleFunc("POST "+prefix+"/campaigns/{id}/notes/{noteID}/restore", func(w http.ResponseWriter, r *http.Request) { c.change(w, r, "restored") })
	}
	mux.HandleFunc("GET /campaigns/{id}/notes/new", c.Form)
	mux.HandleFunc("GET /campaigns/{id}/notes/{noteID}/edit", c.Form)
	mux.HandleFunc("GET /campaigns/{id}/notes/{noteID}/delete", c.ConfirmDelete)
	mux.HandleFunc("POST /campaigns/{id}/notes/{noteID}/edit", func(w http.ResponseWriter, r *http.Request) { c.change(w, r, "updated") })
	mux.HandleFunc("GET /api/v1/campaigns/{id}/notes/{noteID}", c.Get)
	mux.HandleFunc("PATCH /api/v1/campaigns/{id}/notes/{noteID}", func(w http.ResponseWriter, r *http.Request) { c.change(w, r, "updated") })
	return middleware.Chain(mux, session.SM.SessionMiddleware, middleware.MaxBodySize(1024*1024), middleware.CSRF, middleware.NoCacheHeaders)
}
func noteID(r *http.Request) int64 {
	id, _ := strconv.ParseInt(r.PathValue("noteID"), 10, 64)
	return id
}
func (c *CampaignNoteController) Index(w http.ResponseWriter, r *http.Request) {
	actor, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	f := models.NoteFilter{Query: r.URL.Query().Get("q"), State: r.URL.Query().Get("state"), Sort: r.URL.Query().Get("sort")}
	var err error
	f.Page, f.PageSize, err = campaignPageQuery(r)
	if err != nil {
		c.failure(w, r, err)
		return
	}
	result, err := c.notes.List(r.Context(), actor, pathID(r), f)
	if err != nil {
		c.failure(w, r, err)
		return
	}
	if isAPI(r) {
		c.JSON(w, 200, map[string]any{"data": result})
		return
	}
	c.Render(w, r, pages.CampaignNotesPage(result))
}
func (c *CampaignNoteController) Get(w http.ResponseWriter, r *http.Request) {
	actor, ok := c.staff(w, r, c.accounts, true)
	if !ok {
		return
	}
	n, err := c.notes.Get(r.Context(), actor, pathID(r), noteID(r))
	if err != nil {
		c.failure(w, r, err)
		return
	}
	c.JSON(w, 200, map[string]any{"data": n})
}
func (c *CampaignNoteController) Form(w http.ResponseWriter, r *http.Request) {
	actor, ok := c.staff(w, r, c.accounts, false)
	if !ok {
		return
	}
	c.renderForm(w, r, actor, models.NoteChange{}, nil, 0)
}
func (c *CampaignNoteController) renderForm(w http.ResponseWriter, r *http.Request, actor models.StaffProfile, change models.NoteChange, problems map[string]string, status int) {
	list, err := c.notes.List(r.Context(), actor, pathID(r), models.NoteFilter{})
	if err != nil {
		c.failure(w, r, err)
		return
	}
	if list.Campaign.RowStatus != 1 {
		c.failure(w, r, services.ErrDeleted)
		return
	}
	var n models.CampaignNote
	if r.PathValue("noteID") != "" {
		n, err = c.notes.Get(r.Context(), actor, pathID(r), noteID(r))
		if err != nil {
			c.failure(w, r, err)
			return
		}
		if n.IsDeleted {
			c.failure(w, r, services.ErrDeleted)
			return
		}
		if n.Shared {
			c.failure(w, r, services.ErrConflict)
			return
		}
		if status == 0 {
			change.Body = n.Body
			change.Revision = n.Revision
		}
	} else if change.RequestKey == "" {
		var token [24]byte
		if _, err = rand.Read(token[:]); err != nil {
			c.failure(w, r, err)
			return
		}
		change.RequestKey = hex.EncodeToString(token[:])
	}
	if status > 0 {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(status)
	}
	c.Render(w, r, pages.CampaignNoteFormPage(list.Campaign, n, change, problems))
}
func (c *CampaignNoteController) change(w http.ResponseWriter, r *http.Request, action string) {
	actor, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	if action != "created" && noteID(r) <= 0 {
		c.failure(w, r, services.ErrNotFound)
		return
	}
	var change models.NoteChange
	if isAPI(r) {
		if decodeChanges(r, &change) != nil {
			c.JSON(w, 400, map[string]string{"error": "Send supported note fields and a revision or creation request key."})
			return
		}
	} else {
		if r.ParseForm() != nil {
			c.failure(w, r, services.ErrInvalidFilter)
			return
		}
		change.Body = r.PostForm.Get("body")
		change.RequestKey = r.PostForm.Get("request_key")
		change.Revision, _ = strconv.ParseInt(r.PostForm.Get("revision"), 10, 64)
	}
	result, err := c.notes.Change(r.Context(), actor, pathID(r), noteID(r), action, change)
	if err != nil {
		var invalid *services.ValidationError
		if errors.As(err, &invalid) {
			if isAPI(r) {
				c.JSON(w, 422, map[string]any{"error": invalid.Error(), "fields": invalid.Fields})
			} else {
				c.renderForm(w, r, actor, change, invalid.Fields, 422)
			}
			return
		}
		if errors.Is(err, services.ErrConflict) && !isAPI(r) && (action == "updated" || action == "created") {
			c.renderForm(w, r, actor, change, map[string]string{"_form": "This note changed. Your text is kept below; reload the current note before saving again."}, 409)
			return
		}
		c.failure(w, r, err)
		return
	}
	if isAPI(r) {
		status := 200
		if action == "created" {
			status = 201
		}
		c.JSON(w, status, map[string]any{"data": result})
		return
	}
	message := map[string]string{"created": "Note added.", "updated": "Note saved.", "deleted": "Note deleted. You can restore it from deleted notes.", "restored": "Note restored."}[action]
	session.FromContext(r.Context()).SetFlash("success", message)
	c.Redirect(w, r, "/campaigns/"+strconv.FormatInt(pathID(r), 10)+"/notes", http.StatusSeeOther)
}
func (c *CampaignNoteController) ConfirmDelete(w http.ResponseWriter, r *http.Request) {
	actor, ok := c.staff(w, r, c.accounts, false)
	if !ok {
		return
	}
	n, err := c.notes.Get(r.Context(), actor, pathID(r), noteID(r))
	if err != nil {
		c.failure(w, r, err)
		return
	}
	list, err := c.notes.List(r.Context(), actor, pathID(r), models.NoteFilter{})
	if err != nil {
		c.failure(w, r, err)
		return
	}
	if list.Campaign.RowStatus != 1 || n.IsDeleted {
		c.failure(w, r, services.ErrDeleted)
		return
	}
	if n.Shared {
		c.failure(w, r, services.ErrConflict)
		return
	}
	c.Render(w, r, pages.CampaignNoteDeletePage(list.Campaign, n))
}
func (c *CampaignNoteController) History(w http.ResponseWriter, r *http.Request) {
	actor, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	page, _, err := campaignPageQuery(r)
	if err != nil {
		c.failure(w, r, err)
		return
	}
	if page == 0 {
		page = 1
	}
	h, err := c.notes.History(r.Context(), actor, pathID(r), noteID(r), page)
	if err != nil {
		c.failure(w, r, err)
		return
	}
	if isAPI(r) {
		c.JSON(w, 200, map[string]any{"data": h})
		return
	}
	n, err := c.notes.Get(r.Context(), actor, pathID(r), noteID(r))
	if err != nil {
		c.failure(w, r, err)
		return
	}
	c.Render(w, r, pages.CampaignNoteHistoryPage(n, h))
}
