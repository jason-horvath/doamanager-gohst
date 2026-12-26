package controllers

import (
	"encoding/csv"
	"fmt"
	"gohst/app/mailarchive"
	"gohst/app/proposalmail"
	"gohst/app/services"
	"gohst/internal/middleware"
	"gohst/internal/session"
	"gohst/views/pages"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"time"
)

type ProposalMailController struct {
	*AppController
	accounts *services.AccountService
	queue    *services.ProposalMailService
	assets   *services.ArchiveAssetsService
}

func NewProposalMailController(a *services.AccountService, q *services.ProposalMailService) *ProposalMailController {
	c := &ProposalMailController{AppController: NewAppController(), accounts: a, queue: q}
	c.SetWorkspaceLayout()
	return c
}
func (c *ProposalMailController) WithArchiveAssets(s *services.ArchiveAssetsService) *ProposalMailController {
	c.assets = s
	return c
}
func (c *ProposalMailController) RegisterRoutes() http.Handler {
	m := http.NewServeMux()
	for _, prefix := range []string{"", "/api/v1"} {
		base := prefix + "/campaigns/{id}/email-queue"
		m.HandleFunc("GET "+base, c.page)
		m.HandleFunc("GET "+base+"/export", c.export)
		m.HandleFunc("GET "+base+"/history/{mailID}", c.archive)
		m.HandleFunc("GET "+base+"/history/{mailID}/original", c.archive)
		m.HandleFunc("GET "+base+"/history/{mailID}/preview", c.archive)
		if c.assets != nil {
			m.HandleFunc("GET "+base+"/history/{mailID}/attachments/{documentID}", c.downloadAttachment)
			m.HandleFunc("POST "+base+"/history/{mailID}/attachments/{documentID}", c.uploadAttachment)
		}
	}
	return middleware.Chain(m, session.SM.SessionMiddleware, middleware.CSRF, middleware.MaxBodySize(34<<20), middleware.NoCacheHeaders)
}
func proposalMailQuery(r *http.Request) (proposalmail.Query, error) {
	values := r.URL.Query()
	q := proposalmail.Query{Source: values.Get("source"), Purpose: values.Get("purpose"), State: values.Get("state"), View: values.Get("view"), Search: values.Get("q"), From: values.Get("from"), To: values.Get("to"), Sort: values.Get("sort"), Page: 1}
	var e error
	if value := values.Get("type_id"); value != "" {
		q.TypeID, e = strconv.ParseInt(value, 10, 64)
		if e != nil {
			return q, services.ErrInvalidFilter
		}
	}
	if value := values.Get("vendor"); value != "" {
		q.Vendor, e = strconv.ParseInt(value, 10, 64)
		if e != nil {
			return q, services.ErrInvalidFilter
		}
	}
	if value := values.Get("page"); value != "" {
		q.Page, e = strconv.Atoi(value)
		if e != nil {
			return q, services.ErrInvalidFilter
		}
	}
	return q, nil
}
func (c *ProposalMailController) page(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	q, e := proposalMailQuery(r)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	p, e := c.queue.Page(r.Context(), a, pathID(r), q, false)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	if isAPI(r) {
		c.JSON(w, 200, map[string]any{"data": p})
		return
	}
	c.Render(w, r, pages.ProposalMailPage(p))
}
func queueCSV(value string) string {
	if strings.HasPrefix(strings.TrimLeft(value, " \t\r\n"), "=") || strings.HasPrefix(strings.TrimLeft(value, " \t\r\n"), "+") || strings.HasPrefix(strings.TrimLeft(value, " \t\r\n"), "-") || strings.HasPrefix(strings.TrimLeft(value, " \t\r\n"), "@") {
		return "'" + value
	}
	return value
}
func queueDate(t *time.Time) string {
	if t == nil {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}
func (c *ProposalMailController) export(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	q, e := proposalMailQuery(r)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	p, e := c.queue.Page(r.Context(), a, pathID(r), q, true)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="proposal-email-queue.csv"`)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	out := csv.NewWriter(w)
	out.Write([]string{"Source", "Message ID", "Vendor", "Recipient", "Email", "Purpose", "Subject", "State", "Prepared UTC", "Updated UTC", "Acceptance recorded UTC", "Next attempt UTC", "Attempts", "Automatic retries remaining", "Last code", "Last stage", "Failure / outcome", "Prepared by", "Approved by", "Earlier outbox marked sent UTC"})
	for _, v := range p.Rows {
		out.Write([]string{v.Source, strconv.FormatInt(v.ID, 10), queueCSV(v.Vendor), queueCSV(v.Recipient), queueCSV(v.Email), v.Purpose, queueCSV(v.Subject), v.State, queueDate(v.PreparedAt), queueDate(v.UpdatedAt), queueDate(v.AcceptedAt), queueDate(v.NextAt), strconv.Itoa(v.Attempts), strconv.Itoa(v.Retries), queueCSV(v.Code), queueCSV(v.Stage), queueCSV(v.Error), queueCSV(v.PreparedBy), queueCSV(v.ApprovedBy), queueDate(v.EarlierSentAt)})
	}
	out.Flush()
}

func (c *ProposalMailController) archive(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	id, e := strconv.ParseInt(r.PathValue("mailID"), 10, 64)
	if e != nil {
		c.failure(w, r, services.ErrNotFound)
		return
	}
	p, e := c.queue.Archive(r.Context(), a, pathID(r), id)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	if strings.HasSuffix(r.URL.Path, "/original") {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="original-mail-record.json"`)
		w.Write(p.Original)
		return
	}
	if strings.HasSuffix(r.URL.Path, "/preview") {
		w.Header().Set("Content-Security-Policy", "sandbox; default-src 'none'; style-src 'unsafe-inline'; img-src data:; base-uri 'none'; form-action 'none'; frame-ancestors 'self'")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write([]byte(mailarchive.Preview(p.Body)))
		return
	}
	if isAPI(r) {
		c.JSON(w, 200, map[string]any{"data": p})
		return
	}
	p.CanManage = a.Role == "admin" && c.assets != nil
	p.RequestKey = commercialKey()
	c.Render(w, r, pages.MailArchivePage(p))
}

