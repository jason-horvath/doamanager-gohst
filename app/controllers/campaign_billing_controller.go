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
	"net/http"
	"net/url"
	"regexp"
	"strconv"
)

type CampaignBillingController struct {
	*AppController
	accounts *services.AccountService
	billing  *services.CampaignBillingService
}

func NewCampaignBillingController(a *services.AccountService, b *services.CampaignBillingService) *CampaignBillingController {
	c := &CampaignBillingController{NewAppController(), a, b}
	c.SetWorkspaceLayout()
	return c
}
func (c *CampaignBillingController) RegisterRoutes() http.Handler {
	m := http.NewServeMux()
	limit := ratelimit.NewAPIDefaultLimiter(ratelimit.NewStore())
	for _, p := range []string{"", "/api/v1"} {
		base := p + "/campaigns/{id}/billing-dates"
		m.HandleFunc("GET "+base, c.Index)
		m.Handle("GET "+base+"/export.csv", limit.Middleware(http.HandlerFunc(c.Export)))
	}
	return middleware.Chain(m, session.SM.SessionMiddleware, middleware.NoCacheHeaders)
}

var billingHashPattern = regexp.MustCompile(`^[a-f0-9]{64}$`)

func billingRequest(r *http.Request) (models.BillingFilter, string, error) {
	q, e := url.ParseQuery(r.URL.RawQuery)
	if e != nil {
		return models.BillingFilter{}, "", services.ErrInvalidFilter
	}
	f := models.BillingFilter{Query: q.Get("q"), From: q.Get("from"), Until: q.Get("until"), RowKey: q.Get("row_key")}
	for k, v := range map[string]*int64{"flight_id": &f.FlightID, "vendor_id": &f.VendorID, "market_id": &f.MarketID} {
		if raw := q.Get(k); raw != "" {
			n, e := strconv.ParseInt(raw, 10, 64)
			if e != nil {
				return f, "", services.ErrInvalidFilter
			}
			*v = n
		}
	}
	for k, v := range map[string]*int{"page": &f.Page, "column_page": &f.ColumnPage, "charge_page": &f.ChargePage, "issue_page": &f.IssuePage} {
		if raw := q.Get(k); raw != "" {
			n, e := strconv.Atoi(raw)
			if e != nil {
				return f, "", services.ErrInvalidFilter
			}
			*v = n
		}
	}
	hash := q.Get("source_hash")
	if hash != "" && !billingHashPattern.MatchString(hash) {
		return f, "", services.ErrInvalidFilter
	}
	return f, hash, nil
}
func (c *CampaignBillingController) Index(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	f, _, e := billingRequest(r)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	d, e := c.billing.Page(r.Context(), a, pathID(r), f)
	if e != nil {
		c.billingFailure(w, r, e)
		return
	}
	if isAPI(r) {
		c.JSON(w, 200, map[string]any{"data": d})
		return
	}
	c.Render(w, r, pages.CampaignBillingPage(d))
}
func (c *CampaignBillingController) Export(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	f, hash, e := billingRequest(r)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	b, e := c.billing.CSV(r.Context(), a, pathID(r), f, hash)
	if e != nil {
		c.billingFailure(w, r, e)
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="campaign-%d-billing-dates.csv"`, pathID(r)))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Write(b)
}
func (c *CampaignBillingController) billingFailure(w http.ResponseWriter, r *http.Request, e error) {
	var v *services.ValidationError
	if errors.As(e, &v) {
		if isAPI(r) {
			c.JSON(w, 422, map[string]any{"error": "Narrow the schedule filters.", "fields": v.Fields})
			return
		}
		w.WriteHeader(422)
		c.Render(w, r, pages.WorkspaceErrorPage(422, "Select a single flight to review this unusually large schedule."))
		return
	}
	c.failure(w, r, e)
}
