package controllers

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"gohst/app/models"
	"gohst/app/services"
	"gohst/internal/middleware"
	"gohst/internal/ratelimit"
	"gohst/internal/session"
	"gohst/views/pages"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"
)

type CampaignDocumentController struct {
	*AppController
	accounts  *services.AccountService
	documents *services.DocumentService
	portal    bool
}

func NewCampaignDocumentController(a *services.AccountService, d *services.DocumentService, portal bool) *CampaignDocumentController {
	c := &CampaignDocumentController{NewAppController(), a, d, portal}
	if portal {
		c.View.SetLayout("layouts/portal")
	} else {
		c.SetWorkspaceLayout()
	}
	return c
}
func (c *CampaignDocumentController) RegisterRoutes() http.Handler {
	mux := http.NewServeMux()
	for _, prefix := range []string{"", "/api/v1"} {
		base := prefix + "/campaigns/{id}/documents"
		if c.portal {
			base = prefix + "/portal/companies/{companyID}/campaigns/{id}/documents"
		}
		mux.HandleFunc("GET "+base, c.Index)
		mux.HandleFunc("POST "+base, func(w http.ResponseWriter, r *http.Request) { c.change(w, r, "create") })
		mux.HandleFunc("GET "+base+"/new", c.Form)
		mux.HandleFunc("GET "+base+"/{documentID}", c.Detail)
		mux.HandleFunc("GET "+base+"/{documentID}/download", c.Download)
		mux.HandleFunc("GET "+base+"/{documentID}/preview", c.Download)
		if !c.portal {
			mux.HandleFunc("GET "+base+"/proposal", c.Included)
			mux.HandleFunc("GET "+base+"/proposal.zip", c.Package)
			mux.HandleFunc("GET "+base+"/{documentID}/edit", c.Form)
			mux.HandleFunc("POST "+base+"/{documentID}/edit", func(w http.ResponseWriter, r *http.Request) { c.change(w, r, "update") })
			mux.HandleFunc("PATCH "+base+"/{documentID}", func(w http.ResponseWriter, r *http.Request) { c.change(w, r, "update") })
			mux.HandleFunc("GET "+base+"/{documentID}/source", c.Source)
			for _, action := range []string{"remove", "restore", "attach-contract", "link-campaign"} {
				act := action
				mux.HandleFunc("GET "+base+"/{documentID}/"+act, func(w http.ResponseWriter, r *http.Request) { c.Confirm(w, r, act) })
				mux.HandleFunc("POST "+base+"/{documentID}/"+act, func(w http.ResponseWriter, r *http.Request) { c.change(w, r, act) })
			}
		}
	}
	cleanup := func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			defer func() {
				if r.MultipartForm != nil {
					_ = r.MultipartForm.RemoveAll()
				}
			}()
			next.ServeHTTP(w, r)
		})
	}
	limiter := ratelimit.NewAPIDefaultLimiter(ratelimit.NewStore())
	mutations := func(next http.Handler) http.Handler {
		limited := limiter.Middleware(next)
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodPost || r.Method == http.MethodPatch {
				limited.ServeHTTP(w, r)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
	return middleware.Chain(mux, session.SM.SessionMiddleware, middleware.MaxBodySize(34<<20), cleanup, mutations, middleware.CSRF, middleware.NoCacheHeaders)
}
func (c *CampaignDocumentController) actor(w http.ResponseWriter, r *http.Request) (models.StaffProfile, bool) {
	if !c.portal {
		return c.staff(w, r, c.accounts, isAPI(r))
	}
	a, ok := c.signedIn(w, r, c.accounts, isAPI(r))
	if ok && a.Role != "vendor" {
		c.failure(w, r, services.ErrForbidden)
		return a, false
	}
	return a, ok
}
func (c *CampaignDocumentController) company(r *http.Request) int64 {
	if c.portal {
		return companyPathID(r)
	}
	return 0
}
func documentPathID(r *http.Request) int64 {
	n, _ := strconv.ParseInt(r.PathValue("documentID"), 10, 64)
	return n
}
func documentNonce() (string, error) {
	var k [24]byte
	_, e := rand.Read(k[:])
	return hex.EncodeToString(k[:]), e
}
func (c *CampaignDocumentController) url(r *http.Request) string {
	return pages.DocumentsURL(pathID(r), c.company(r))
}
func (c *CampaignDocumentController) Index(w http.ResponseWriter, r *http.Request) {
	a, ok := c.actor(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	f := models.DocumentFilter{Query: q.Get("q"), State: q.Get("state"), Sort: q.Get("sort"), Scope: q.Get("scope"), Included: q.Get("included")}
	var e error
	f.Page, f.PageSize, e = campaignPageQuery(r)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	for k, target := range map[string]*int64{"type_id": &f.TypeID, "company_id": &f.CompanyID} {
		if q.Get(k) != "" {
			*target, e = strconv.ParseInt(q.Get(k), 10, 64)
			if e != nil {
				c.failure(w, r, services.ErrInvalidFilter)
				return
			}
		}
	}
	d, e := c.documents.List(r.Context(), a, pathID(r), c.company(r), f)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	if isAPI(r) {
		c.JSON(w, 200, map[string]any{"data": d})
		return
	}
	c.Render(w, r, pages.CampaignDocumentsPage(d))
}
func (c *CampaignDocumentController) Detail(w http.ResponseWriter, r *http.Request) {
	a, ok := c.actor(w, r)
	if !ok {
		return
	}
	page, _, e := campaignPageQuery(r)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	if page == 0 {
		page = 1
	}
	d, e := c.documents.Detail(r.Context(), a, pathID(r), c.company(r), documentPathID(r), page)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	if isAPI(r) {
		c.JSON(w, 200, map[string]any{"data": d})
		return
	}
	c.Render(w, r, pages.CampaignDocumentPage(d))
}
func (c *CampaignDocumentController) Form(w http.ResponseWriter, r *http.Request) {
	a, ok := c.actor(w, r)
	if !ok {
		return
	}
	c.renderForm(w, r, a, models.DocumentChange{}, nil, 0)
}
func (c *CampaignDocumentController) formData(r *http.Request, a models.StaffProfile) (models.CampaignDocuments, error) {
	if documentPathID(r) > 0 {
		return c.documents.Detail(r.Context(), a, pathID(r), c.company(r), documentPathID(r), 1)
	}
	return c.documents.List(r.Context(), a, pathID(r), c.company(r), models.DocumentFilter{})
}
func (c *CampaignDocumentController) renderForm(w http.ResponseWriter, r *http.Request, a models.StaffProfile, change models.DocumentChange, problems map[string]string, status int) {
	d, e := c.formData(r, a)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	if !d.CanUpload || d.Detail.Deleted || d.Detail.LinkDeleted {
		c.failure(w, r, services.ErrDeleted)
		return
	}
	if status == 0 && d.Detail.ID > 0 {
		v := d.Detail
		change = models.DocumentChange{Revision: v.Revision, Title: v.Value("title"), TypeID: documentInt(v.Value("documentTypeId")), CompanyID: documentInt(v.Value("companyId")), Include: v.Value("includeInProposal") == "1", Position: documentInt(v.Value("documentLocation"))}
	}
	if change.RequestKey == "" {
		change.RequestKey, e = documentNonce()
		if e != nil {
			c.failure(w, r, e)
			return
		}
	}
	if status > 0 {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(status)
	}
	c.Render(w, r, pages.CampaignDocumentFormPage(d, change, problems))
}
func documentInt(s string) int64 { n, _ := strconv.ParseInt(s, 10, 64); return n }
func (c *CampaignDocumentController) Confirm(w http.ResponseWriter, r *http.Request, action string) {
	a, ok := c.actor(w, r)
	if !ok {
		return
	}
	d, e := c.formData(r, a)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	key, e := documentNonce()
	if e != nil {
		c.failure(w, r, e)
		return
	}
	c.Render(w, r, pages.CampaignDocumentConfirmPage(d, action, key, nil))
}
func (c *CampaignDocumentController) change(w http.ResponseWriter, r *http.Request, action string) {
	a, ok := c.actor(w, r)
	if !ok {
		return
	}
	var change models.DocumentChange
	var body io.Reader
	var uploads []services.DocumentUpload
	var name string
	if strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		if decodeChanges(r, &change) != nil {
			c.failure(w, r, services.ErrInvalidFilter)
			return
		}
	} else {
		if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data") {
			if r.ParseMultipartForm(2<<20) != nil {
				c.failure(w, r, services.ErrInvalidFilter)
				return
			}
		} else if r.ParseForm() != nil {
			c.failure(w, r, services.ErrInvalidFilter)
			return
		}
		change.RequestKey = r.FormValue("request_key")
		change.Title = r.FormValue("title")
		change.Include = r.FormValue("include_in_proposal") == "1"
		change.SharedConsent = r.FormValue("shared_consent") == "1"
		for key, target := range map[string]*int64{"revision": &change.Revision, "type_id": &change.TypeID, "company_id": &change.CompanyID, "position": &change.Position, "party_id": &change.PartyID} {
			if raw := r.FormValue(key); raw != "" {
				n, e := strconv.ParseInt(raw, 10, 64)
				if e != nil {
					c.failure(w, r, services.ErrInvalidFilter)
					return
				}
				*target = n
			}
		}
		if r.MultipartForm != nil {
			for k, files := range r.MultipartForm.File {
				if k != "document" || len(files) > 20 || (action != "create" && len(files) != 1) {
					c.failure(w, r, services.ErrInvalidFilter)
					return
				}
			}
			if headers := r.MultipartForm.File["document"]; len(headers) > 1 {
				for i, h := range headers {
					f, e := h.Open()
					if e != nil {
						c.failure(w, r, services.ErrInvalidFilter)
						return
					}
					defer f.Close()
					uploads = append(uploads, services.DocumentUpload{Name: h.Filename, Title: r.FormValue(fmt.Sprintf("document_title_%d", i)), Body: f})
				}
			}
			file, header, e := r.FormFile("document")
			if e == nil {
				defer file.Close()
				body = file
				name = header.Filename
			} else if e != http.ErrMissingFile {
				c.failure(w, r, services.ErrInvalidFilter)
				return
			}
		}
	}
	var d models.CampaignDocument
	var e error
	if len(uploads) > 1 {
		var batch []models.CampaignDocument
		batch, e = c.documents.UploadBatch(r.Context(), a, pathID(r), c.company(r), change, uploads)
		if e == nil {
			d = batch[0]
		}
	} else {
		d, e = c.documents.Change(r.Context(), a, pathID(r), c.company(r), documentPathID(r), action, change, name, body)
	}
	if e != nil {
		var invalid *services.ValidationError
		fields := map[string]string{}
		status := 422
		if errors.As(e, &invalid) {
			fields = invalid.Fields
		} else if errors.Is(e, services.ErrConflict) {
			status = 409
			fields["_form"] = "This document changed. Your entries are kept below; reload the current version before saving again."
		} else {
			c.failure(w, r, e)
			return
		}
		if isAPI(r) {
			c.JSON(w, status, map[string]any{"error": "Check the document settings.", "fields": fields})
			return
		}
		if action == "create" || action == "update" {
			if body != nil {
				fields["document"] = "Select the file again before saving."
			}
			c.renderForm(w, r, a, change, fields, status)
		} else {
			data, err := c.formData(r, a)
			if err != nil {
				c.failure(w, r, err)
				return
			}
			w.WriteHeader(status)
			c.Render(w, r, pages.CampaignDocumentConfirmPage(data, action, change.RequestKey, fields))
		}
		return
	}
	if isAPI(r) {
		status := 200
		if action == "create" {
			status = 201
		}
		c.JSON(w, status, map[string]any{"data": d})
		return
	}
	session.FromContext(r.Context()).SetFlash("success", map[string]string{"create": "Document uploaded.", "update": "Document saved. Earlier files remain in history.", "remove": "Campaign association removed. Other owners and file history are preserved.", "restore": "Campaign association restored.", "attach-contract": "This file version was copied into contract preparation.", "link-campaign": "The vendor upload is now also a campaign document."}[action])
	target := fmt.Sprintf("%s/%d", c.url(r), d.ID)
	if action == "attach-contract" {
		target = fmt.Sprintf("/campaigns/%d/contracts?party_id=%d", pathID(r), change.PartyID)
	}
	c.Redirect(w, r, target, http.StatusSeeOther)
}
func (c *CampaignDocumentController) Download(w http.ResponseWriter, r *http.Request) {
	a, ok := c.actor(w, r)
	if !ok {
		return
	}
	version := int64(0)
	var e error
	if raw := r.URL.Query().Get("version"); raw != "" {
		version, e = strconv.ParseInt(raw, 10, 64)
		if e != nil || version <= 0 {
			c.failure(w, r, services.ErrInvalidFilter)
			return
		}
	}
	v, f, info, e := c.documents.File(r.Context(), a, pathID(r), c.company(r), documentPathID(r), version)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	defer f.Close()
	disposition := "attachment"
	if strings.HasSuffix(r.URL.Path, "/preview") && (info.MIME == "application/pdf" || strings.HasPrefix(info.MIME, "image/") && info.MIME != "image/svg+xml") {
		disposition = "inline"
	}
	w.Header().Set("Content-Type", info.MIME)
	w.Header().Set("Content-Disposition", mime.FormatMediaType(disposition, map[string]string{"filename": v.Name}))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "sandbox; default-src 'none'")
	http.ServeContent(w, r, v.Name, info.Modified, f)
}
func (c *CampaignDocumentController) Source(w http.ResponseWriter, r *http.Request) {
	a, ok := c.actor(w, r)
	if !ok {
		return
	}
	d, e := c.documents.Detail(r.Context(), a, pathID(r), 0, documentPathID(r), 1)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	c.JSON(w, 200, map[string]any{"data": d.Detail.Data, "owners": d.Links})
}
func (c *CampaignDocumentController) Included(w http.ResponseWriter, r *http.Request) {
	a, ok := c.actor(w, r)
	if !ok {
		return
	}
	docs, e := c.documents.Included(r.Context(), a, pathID(r))
	if e != nil {
		c.failure(w, r, e)
		return
	}
	if isAPI(r) {
		c.JSON(w, 200, map[string]any{"data": docs})
		return
	}
	d, e := c.documents.List(r.Context(), a, pathID(r), 0, models.DocumentFilter{Included: "yes", PageSize: 100})
	if e != nil {
		c.failure(w, r, e)
		return
	}
	d.Items = docs
	d.Total = int64(len(docs))
	c.Render(w, r, pages.CampaignDocumentPackagePage(d, nil))
}
func (c *CampaignDocumentController) Package(w http.ResponseWriter, r *http.Request) {
	a, ok := c.actor(w, r)
	if !ok {
		return
	}
	payload, e := c.documents.Package(r.Context(), a, pathID(r))
	if e != nil {
		var invalid *services.ValidationError
		if errors.As(e, &invalid) {
			if isAPI(r) {
				c.JSON(w, 422, map[string]any{"fields": invalid.Fields})
				return
			}
			d, err := c.documents.List(r.Context(), a, pathID(r), 0, models.DocumentFilter{Included: "yes", PageSize: 100})
			if err != nil {
				c.failure(w, r, err)
				return
			}
			w.WriteHeader(422)
			c.Render(w, r, pages.CampaignDocumentPackagePage(d, invalid.Fields))
			return
		}
		c.failure(w, r, e)
		return
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="campaign-%d-documents.zip"`, pathID(r)))
	w.Write(payload)
}
