package controllers

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"gohst/app/commercial"
	"gohst/app/models"
	"gohst/app/services"
	"gohst/internal/middleware"
	"gohst/internal/session"
	"gohst/views/pages"
	"net/http"
	"strconv"
	"strings"
)

type CommercialController struct {
	*AppController
	accounts   *services.AccountService
	commercial *services.CommercialService
}

func NewCommercialController(a *services.AccountService, s *services.CommercialService) *CommercialController {
	c := &CommercialController{AppController: NewAppController(), accounts: a, commercial: s}
	c.SetWorkspaceLayout()
	return c
}
func (c *CommercialController) RegisterRoutes() http.Handler {
	mux := http.NewServeMux()
	for _, prefix := range []string{"", "/api/v1"} {
		for _, mode := range []string{"commercial", "lifecycle", "duplicate", "versions"} {
			m := mode
			mux.HandleFunc("GET "+prefix+"/campaigns/{id}/"+m, func(w http.ResponseWriter, r *http.Request) { c.page(w, r, m) })
		}
		mux.HandleFunc("GET "+prefix+"/campaigns/{id}/commercial/options", c.options)
		mux.HandleFunc("POST "+prefix+"/campaigns/{id}/commercial/commands", c.command)
		mux.HandleFunc("GET "+prefix+"/campaigns/{id}/versions/{number}", c.version)
		mux.HandleFunc("GET "+prefix+"/campaigns/{id}/versions/{number}/download", c.download)
	}
	return middleware.Chain(mux, session.SM.SessionMiddleware, middleware.MaxBodySize(4<<20), middleware.CSRF, middleware.NoCacheHeaders)
}
func commercialKey() string {
	b := make([]byte, 16)
	if _, e := rand.Read(b); e != nil {
		panic(e)
	}
	return hex.EncodeToString(b)
}
func commandMode(action string) string {
	switch action {
	case "duplicate":
		return "duplicate"
	case "stage", "archive", "restore":
		return "lifecycle"
	case "version":
		return "versions"
	default:
		return "commercial"
	}
}
func (c *CommercialController) page(w http.ResponseWriter, r *http.Request, mode string) {
	a, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	page := 1
	var e error
	if raw := r.URL.Query().Get("page"); raw != "" {
		page, e = strconv.Atoi(raw)
		if e != nil {
			c.failure(w, r, services.ErrInvalidFilter)
			return
		}
	}
	d, e := c.commercial.Workspace(r.Context(), a, pathID(r), page)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	if isAPI(r) {
		c.JSON(w, 200, map[string]any{"data": d})
		return
	}
	action := map[string]string{"commercial": "edit", "lifecycle": "stage", "duplicate": "duplicate", "versions": "version"}[mode]
	if op := r.URL.Query().Get("op"); mode == "lifecycle" && (op == "archive" || op == "restore") {
		action = op
	}
	cmd := commercial.Command{Action: action, RequestKey: commercialKey(), Revision: d.Revision, Proof: d.Proof, Fields: map[string]string{}, PeriodPolicy: "recalculate", Copy: commercial.DefaultCopy()}
	if mode == "duplicate" {
		d.Fields = commercial.DuplicateDefaults(d.Fields)
	}
	c.Render(w, r, pages.CommercialPage(d, mode, cmd, nil, page))
}
func (c *CommercialController) options(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, true)
	if !ok {
		return
	}
	owner := int64(0)
	var e error
	if raw := r.URL.Query().Get("owner_id"); raw != "" {
		owner, e = strconv.ParseInt(raw, 10, 64)
		if e != nil {
			c.failure(w, r, services.ErrInvalidFilter)
			return
		}
	}
	v, e := c.commercial.Options(r.Context(), a, pathID(r), r.URL.Query().Get("kind"), r.URL.Query().Get("q"), owner)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	c.JSON(w, 200, map[string]any{"data": v})
}
func (c *CommercialController) command(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	var cmd commercial.Command
	var e error
	if isAPI(r) {
		e = decodeChanges(r, &cmd)
	} else {
		cmd, e = parseCommercialCommand(r)
	}
	if e != nil {
		c.failure(w, r, services.ErrInvalidFilter)
		return
	}
	out, e := c.commercial.Command(r.Context(), a, pathID(r), cmd)
	if e != nil {
		var invalid *services.ValidationError
		problems := map[string]string{}
		status := 422
		if errors.As(e, &invalid) {
			problems = invalid.Fields
		} else if errors.Is(e, services.ErrConflict) {
			status = 409
			problems["_form"] = "The proposal or review changed. Reload current values before saving this action."
		} else {
			c.failure(w, r, e)
			return
		}
		if isAPI(r) {
			c.JSON(w, status, map[string]any{"error": "Proposal action was not saved.", "fields": problems})
			return
		}
		c.renderError(w, r, a, cmd, problems, status)
		return
	}
	if isAPI(r) {
		c.JSON(w, 200, map[string]any{"data": out})
		return
	}
	if out.Workspace != nil {
		cmd.PreviewToken = out.Workspace.PreviewToken
		c.Render(w, r, pages.CommercialPage(*out.Workspace, commandMode(cmd.Action), cmd, nil, 1))
		return
	}
	result := out.Result
	session.FromContext(r.Context()).SetFlash("success", result.Message)
	target := fmt.Sprintf("/campaigns/%d/%s", result.CampaignID, commandMode(cmd.Action))
	if cmd.Action == "duplicate" {
		target = fmt.Sprintf("/campaigns/%d", result.CampaignID)
	}
	c.Redirect(w, r, target, http.StatusSeeOther)
}
func (c *CommercialController) renderError(w http.ResponseWriter, r *http.Request, a models.StaffProfile, cmd commercial.Command, problems map[string]string, status int) {
	d, e := c.commercial.Workspace(r.Context(), a, pathID(r), 1)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	if cmd.Action == "duplicate" {
		d.Fields = commercial.DuplicateDefaults(d.Fields)
	}
	for k, v := range cmd.Fields {
		if _, ok := commercial.Definition(k); ok {
			if v != d.Fields[k] {
				d.Labels[k] = "Proposed record #" + v
			}
			d.Fields[k] = v
		}
	}
	if cmd.Markets != nil {
		d.Markets = *cmd.Markets
	}
	if cmd.Audiences != nil {
		d.Audiences = *cmd.Audiences
	}
	d.Revision = cmd.Revision
	d.Proof = cmd.Proof
	cmd.PreviewToken = ""
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	c.Render(w, r, pages.CommercialPage(d, commandMode(cmd.Action), cmd, problems, 1))
}
func (c *CommercialController) version(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	n, e := strconv.Atoi(r.PathValue("number"))
	if e != nil {
		c.failure(w, r, services.ErrNotFound)
		return
	}
	v, e := c.commercial.Version(r.Context(), a, pathID(r), n)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	if isAPI(r) {
		c.JSON(w, 200, map[string]any{"data": v})
		return
	}
	var compare *commercial.Version
	if raw := r.URL.Query().Get("compare"); raw != "" {
		other, e := strconv.Atoi(raw)
		if e != nil {
			c.failure(w, r, services.ErrInvalidFilter)
			return
		}
		previous, e := c.commercial.Version(r.Context(), a, pathID(r), other)
		if e != nil {
			c.failure(w, r, e)
			return
		}
		compare = &previous
	}
	c.Render(w, r, pages.CommercialVersionPage(pathID(r), v, compare))
}
func (c *CommercialController) download(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	n, e := strconv.Atoi(r.PathValue("number"))
	if e != nil {
		c.failure(w, r, services.ErrNotFound)
		return
	}
	v, e := c.commercial.Version(r.Context(), a, pathID(r), n)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="proposal-%d-version-%d.json"`, pathID(r), n))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_ = json.NewEncoder(w).Encode(v)
}
func parseCommercialCommand(r *http.Request) (commercial.Command, error) {
	var c commercial.Command
	if e := r.ParseForm(); e != nil {
		return c, e
	}
	p := r.PostForm
	var e error
	c.Revision, e = strconv.ParseInt(p.Get("revision"), 10, 64)
	if e != nil {
		return c, e
	}
	c.Action = p.Get("action")
	c.Preview = p.Get("operation") != "save"
	c.Proof = p.Get("proof")
	c.PreviewToken = p.Get("preview_token")
	c.RequestKey = p.Get("request_key")
	c.Reason = p.Get("reason")
	c.PeriodPolicy = p.Get("period_policy")
	c.DetachClientLists = p.Get("detach_client_lists") == "1"
	c.AcknowledgeIssued = p.Get("acknowledge_issued") == "1"
	c.Fields = map[string]string{}
	for _, f := range append(append([]commercial.Field{}, commercial.Fields...), commercial.StageFields...) {
		key := "field_" + f.Key
		if values, ok := p[key]; ok && len(values) > 0 {
			c.Fields[f.Key] = values[len(values)-1]
		}
	}
	if p.Has("market_selection") {
		v := []int64{}
		for _, s := range strings.FieldsFunc(p.Get("market_ids"), func(r rune) bool { return r == ',' || r == ' ' || r == '\n' }) {
			id, err := strconv.ParseInt(s, 10, 64)
			if err != nil {
				return c, err
			}
			v = append(v, id)
		}
		c.Markets = &v
	}
	if p.Has("audience_selection") {
		v := []commercial.Audience{}
		for _, s := range p["audience_ids"] {
			id, err := strconv.ParseInt(s, 10, 64)
			if err != nil {
				return c, err
			}
			sex, err := strconv.Atoi(p.Get("audience_sex_" + s))
			if err != nil {
				return c, err
			}
			v = append(v, commercial.Audience{ID: id, Sex: sex, Metrics: p["audience_metrics_"+s]})
		}
		c.Audiences = &v
	}
	if p.Get("new_product_enabled") == "1" {
		c.NewProduct = &commercial.NewProduct{Name: p.Get("new_product_name"), Code: p.Get("new_product_code")}
	}
	if p.Get("new_buyer_enabled") == "1" {
		co, err := strconv.ParseInt(p.Get("new_buyer_company"), 10, 64)
		if err != nil {
			return c, err
		}
		c.NewBuyer = &commercial.NewBuyer{CompanyID: co, First: p.Get("new_buyer_first"), Last: p.Get("new_buyer_last"), Email: p.Get("new_buyer_email"), Phone: p.Get("new_buyer_phone")}
	}
	c.Copy = &commercial.CopyGroups{Media: p.Get("copy_media") == "1", Prices: p.Get("copy_prices") == "1", Removed: p.Get("copy_removed") == "1", Formats: p.Get("copy_formats") == "1", Markets: p.Get("copy_markets") == "1", Locations: p.Get("copy_locations") == "1", Exclusions: p.Get("copy_exclusions") == "1", Contacts: p.Get("copy_contacts") == "1", Audiences: p.Get("copy_audiences") == "1", Layout: p.Get("copy_layout") == "1", SkipOrphanDetails: p.Get("skip_orphan_details") == "1"}
	return c, nil
}
