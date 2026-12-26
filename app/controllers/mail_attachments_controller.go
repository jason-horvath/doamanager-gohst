package controllers

import (
	"bytes"
	"fmt"
	"gohst/app/maildelivery"
	"gohst/app/services"
	"gohst/views/pages"
	"mime"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"time"
)

func mailAttachmentsURL(c, id int64) string {
	return fmt.Sprintf("/campaigns/%d/email-queue/delivery/%d/attachments", c, id)
}
func (c *ConfirmationMailController) attachmentPage(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	q := maildelivery.AttachmentQuery{Query: r.URL.Query().Get("q")}
	for _, pair := range []struct {
		k string
		p *int
	}{{"page", &q.Page}, {"history_page", &q.HistoryPage}} {
		if value := r.URL.Query().Get(pair.k); value != "" {
			n, e := strconv.Atoi(value)
			if e != nil {
				mailOperationFailure(c.AppController, w, r, services.ErrInvalidFilter)
				return
			}
			*pair.p = n
		}
	}
	p, e := c.mail.AttachmentPage(r.Context(), a, pathID(r), deliveryID(r), q)
	if e != nil {
		mailOperationFailure(c.AppController, w, r, e)
		return
	}
	if isAPI(r) {
		c.JSON(w, 200, map[string]any{"data": p})
		return
	}
	p.RequestKey = commercialKey()
	c.Render(w, r, pages.MailAttachmentsPage(p, r.URL.Query().Get("message")))
}
func (c *ConfirmationMailController) attachmentSave(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	var cmd maildelivery.AttachmentCommand
	var e error
	if isAPI(r) {
		e = decodeChanges(r, &cmd)
	} else {
		e = r.ParseForm()
		cmd.RequestKey = r.Form.Get("request_key")
		cmd.Reason = r.Form.Get("reason")
		cmd.Acknowledged = r.Form.Get("acknowledged") == "1"
		cmd.Revision, e = strconv.ParseInt(r.Form.Get("revision"), 10, 64)
		positions := map[int]int64{}
		order := map[int64]int{}
		for i, value := range r.Form["file"] {
			f := maildelivery.Attachment{}
			f.FileID, e = strconv.ParseInt(value, 10, 64)
			if e != nil {
				break
			}
			f.LinkID, e = strconv.ParseInt(r.Form.Get("link_"+value), 10, 64)
			if e != nil {
				break
			}
			f.DocumentRevision, e = strconv.ParseInt(r.Form.Get("revision_"+value), 10, 64)
			if e != nil {
				break
			}
			f.LinkProof = r.Form.Get("proof_" + value)
			position := i + 1
			if raw := r.Form.Get("order_" + value); raw != "" {
				position, e = strconv.Atoi(raw)
				if e != nil {
					break
				}
			}
			if position < 1 || position > 5 || positions[position] != 0 {
				e = services.ErrInvalidFilter
				break
			}
			positions[position] = f.FileID
			order[f.FileID] = position
			cmd.Files = append(cmd.Files, f)
		}
		sort.SliceStable(cmd.Files, func(i, j int) bool { return order[cmd.Files[i].FileID] < order[cmd.Files[j].FileID] })
	}
	if e != nil {
		mailOperationFailure(c.AppController, w, r, services.ErrInvalidFilter)
		return
	}
	revision, e := c.mail.SaveAttachments(r.Context(), a, pathID(r), deliveryID(r), cmd)
	if e != nil {
		mailOperationFailure(c.AppController, w, r, e)
		return
	}
	if isAPI(r) {
		c.JSON(w, 200, map[string]any{"data": map[string]any{"revision": revision}})
		return
	}
	c.Redirect(w, r, mailAttachmentsURL(pathID(r), deliveryID(r))+"?message="+url.QueryEscape("Attachment selection saved. Review and approve delivery from the email detail."), 303)
}
func (c *ConfirmationMailController) attachmentUpload(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	if e := r.ParseMultipartForm(512 << 10); e != nil {
		mailOperationFailure(c.AppController, w, r, services.ErrInvalidFilter)
		return
	}
	if r.MultipartForm != nil {
		defer r.MultipartForm.RemoveAll()
	}
	file, header, e := r.FormFile("file")
	if e != nil {
		mailOperationFailure(c.AppController, w, r, services.ErrInvalidFilter)
		return
	}
	defer file.Close()
	d, e := c.mail.UploadAttachment(r.Context(), a, pathID(r), deliveryID(r), r.FormValue("request_key"), r.FormValue("title"), r.FormValue("acknowledged") == "1", header.Filename, file)
	if e != nil {
		mailOperationFailure(c.AppController, w, r, e)
		return
	}
	if isAPI(r) {
		c.JSON(w, 200, map[string]any{"data": d})
		return
	}
	c.Redirect(w, r, mailAttachmentsURL(pathID(r), deliveryID(r))+"?message="+url.QueryEscape("Upload saved in campaign documents. Select the exact file below, then review delivery."), 303)
}
func (c *ConfirmationMailController) attachmentDownload(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	id, e := strconv.ParseInt(r.PathValue("fileID"), 10, 64)
	if e != nil || id < 1 {
		mailOperationFailure(c.AppController, w, r, services.ErrNotFound)
		return
	}
	f, data, e := c.mail.CapturedAttachment(r.Context(), a, pathID(r), deliveryID(r), id)
	if e != nil {
		mailOperationFailure(c.AppController, w, r, e)
		return
	}
	w.Header().Set("Content-Type", f.MIME)
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": f.Name}))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeContent(w, r, f.Name, time.Time{}, bytes.NewReader(data))
}
