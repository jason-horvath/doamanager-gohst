package controllers

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"gohst/app/models"
	"gohst/app/services"
	"gohst/internal/middleware"
	"gohst/internal/ratelimit"
	"gohst/internal/session"
	"gohst/views/pages"
	"io"
	"net/http"
	"strconv"
)

type CampaignProductionController struct {
	*AppController
	accounts   *services.AccountService
	production *services.CampaignProductionService
}

func NewCampaignProductionController(a *services.AccountService, s *services.CampaignProductionService) *CampaignProductionController {
	c := &CampaignProductionController{NewAppController(), a, s}
	c.SetWorkspaceLayout()
	return c
}
func (c *CampaignProductionController) RegisterRoutes() http.Handler {
	m := http.NewServeMux()
	limit := ratelimit.NewAPIDefaultLimiter(ratelimit.NewStore())
	for _, p := range []string{"", "/api/v1"} {
		base := p + "/campaigns/{id}/production"
		m.HandleFunc("GET "+base, c.Index)
		m.Handle("POST "+base, limit.Middleware(http.HandlerFunc(c.Apply)))
		m.HandleFunc("GET "+base+"/orders/{orderID}", c.Index)
		m.HandleFunc("GET "+base+"/orders/{orderID}/packet", c.Packet)
	}
	return middleware.Chain(m, session.SM.SessionMiddleware, middleware.MaxBodySize(3<<20), middleware.CSRF, middleware.NoCacheHeaders)
}
func (c *CampaignProductionController) readPage(r *http.Request, a models.StaffProfile) (models.ProductionPage, error) {
	page, hp, op := 1, 1, 1
	for key, target := range map[string]*int{"page": &page, "history_page": &hp, "orders_page": &op} {
		if raw := r.URL.Query().Get(key); raw != "" {
			n, e := strconv.Atoi(raw)
			if e != nil {
				return models.ProductionPage{}, services.ErrInvalidFilter
			}
			*target = n
		}
	}
	state := r.URL.Query().Get("state")
	if state == "" {
		state = "active"
	}
	return c.production.Page(r.Context(), a, pathID(r), gridPathID(r, "orderID"), r.URL.Query().Get("q"), state, page, hp, op)
}
func (c *CampaignProductionController) Index(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	d, e := c.readPage(r, a)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	if isAPI(r) {
		c.JSON(w, 200, map[string]any{"data": d})
		return
	}
	d.RequestKey = contractKey()
	c.Render(w, r, pages.CampaignProductionPage(d, nil))
}
func (c *CampaignProductionController) Apply(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	var cmd models.ProductionCommand
	if isAPI(r) {
		if decodeChanges(r, &cmd) != nil {
			c.failure(w, r, services.ErrInvalidFilter)
			return
		}
	} else {
		if e := r.ParseMultipartForm(3 << 20); e != nil && !errors.Is(e, http.ErrNotMultipart) {
			c.failure(w, r, services.ErrInvalidFilter)
			return
		}
		defer func() {
			if r.MultipartForm != nil {
				r.MultipartForm.RemoveAll()
			}
		}()
		if r.ParseForm() != nil {
			c.failure(w, r, services.ErrInvalidFilter)
			return
		}
		cmd.Action = r.PostForm.Get("action")
		cmd.RequestKey = r.PostForm.Get("request_key")
		badNumber := false
		num := func(k string) int64 {
			raw := r.PostForm.Get(k)
			if raw == "" {
				return 0
			}
			n, err := strconv.ParseInt(raw, 10, 64)
			if err != nil || n < 0 {
				badNumber = true
			}
			return n
		}
		cmd.OrderID = num("order_id")
		cmd.Revision = num("revision")
		cmd.ShippingID = num("shipping_id")
		cmd.ProviderID = r.PostForm.Get("provider_id")
		cmd.Reason = r.PostForm.Get("reason")
		cmd.Confirm = r.PostForm.Get("confirm") == "1"
		cmd.AllCurrent = cmd.Action == "shipping" && r.PostForm.Get("all_current") == "1"
		cmd.ScopeHash = r.PostForm.Get("scope_hash")
		for _, raw := range r.PostForm["line"] {
			var ref models.ProductionRef
			if json.Unmarshal([]byte(raw), &ref) != nil {
				c.failure(w, r, services.ErrInvalidFilter)
				return
			}
			cmd.Lines = append(cmd.Lines, ref)
		}
		cmd.Plan = models.ProductionPlan{PrinterID: num("printer_id"), MaterialID: num("material_id"), ShippingID: num("plan_shipping_id"), Quantity: r.PostForm.Get("quantity"), Height: r.PostForm.Get("height"), Width: r.PostForm.Get("width"), PostDate: r.PostForm.Get("post_date"), Design: r.PostForm.Get("design"), Notes: r.PostForm.Get("notes"), ShipTo: models.ProductionAddress{Name: r.PostForm.Get("ship_name"), Address: r.PostForm.Get("ship_address"), City: r.PostForm.Get("ship_city"), State: r.PostForm.Get("ship_state"), ZIP: r.PostForm.Get("ship_zip"), Email: r.PostForm.Get("ship_email"), Phone: r.PostForm.Get("ship_phone")}}
		if badNumber {
			c.productionProblem(w, r, a, cmd, map[string]string{"_form": "Use valid nonnegative numeric references for this production request."})
			return
		}
		if cmd.Action == "report" {
			file, h, e := r.FormFile("status_report")
			if e != nil || h.Size > 2<<20 {
				c.productionProblem(w, r, a, cmd, map[string]string{"_form": "Choose one JSON status report up to 2 MB."})
				return
			}
			defer file.Close()
			raw, e := io.ReadAll(io.LimitReader(file, (2<<20)+1))
			if e != nil || len(raw) > 2<<20 {
				c.productionProblem(w, r, a, cmd, map[string]string{"_form": "The status report could not be read or exceeds 2 MB."})
				return
			}
			decoder := json.NewDecoder(bytes.NewReader(raw))
			decoder.DisallowUnknownFields()
			var report models.ProductionReport
			if decoder.Decode(&report) != nil {
				c.productionProblem(w, r, a, cmd, map[string]string{"_form": "Use a valid JSON status report with the documented field names and types."})
				return
			}
			var extra any
			if decoder.Decode(&extra) != io.EOF {
				c.productionProblem(w, r, a, cmd, map[string]string{"_form": "Upload one JSON report without trailing data."})
				return
			}
			cmd.Report = &report
		}
	}
	result, e := c.production.Apply(r.Context(), a, pathID(r), cmd)
	if e != nil {
		var v *services.ValidationError
		if errors.As(e, &v) {
			c.productionProblem(w, r, a, cmd, v.Fields)
			return
		}
		c.failure(w, r, e)
		return
	}

	if isAPI(r) {
		c.JSON(w, 200, map[string]any{"data": result})
		return
	}
	to := fmt.Sprintf("/campaigns/%d/production", pathID(r))
	if result.ID > 0 {
		to += fmt.Sprintf("/orders/%d", result.ID)
	}
	session.FromContext(r.Context()).SetFlash("success", "Production changes saved.")
	c.Redirect(w, r, to, 303)
}
func (c *CampaignProductionController) Packet(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	raw, e := c.production.Packet(r.Context(), a, pathID(r), gridPathID(r, "orderID"))
	if e != nil {
		c.failure(w, r, e)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="production-order-%d.json"`, gridPathID(r, "orderID")))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Write(raw)
}

func (c *CampaignProductionController) productionProblem(w http.ResponseWriter, r *http.Request, a models.StaffProfile, cmd models.ProductionCommand, fields map[string]string) {
	if isAPI(r) {
		c.JSON(w, 422, map[string]any{"error": "Review the production request.", "fields": fields})
		return
	}
	if cmd.OrderID > 0 {
		r.SetPathValue("orderID", strconv.FormatInt(cmd.OrderID, 10))
	}
	d, e := c.readPage(r, a)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	d.RequestKey = contractKey()
	if cmd.Action == "save" && len(cmd.Lines) == 1 {
		for i := range d.Lines {
			if d.Lines[i].Key == cmd.Lines[0].Key {
				d.Lines[i].Plan = cmd.Plan
			}
		}
	}
	w.WriteHeader(422)
	c.Render(w, r, pages.CampaignProductionPage(d, fields))
}
