package controllers

import (
	"errors"
	"fmt"
	"gohst/app/grid"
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
	"time"
)

type CampaignGridController struct {
	*AppController
	accounts *services.AccountService
	grids    *services.CampaignGridService
}

func NewCampaignGridController(a *services.AccountService, g *services.CampaignGridService) *CampaignGridController {
	c := &CampaignGridController{NewAppController(), a, g}
	c.SetWorkspaceLayout()
	return c
}
func (c *CampaignGridController) RegisterRoutes() http.Handler {
	m := http.NewServeMux()
	limit := ratelimit.NewAPIDefaultLimiter(ratelimit.NewStore())
	for _, p := range []string{"", "/api/v1"} {
		base := p + "/campaigns/{id}/grids"
		m.HandleFunc("GET "+base, c.Index)
		m.HandleFunc("POST "+base+"/fields", c.SaveLayout)
		m.Handle("POST "+base, limit.Middleware(http.HandlerFunc(c.Capture)))
		m.HandleFunc("GET "+base+"/{runID}", c.Index)
		m.HandleFunc("POST "+base+"/{runID}", c.Apply)
		m.HandleFunc("GET "+base+"/{runID}/original/{which}", c.Original)
		m.HandleFunc("GET "+base+"/{runID}/jobs/{jobID}", c.Job)
		m.HandleFunc("GET "+base+"/{runID}/jobs/{jobID}/download", c.Download)
		m.HandleFunc("POST "+base+"/{runID}/jobs/{jobID}/cancel", c.Cancel)
		m.HandleFunc("POST "+base+"/{runID}/jobs/{jobID}/retry", c.Retry)
	}
	return middleware.Chain(m, session.SM.SessionMiddleware, middleware.MaxBodySize(12<<20), middleware.CSRF, middleware.NoCacheHeaders)
}
func gridPathID(r *http.Request, name string) int64 {
	id, _ := strconv.ParseInt(r.PathValue(name), 10, 64)
	return id
}
func (c *CampaignGridController) Index(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	if r.PathValue("runID") != "" && gridPathID(r, "runID") <= 0 {
		c.failure(w, r, services.ErrNotFound)
		return
	}
	hp := 1
	var e error
	if v := r.URL.Query().Get("history_page"); v != "" {
		hp, e = strconv.Atoi(v)
		if e != nil {
			c.failure(w, r, services.ErrInvalidFilter)
			return
		}
	}
	d, e := c.grids.Page(r.Context(), a, pathID(r), gridPathID(r, "runID"), hp)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	d.RequestKey = contractKey()
	if isAPI(r) {
		if d.Run != nil {
			d.Run.Source = gridPageSample(d.Run.Source)
			d.Run.Destination = gridPageSample(d.Run.Destination)
		}
		c.JSON(w, 200, map[string]any{"data": d})
		return
	}
	c.Render(w, r, pages.CampaignGridPage(d, nil))
}
func gridUpload(r *http.Request, key string, required bool) (string, []byte, error) {
	f, h, e := r.FormFile(key)
	if e == http.ErrMissingFile && !required {
		return "", nil, nil
	}
	if e != nil {
		return "", nil, services.ErrInvalidFilter
	}
	defer f.Close()
	raw, e := io.ReadAll(io.LimitReader(f, (5<<20)+1))
	if e != nil || len(raw) > 5<<20 {
		return "", nil, services.ErrInvalidFilter
	}
	return h.Filename, raw, nil
}
func (c *CampaignGridController) Capture(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	if _, e := c.grids.Page(r.Context(), a, pathID(r), 0, 1); e != nil {
		c.failure(w, r, e)
		return
	}
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(2 * time.Minute))
	if e := r.ParseMultipartForm(1 << 20); e != nil {
		c.failure(w, r, services.ErrInvalidFilter)
		return
	}
	if r.MultipartForm != nil {
		defer r.MultipartForm.RemoveAll()
	}
	kind := r.FormValue("source_kind")
	vendor, _ := strconv.ParseInt(r.FormValue("vendor_id"), 10, 64)
	sn, sb, e := gridUpload(r, "source", kind == "upload")
	if e != nil {
		c.failure(w, r, e)
		return
	}
	dn, db, e := gridUpload(r, "destination", true)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	run, e := c.grids.Capture(r.Context(), a, pathID(r), r.FormValue("request_key"), kind, vendor, sn, sb, dn, db)
	if e != nil {
		c.gridFailure(w, r, a, 0, e)
		return
	}
	if isAPI(r) {
		run.Source = gridPageSample(run.Source)
		run.Destination = gridPageSample(run.Destination)
		c.JSON(w, 201, map[string]any{"data": run})
		return
	}
	c.Redirect(w, r, fmt.Sprintf("/campaigns/%d/grids/%d", pathID(r), run.ID), 303)
}
func (c *CampaignGridController) Apply(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	id := gridPathID(r, "runID")
	var cmd models.GridCommand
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
		d, e := c.grids.Page(r.Context(), a, pathID(r), id, 1)
		if e != nil || d.Run == nil {
			c.failure(w, r, services.ErrNotFound)
			return
		}
		cmd.Action = r.FormValue("action")
		cmd.RequestKey = r.FormValue("request_key")
		cmd.Revision, _ = strconv.ParseInt(r.FormValue("revision"), 10, 64)
		cmd.TemplateID, _ = strconv.ParseInt(r.FormValue("template_id"), 10, 64)
		cmd.TemplateRevision, _ = strconv.ParseInt(r.FormValue("template_revision"), 10, 64)
		cmd.Name = r.FormValue("name")
		cmd.Settings = d.Run.Settings
		if cmd.Action == "add-columns" {
			for _, h := range strings.Split(r.FormValue("extra_columns"), "\n") {
				if h = strings.TrimSpace(h); h != "" {
					cmd.Settings.ExtraColumns = append(cmd.Settings.ExtraColumns, h)
				}
			}
		}
		if cmd.Action == "reprofile" {
			cmd.Settings.SourceSheet, _ = strconv.Atoi(r.FormValue("source_sheet"))
			cmd.Settings.DestinationSheet, _ = strconv.Atoi(r.FormValue("destination_sheet"))
		}
		if r.FormValue("mapping_form") == "1" {
			if len(d.Run.Destination.Sheets) <= cmd.Settings.DestinationSheet {
				c.failure(w, r, services.ErrInvalidFilter)
				return
			}
			cmd.Settings.Mappings = []grid.Mapping{}
			destination, _ := grid.Destination(d.Run.Destination.Sheets[cmd.Settings.DestinationSheet], cmd.Settings)
			for i, h := range destination.Headers {
				source := r.FormValue(fmt.Sprintf("source_%d", i))
				if source != "" {
					cmd.Settings.Mappings = append(cmd.Settings.Mappings, grid.Mapping{Source: source, Destination: h, Canonical: r.FormValue(fmt.Sprintf("canonical_%d", i)), Approved: r.FormValue(fmt.Sprintf("approved_%d", i)) == "1", Origin: "manual", Confidence: 1, Reason: "Reviewed by staff"})
				}
			}
			cmd.Settings.Aliases = []grid.Alias{}
			n, _ := strconv.Atoi(r.FormValue("alias_count"))
			if n < 0 || n > 1000 {
				c.failure(w, r, services.ErrInvalidFilter)
				return
			}
			for i := 0; i < n; i++ {
				field, raw, value := r.FormValue(fmt.Sprintf("alias_field_%d", i)), r.FormValue(fmt.Sprintf("alias_raw_%d", i)), r.FormValue(fmt.Sprintf("alias_value_%d", i))
				if raw != "" && field != "" {
					cmd.Settings.Aliases = append(cmd.Settings.Aliases, grid.Alias{Field: field, Raw: raw, Value: value, Approved: r.FormValue(fmt.Sprintf("alias_approved_%d", i)) == "1"})
				}
			}
		}
		if f := r.FormValue("format"); f != "" {
			cmd.Settings.Format = f
		}
	}
	out, e := c.grids.Apply(r.Context(), a, pathID(r), id, cmd)
	if e != nil {
		var validation *services.ValidationError
		if !isAPI(r) && errors.As(e, &validation) && cmd.Action == "save" {
			d, readErr := c.grids.Page(r.Context(), a, pathID(r), id, 1)
			if readErr == nil && d.Run != nil {
				d.Run.Settings = cmd.Settings
				d.RequestKey = contractKey()
				if cmd.Settings.SourceSheet >= 0 && cmd.Settings.SourceSheet < len(d.Run.Source.Sheets) && cmd.Settings.DestinationSheet >= 0 && cmd.Settings.DestinationSheet < len(d.Run.Destination.Sheets) {
					source := d.Run.Source.Sheets[cmd.Settings.SourceSheet]
					destination, _ := grid.Destination(d.Run.Destination.Sheets[cmd.Settings.DestinationSheet], cmd.Settings)
					d.Before = source.Rows[:min(20, len(source.Rows))]
					d.After, d.Warnings, _ = grid.Transform(source, destination, cmd.Settings, 20)
				}
				w.WriteHeader(422)
				c.Render(w, r, pages.CampaignGridPage(d, validation.Fields))
				return
			}
		}
		c.gridFailure(w, r, a, id, e)
		return
	}
	if isAPI(r) {
		status := 200
		if cmd.Action == "export" {
			status = 202
		}
		c.JSON(w, status, map[string]any{"id": out})
		return
	}
	c.Redirect(w, r, fmt.Sprintf("/campaigns/%d/grids/%d", pathID(r), id), 303)
}
func (c *CampaignGridController) gridFailure(w http.ResponseWriter, r *http.Request, a models.StaffProfile, id int64, e error) {
	var validation *services.ValidationError
	if isAPI(r) || !errors.As(e, &validation) {
		c.failure(w, r, e)
		return
	}
	d, err := c.grids.Page(r.Context(), a, pathID(r), id, 1)
	if err != nil {
		c.failure(w, r, e)
		return
	}
	d.RequestKey = contractKey()
	message := "This operation could not be completed. Reload and try again."
	if v, ok := e.(*services.ValidationError); ok {
		for _, s := range v.Fields {
			message = s
			break
		}
	}
	w.WriteHeader(422)
	c.Render(w, r, pages.CampaignGridPage(d, map[string]string{"grid": message}))
}
func (c *CampaignGridController) Job(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, true)
	if !ok {
		return
	}
	j, e := c.grids.Job(r.Context(), a, pathID(r), gridPathID(r, "runID"), gridPathID(r, "jobID"))
	if e != nil {
		c.failure(w, r, e)
		return
	}
	c.JSON(w, 200, map[string]any{"data": j})
}
func (c *CampaignGridController) Download(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	asset, f, info, e := c.grids.Download(r.Context(), a, pathID(r), gridPathID(r, "runID"), gridPathID(r, "jobID"))
	if e != nil {
		c.failure(w, r, e)
		return
	}
	defer f.Close()
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": asset.Name}))
	w.Header().Set("ETag", `"`+asset.Digest+`"`)
	http.ServeContent(w, r, asset.Name, info.Modified, f)
}
func (c *CampaignGridController) Original(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	name, f, info, e := c.grids.Original(r.Context(), a, pathID(r), gridPathID(r, "runID"), r.PathValue("which"))
	if e != nil {
		c.failure(w, r, e)
		return
	}
	defer f.Close()
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	http.ServeContent(w, r, name, info.Modified, f)
}
func (c *CampaignGridController) Cancel(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	e := c.grids.Cancel(r.Context(), a, pathID(r), gridPathID(r, "runID"), gridPathID(r, "jobID"))
	if e != nil {
		c.failure(w, r, e)
		return
	}
	if isAPI(r) {
		c.JSON(w, 200, map[string]string{"state": "cancelled"})
		return
	}
	c.Redirect(w, r, fmt.Sprintf("/campaigns/%d/grids/%d", pathID(r), gridPathID(r, "runID")), 303)
}