func archivePathID(r *http.Request, key string) int64 {
	v, _ := strconv.ParseInt(r.PathValue(key), 10, 64)
	return v
}
func (c *ProposalMailController) downloadAttachment(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	version := int64(0)
	if r.URL.Query().Get("version") != "" {
		var e error
		version, e = strconv.ParseInt(r.URL.Query().Get("version"), 10, 64)
		if e != nil || version < 1 {
			c.failure(w, r, services.ErrInvalidFilter)
			return
		}
	}
	f, info, e := c.assets.DownloadVersion(r.Context(), a, pathID(r), archivePathID(r, "mailID"), archivePathID(r, "documentID"), version)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	defer f.Close()
	w.Header().Set("Content-Type", info.MIME)
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": info.Name}))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeContent(w, r, info.Name, info.Modified, f)
}
func (c *ProposalMailController) uploadAttachment(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	if a.Role != "admin" {
		c.failure(w, r, services.ErrForbidden)
		return
	}
	if e := r.ParseMultipartForm(2 << 20); e != nil {
		c.failure(w, r, services.ErrInvalidFilter)
		return
	}
	if r.MultipartForm != nil {
		defer r.MultipartForm.RemoveAll()
	}
	file, header, e := r.FormFile("file")
	if e != nil {
		c.failure(w, r, services.ErrInvalidFilter)
		return
	}
	defer file.Close()
	version, _ := strconv.ParseInt(r.FormValue("version"), 10, 64)
	_, e = c.assets.Upload(r.Context(), a, pathID(r), archivePathID(r, "mailID"), archivePathID(r, "documentID"), version, r.FormValue("request_key"), r.FormValue("reason"), r.FormValue("acknowledged") == "1", header.Filename, file)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	if isAPI(r) {
		c.JSON(w, 200, map[string]string{"message": "Retained attachment version saved."})
		return
	}
	c.Redirect(w, r, fmt.Sprintf("/campaigns/%d/email-queue/history/%d", pathID(r), archivePathID(r, "mailID")), 303)
}

func (c *ProposalMailController) failure(w http.ResponseWriter, r *http.Request, e error) {
	mailOperationFailure(c.AppController, w, r, e)
}
