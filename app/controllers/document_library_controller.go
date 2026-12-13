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
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

type DocumentLibraryController struct {
	*AppController
	accounts *services.AccountService
	library  *services.DocumentLibraryService
}

func NewDocumentLibraryController(a *services.AccountService, s *services.DocumentLibraryService) *DocumentLibraryController {
	c := &DocumentLibraryController{NewAppController(), a, s}
	c.SetWorkspaceLayout()
	return c
}
func (c *DocumentLibraryController) RegisterRoutes() http.Handler {
	m := http.NewServeMux()
	limit := ratelimit.NewAPIDefaultLimiter(ratelimit.NewStore())
	for _, p := range []string{"", "/api/v1"} {
		m.HandleFunc("GET "+p+"/documents", c.Index)
		m.HandleFunc("GET "+p+"/documents/{documentID}", c.Detail)
		m.Handle("GET "+p+"/documents/owners", limit.Middleware(http.HandlerFunc(c.Owners)))
		m.HandleFunc("GET "+p+"/documents/{documentID}/download", c.File)
		m.HandleFunc("GET "+p+"/documents/{documentID}/preview", c.File)
		m.Handle("POST "+p+"/documents", limit.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { c.change(w, r, "create") })))
		for _, a := range []string{"update", "delete", "restore", "link", "remove-link", "restore-link"} {
			action := a
			m.Handle("POST "+p+"/documents/{documentID}/"+a, limit.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { c.change(w, r, action) })))
		}
		m.HandleFunc("GET "+p+"/companies/{companyID}/documents", c.Index)
		m.HandleFunc("GET "+p+"/inventory/{unitID}/documents", c.Index)
	}
	m.HandleFunc("GET /documents/new", c.Form)
	m.HandleFunc("GET /documents/{documentID}/edit", c.Form)
	return middleware.Chain(m, session.SM.SessionMiddleware, middleware.MaxBodySize((33<<20)+65536), middleware.CSRF, middleware.NoCacheHeaders)
}
func libraryFilter(r *http.Request) (models.LibraryFilter, error) {
	q, parseErr := url.ParseQuery(r.URL.RawQuery)
	if parseErr != nil {
		return models.LibraryFilter{}, services.ErrInvalidFilter
	}
	f := models.LibraryFilter{Query: q.Get("q"), State: q.Get("state"), Sort: q.Get("sort"), Direction: q.Get("direction"), Included: q.Get("included"), Owner: q.Get("owner")}
	for k, v := range map[string]*int64{"owner_id": &f.OwnerID, "type_id": &f.TypeID, "company_id": &f.CompanyID} {
		if raw := q.Get(k); raw != "" {
			n, e := strconv.ParseInt(raw, 10, 64)
			if e != nil {
				return f, services.ErrInvalidFilter
			}
			*v = n
		}
	}
	for k, v := range map[string]*int{"page": &f.Page, "page_size": &f.PageSize} {
		if raw := q.Get(k); raw != "" {
			n, e := strconv.Atoi(raw)
			if e != nil {
				return f, services.ErrInvalidFilter
			}
			*v = n
		}
	}
	if raw := r.PathValue("companyID"); raw != "" {
		n, e := strconv.ParseInt(raw, 10, 64)
		if e != nil || n <= 0 {
			return f, services.ErrInvalidFilter
		}
		f.Owner = "company"
		f.OwnerID = n
	}
	if raw := r.PathValue("unitID"); raw != "" {
		n, e := strconv.ParseInt(raw, 10, 64)
		if e != nil || n <= 0 {
			return f, services.ErrInvalidFilter
		}
		f.Owner = "inventory"
		f.OwnerID = n
	}
	return f, nil
}
func (c *DocumentLibraryController) Index(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	f, e := libraryFilter(r)
	if e != nil {
		c.libraryFailure(w, r, e)
		return
	}
	d, e := c.library.Page(r.Context(), a, f, 0)
	if e != nil {
		c.libraryFailure(w, r, e)
		return
	}
	if isAPI(r) {
		c.JSON(w, 200, map[string]any{"data": d})
		return
	}
	c.Render(w, r, pages.DocumentLibraryPage(d))
}
func (c *DocumentLibraryController) Detail(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	f, e := libraryFilter(r)
	if e != nil {
		c.libraryFailure(w, r, e)
		return
	}
	id := libraryDocumentID(r)
	if id <= 0 {
		c.libraryFailure(w, r, services.ErrNotFound)
		return
	}
	d, e := c.library.Page(r.Context(), a, f, id)
	if e != nil {
		c.libraryFailure(w, r, e)
		return
	}
	if isAPI(r) {
		c.JSON(w, 200, map[string]any{"data": d})
		return
	}
	key, e := documentNonce()
	if e != nil {
		c.libraryFailure(w, r, e)
		return
	}
	c.Render(w, r, pages.DocumentLibraryDetailPage(d, key, nil))
}
func (c *DocumentLibraryController) Form(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, false)
	if !ok {
		return
	}
	c.renderForm(w, r, a, models.LibraryCommand{}, nil, 0)
}
func (c *DocumentLibraryController) renderForm(w http.ResponseWriter, r *http.Request, a models.StaffProfile, cmd models.LibraryCommand, problems map[string]string, status int) {
	f, e := libraryFilter(r)
	if e != nil {
		c.libraryFailure(w, r, e)
		return
	}
	id := libraryDocumentID(r)
	if id < 0 {
		c.libraryFailure(w, r, services.ErrNotFound)
		return
	}
	d, e := c.library.Page(r.Context(), a, f, id)
	if e != nil {
		c.libraryFailure(w, r, e)
		return
	}
	if d.Detail.Deleted {
		c.libraryFailure(w, r, services.ErrDeleted)
		return
	}
	if status == 0 {
		if id > 0 {
			v := d.Detail
			cmd.DocumentChange = models.DocumentChange{Title: v.Value("title"), Revision: v.Revision, TypeID: documentInt(v.Value("documentTypeId")), CompanyID: documentInt(v.Value("companyId")), Include: v.Value("includeInProposal") == "1", Position: documentInt(v.Value("documentLocation"))}
		} else {
			cmd.Owner = f.Owner
			cmd.OwnerID = f.OwnerID
			if f.Owner == "company" {
				cmd.CompanyID = f.OwnerID
			}
		}
	}
	if cmd.RequestKey == "" {
		cmd.RequestKey, e = documentNonce()
		if e != nil {
			c.libraryFailure(w, r, e)
			return
		}
	}
	if status > 0 {
		w.WriteHeader(status)
	}
	c.Render(w, r, pages.DocumentLibraryFormPage(d, cmd, problems))
}
func (c *DocumentLibraryController) change(w http.ResponseWriter, r *http.Request, action string) {
	a, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	var cmd models.LibraryCommand
	uploads := []services.DocumentUpload{}
	if strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		if decodeChanges(r, &cmd) != nil {
			c.libraryFailure(w, r, services.ErrInvalidFilter)
			return
		}
	} else {
		if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data") {
			if r.ParseMultipartForm(2<<20) != nil {
				c.libraryFailure(w, r, services.ErrInvalidFilter)
				return
			}
			defer r.MultipartForm.RemoveAll()
		} else if r.ParseForm() != nil {
			c.libraryFailure(w, r, services.ErrInvalidFilter)
			return
		}
		cmd.RequestKey = r.FormValue("request_key")
		cmd.Title = r.FormValue("title")
		cmd.Owner = r.FormValue("owner")
		cmd.Reason = r.FormValue("reason")
		cmd.Include = r.FormValue("include_in_proposal") == "1"
		cmd.SharedConsent = r.FormValue("shared_consent") == "1"
		cmd.Confirm = r.FormValue("confirm") == "1"
		for k, v := range map[string]*int64{"revision": &cmd.Revision, "type_id": &cmd.TypeID, "company_id": &cmd.CompanyID, "position": &cmd.Position, "owner_id": &cmd.OwnerID, "link_id": &cmd.LinkID} {
			if raw := r.FormValue(k); raw != "" {
				n, e := strconv.ParseInt(raw, 10, 64)
				if e != nil {
					c.libraryFailure(w, r, services.ErrInvalidFilter)
					return
				}
				*v = n
			}
		}
		if r.MultipartForm != nil {
			for k, headers := range r.MultipartForm.File {
				if k != "document" || len(headers) > 20 || action != "create" && len(headers) > 1 {
					c.libraryFailure(w, r, services.ErrInvalidFilter)
					return
				}
				for i, h := range headers {
					f, e := h.Open()
					if e != nil {
						c.libraryFailure(w, r, services.ErrInvalidFilter)
						return
					}
					defer f.Close()
					title := r.FormValue(fmt.Sprintf("document_title_%d", i))
					if len(headers) == 1 {
						title = cmd.Title
					}
					uploads = append(uploads, services.DocumentUpload{Name: h.Filename, Title: title, Body: f})
				}
			}
		}
	}
	id := libraryDocumentID(r)
	if action == "create" {
		id = 0
	}
	ids, e := c.library.Change(r.Context(), a, id, action, cmd, uploads)
	if e != nil {
		var validation *services.ValidationError
		if !isAPI(r) && errors.As(e, &validation) && (action == "create" || action == "update") {
			c.renderForm(w, r, a, cmd, validation.Fields, 422)
			return
		}
		c.libraryFailure(w, r, e)
		return
	}
	if isAPI(r) {
		status := 200
		if action == "create" {
			status = 201
		}
		c.JSON(w, status, map[string]any{"document_ids": ids})
		return
	}
	c.Redirect(w, r, fmt.Sprintf("/documents/%d", ids[0]), 303)
}
func (c *DocumentLibraryController) File(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	if _, err := url.ParseQuery(r.URL.RawQuery); err != nil {
		c.libraryFailure(w, r, services.ErrInvalidFilter)
		return
	}
	var version int64
	if raw := r.URL.Query().Get("version"); raw != "" {
		v, e := strconv.ParseInt(raw, 10, 64)
		if e != nil || v <= 0 {
			c.libraryFailure(w, r, services.ErrInvalidFilter)
			return
		}
		version = v
	}
	asset, f, info, e := c.library.File(r.Context(), a, libraryDocumentID(r), version)
	if e != nil {
		c.libraryFailure(w, r, e)
		return
	}
	defer f.Close()
	disposition := "attachment"
	if strings.HasSuffix(r.URL.Path, "/preview") && (info.MIME == "application/pdf" || info.MIME == "image/png" || info.MIME == "image/jpeg") {
		disposition = "inline"
	}
	w.Header().Set("Content-Type", info.MIME)
	w.Header().Set("Content-Disposition", mime.FormatMediaType(disposition, map[string]string{"filename": asset.Name}))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "sandbox; default-src 'none'")
	http.ServeContent(w, r, asset.Name, info.Modified, f)
}