func (c *CampaignGridController) Retry(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	j, e := c.grids.Job(r.Context(), a, pathID(r), gridPathID(r, "runID"), gridPathID(r, "jobID"))
	if e != nil {
		c.failure(w, r, e)
		return
	}
	if j.State != "failed" && j.State != "cancelled" {
		c.failure(w, r, services.ErrConflict)
		return
	}
	d, e := c.grids.Page(r.Context(), a, pathID(r), j.RunID, 1)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	var cmd models.GridCommand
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
		cmd.RequestKey = r.FormValue("request_key")
	}
	cmd.Action = "export"
	cmd.Revision = d.Run.Revision
	cmd.Settings = j.Settings
	out, e := c.grids.Apply(r.Context(), a, pathID(r), j.RunID, cmd)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	if isAPI(r) {
		c.JSON(w, 202, map[string]any{"id": out})
		return
	}
	c.Redirect(w, r, fmt.Sprintf("/campaigns/%d/grids/%d", pathID(r), j.RunID), 303)
}

func (c *CampaignGridController) SaveLayout(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	var input struct {
		Fields     []grid.LayoutField `json:"fields"`
		Revision   int64              `json:"revision"`
		RequestKey string             `json:"request_key"`
	}
	if isAPI(r) {
		if decodeChanges(r, &input) != nil {
			c.failure(w, r, services.ErrInvalidFilter)
			return
		}
	} else {
		if r.ParseForm() != nil {
			c.failure(w, r, services.ErrInvalidFilter)
			return
		}
		d, e := c.grids.Page(r.Context(), a, pathID(r), 0, 1)
		if e != nil {
			c.failure(w, r, e)
			return
		}
		input.Revision, _ = strconv.ParseInt(r.FormValue("revision"), 10, 64)
		input.RequestKey = r.FormValue("request_key")
		for _, f := range d.LayoutCatalog {
			order, e := strconv.Atoi(r.FormValue("order_" + f.Key))
			if e != nil || order < 0 {
				c.gridFailure(w, r, a, 0, services.ErrInvalidFilter)
				return
			}
			if order > 0 {
				input.Fields = append(input.Fields, grid.LayoutField{Key: f.Key, Label: r.FormValue("label_" + f.Key), Order: float64(order)})
			}
		}
	}
	if e := c.grids.SaveLayout(r.Context(), a, pathID(r), input.Revision, input.RequestKey, input.Fields); e != nil {
		var validation *services.ValidationError
		if !isAPI(r) && errors.As(e, &validation) {
			d, readErr := c.grids.Page(r.Context(), a, pathID(r), 0, 1)
			if readErr == nil {
				d.Layout = input.Fields
				d.RequestKey = contractKey()
				w.WriteHeader(422)
				c.Render(w, r, pages.CampaignGridPage(d, validation.Fields))
				return
			}
		}
		c.gridFailure(w, r, a, 0, e)
		return
	}
	if isAPI(r) {
		c.JSON(w, 200, map[string]string{"state": "saved"})
		return
	}
	c.Redirect(w, r, fmt.Sprintf("/campaigns/%d/grids", pathID(r)), 303)
}

func gridPageSample(book grid.Book) grid.Book {
	book.Sheets = append([]grid.Sheet{}, book.Sheets...)
	for i := range book.Sheets {
		book.Sheets[i] = grid.Sample(book.Sheets[i], 20)
	}
	return book
}
