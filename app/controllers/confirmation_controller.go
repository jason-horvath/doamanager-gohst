package controllers

import (
	"encoding/json"
	"errors"
	"fmt"
	"gohst/app/confirmation"
	"gohst/app/models"
	"gohst/app/services"
	"gohst/internal/middleware"
	"gohst/internal/session"
	"gohst/views/pages"
	"net/http"
	"strconv"
	"strings"
)

type ConfirmationController struct {
	*AppController
	accounts      *services.AccountService
	confirmations *services.ConfirmationService
	documents     *services.DocumentService
	portal        bool
}

func NewConfirmationController(a *services.AccountService, s *services.ConfirmationService, d *services.DocumentService, portal bool) *ConfirmationController {
	c := &ConfirmationController{NewAppController(), a, s, d, portal}
	if portal {
		c.View.SetLayout("layouts/portal")
	} else {
		c.SetWorkspaceLayout()
	}
	return c
}
func (c *ConfirmationController) RegisterRoutes() http.Handler {
	mux := http.NewServeMux()
	for _, prefix := range []string{"", "/api/v1"} {
		if c.portal {
			mux.HandleFunc("GET "+prefix+"/portal/companies/{companyID}/confirmations", c.tasks)
		}
		base := prefix + "/campaigns/{id}/confirmations"
		if c.portal {
			base = prefix + "/portal/companies/{companyID}/campaigns/{id}/confirmations"
		}
		mux.HandleFunc("GET "+base, c.page)
		mux.HandleFunc("POST "+base+"/commands", c.command)
		if c.portal {
			mux.HandleFunc("POST "+base+"/specifications", c.upload)
		}
	}
	return middleware.Chain(mux, session.SM.SessionMiddleware, middleware.MaxBodySize(17<<20), middleware.CSRF, middleware.NoCacheHeaders)
}
func (c *ConfirmationController) actor(w http.ResponseWriter, r *http.Request) (models.StaffProfile, bool) {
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
func (c *ConfirmationController) query(r *http.Request) (confirmation.Query, error) {
	q := confirmation.Query{Kind: r.URL.Query().Get("kind"), State: r.URL.Query().Get("state"), Search: r.URL.Query().Get("q"), Page: 1, HistoryPage: 1}
	if q.Kind == "" {
		q.Kind = "hold"
	}
	if q.State == "" {
		q.State = "all"
	}
	for _, field := range []struct {
		key  string
		dest *int64
	}{{"vendor", &q.CompanyID}, {"respondent", &q.RespondentID}} {
		if s := r.URL.Query().Get(field.key); s != "" {
			v, e := strconv.ParseInt(s, 10, 64)
			if e != nil {
				return q, services.ErrInvalidFilter
			}
			*field.dest = v
		}
	}
	if c.portal {
		v, e := strconv.ParseInt(r.PathValue("companyID"), 10, 64)
		if e != nil || v <= 0 {
			return q, services.ErrNotFound
		}
		q.CompanyID = v
	}
	if s := r.URL.Query().Get("page"); s != "" {
		v, e := strconv.Atoi(s)
		if e != nil {
			return q, services.ErrInvalidFilter
		}
		q.Page = v
	}
	if raw := r.URL.Query().Get("history_page"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil {
			return q, services.ErrInvalidFilter
		}
		q.HistoryPage = n
	}
	return q, nil
}
func (c *ConfirmationController) page(w http.ResponseWriter, r *http.Request) {
	a, ok := c.actor(w, r)
	if !ok {
		return
	}
	q, e := c.query(r)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	d, e := c.confirmations.Workspace(r.Context(), a, pathID(r), q)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	if isAPI(r) {
		c.JSON(w, 200, map[string]any{"data": d})
		return
	}
	action := "request"
	if c.portal {
		action = "respond"
	}
	cmd := confirmation.Command{Action: action, Kind: d.Query.Kind, Proof: d.Proof, RequestKey: commercialKey()}
	c.Render(w, r, pages.ConfirmationPage(d, cmd, nil))
}
func (c *ConfirmationController) command(w http.ResponseWriter, r *http.Request) {
	a, ok := c.actor(w, r)
	if !ok {
		return
	}
	q, e := c.query(r)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	var cmd confirmation.Command
	if isAPI(r) {
		d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<20))
		d.DisallowUnknownFields()
		e = d.Decode(&cmd)
	} else {
		e = r.ParseForm()
		if e == nil {
			cmd, e = confirmationForm(r)
		}
	}
	if e != nil {
		c.failure(w, r, services.ErrInvalidFilter)
		return
	}
	q.Kind = cmd.Kind
	result, e := c.confirmations.Command(r.Context(), a, pathID(r), q.CompanyID, cmd)
	if e != nil {
		var invalid *services.ValidationError
		status := http.StatusUnprocessableEntity
		fields := map[string]string{}
		if errors.As(e, &invalid) {
			fields = invalid.Fields
		} else if errors.Is(e, services.ErrConflict) {
			status = 409
			fields["_form"] = "The question or responses changed. Your entries are retained; reload and review current rows before submitting."
		} else {
			c.failure(w, r, e)
			return
		}
		if isAPI(r) {
			c.JSON(w, status, map[string]any{"errors": fields})
			return
		}
		d, err := c.confirmations.Workspace(r.Context(), a, pathID(r), q)
		if err != nil {
			c.failure(w, r, err)
			return
		}
		cmd.ReviewToken = ""
		w.WriteHeader(status)
		c.Render(w, r, pages.ConfirmationPage(d, cmd, fields))
		return
	}
	if isAPI(r) {
		c.JSON(w, 200, map[string]any{"data": result})
		return
	}
	if result.Review != nil {
		d, err := c.confirmations.Workspace(r.Context(), a, pathID(r), q)
		if err != nil {
			c.failure(w, r, err)
			return
		}
		d.Review = result.Review
		cmd.ReviewToken = result.Review.Token
		c.Render(w, r, pages.ConfirmationPage(d, cmd, nil))
		return
	}
	c.Redirect(w, r, confirmationPageURL(pathID(r), q.CompanyID, c.portal)+"?kind="+cmd.Kind+"&vendor="+strconv.FormatInt(q.CompanyID, 10), http.StatusSeeOther)
}
func confirmationPageURL(id, v int64, portal bool) string {
	if portal {
		return fmt.Sprintf("/portal/companies/%d/campaigns/%d/confirmations", v, id)
	}
	return fmt.Sprintf("/campaigns/%d/confirmations", id)
}
func confirmationForm(r *http.Request) (confirmation.Command, error) {
	c := confirmation.Command{Action: r.FormValue("action"), Kind: r.FormValue("kind"), Proof: r.FormValue("proof"), ReviewToken: r.FormValue("review_token"), RequestKey: r.FormValue("request_key"), Reason: r.FormValue("reason"), Message: r.FormValue("message"), Subject: r.FormValue("subject"), ResponseDue: r.FormValue("response_due"), HoldUntil: r.FormValue("hold_until"), Acknowledged: r.FormValue("acknowledged") == "1", Certified: r.FormValue("certified") == "1", Preview: r.FormValue("intent") == "preview"}
	for _, selected := range r.Form["selected"] {
		id, e := strconv.ParseInt(selected, 10, 64)
		if e != nil {
			return c, e
		}
		var t confirmation.Target
		if e = json.Unmarshal([]byte(r.FormValue("target_"+selected)), &t); e != nil || t.ID != id {
			return c, services.ErrInvalidFilter
		}
		c.Targets = append(c.Targets, t)
		if c.Action == "respond" || c.Action == "details" {
			answer := confirmation.Answer{TargetID: id, Revision: t.Revision, Generation: t.Generation, State: r.FormValue("answer_" + selected + "_state"), Reason: r.FormValue("answer_" + selected + "_reason"), BackupUntil: r.FormValue("answer_" + selected + "_backup")}
			for _, f := range []struct {
				key string
				p   *int64
			}{{"pixel_width", &answer.PixelWidth}, {"pixel_height", &answer.PixelHeight}, {"bleed_width", &answer.BleedWidth}, {"bleed_height", &answer.BleedHeight}, {"ship_to_id", &answer.ShipToID}, {"spec_document_id", &answer.SpecDocumentID}} {
				raw := strings.TrimSpace(r.FormValue("answer_" + selected + "_" + f.key))
				if raw == "" {
					continue
				}
				n, e := strconv.ParseInt(raw, 10, 64)
				if e != nil {
					return c, e
				}
				*f.p = n
			}
			c.Answers = append(c.Answers, answer)
		}
	}
	for _, raw := range r.Form["contacts"] {
		id, e := strconv.ParseInt(raw, 10, 64)
		if e != nil {
			return c, e
		}
		c.Contacts = append(c.Contacts, id)
	}
	if c.Action == "address" {
		c.Address = &confirmation.Address{Name: r.FormValue("address_name"), Address: r.FormValue("address_address"), City: r.FormValue("address_city"), State: r.FormValue("address_state"), ZIP: r.FormValue("address_zip")}
	}
	return c, nil
}
func (c *ConfirmationController) upload(w http.ResponseWriter, r *http.Request) {
	a, ok := c.actor(w, r)
	if !ok {
		return
	}
	q, e := c.query(r)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	if c.documents == nil {
		c.failure(w, r, services.ErrNotFound)
		return
	}
	if _, e = c.confirmations.Workspace(r.Context(), a, pathID(r), q); e != nil {
		c.failure(w, r, e)
		return
	}
	if e = r.ParseMultipartForm(1 << 20); e != nil {
		c.failure(w, r, services.ErrInvalidFilter)
		return
	}
	defer r.MultipartForm.RemoveAll()
	file, header, e := r.FormFile("specification")
	if e != nil {
		c.failure(w, r, services.ErrInvalidFilter)
		return
	}
	defer file.Close()
	if header.Size > 16<<20 {
		c.failure(w, r, services.ErrInvalidFilter)
		return
	}
	sample := make([]byte, 512)
	n, readErr := file.Read(sample)
	if readErr != nil && n == 0 {
		c.failure(w, r, services.ErrInvalidFilter)
		return
	}
	mime := http.DetectContentType(sample[:n])
	if mime != "application/pdf" && mime != "image/jpeg" && mime != "image/png" {
		c.failure(w, r, services.ErrInvalidFilter)
		return
	}
	if _, err := file.Seek(0, 0); err != nil {
		c.failure(w, r, err)
		return
	}
	_, e = c.documents.Change(r.Context(), a, pathID(r), q.CompanyID, 0, "create", models.DocumentChange{RequestKey: r.FormValue("request_key"), Title: r.FormValue("title")}, header.Filename, file)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	c.Redirect(w, r, confirmationPageURL(pathID(r), q.CompanyID, true)+"?kind="+q.Kind, http.StatusSeeOther)
}

func (c *ConfirmationController) tasks(w http.ResponseWriter, r *http.Request) {
	a, ok := c.actor(w, r)
	if !ok {
		return
	}
	q, e := c.query(r)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	tasks, e := c.confirmations.Tasks(r.Context(), a, q.CompanyID, q.Page)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	more := len(tasks) > 25
	if more {
		tasks = tasks[:25]
	}
	if isAPI(r) {
		c.JSON(w, 200, map[string]any{"data": tasks, "has_more": more})
		return
	}
	c.Render(w, r, pages.ConfirmationTasksPage(q.CompanyID, tasks, q.Page, more))
}