func libraryDocumentID(r *http.Request) int64 {
	if r.PathValue("documentID") == "" {
		return 0
	}
	id, e := strconv.ParseInt(r.PathValue("documentID"), 10, 64)
	if e != nil || id <= 0 {
		return -1
	}
	return id
}
func (c *DocumentLibraryController) libraryFailure(w http.ResponseWriter, r *http.Request, e error) {
	var v *services.ValidationError
	if errors.As(e, &v) {
		if isAPI(r) {
			c.JSON(w, 422, map[string]any{"error": "Review the document settings.", "fields": v.Fields})
		} else {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(422)
			c.Render(w, r, pages.WorkspaceErrorPage(422, "Review the document settings: "+fmt.Sprint(v.Fields)))
		}
		return
	}
	c.failure(w, r, e)
}

func (c *DocumentLibraryController) Owners(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, true)
	if !ok {
		return
	}
	q, e := url.ParseQuery(r.URL.RawQuery)
	if e != nil {
		c.libraryFailure(w, r, services.ErrInvalidFilter)
		return
	}
	out, e := c.library.Owners(r.Context(), a, q.Get("owner"), q.Get("q"))
	if e != nil {
		c.libraryFailure(w, r, e)
		return
	}
	c.JSON(w, 200, map[string]any{"data": out})
}
