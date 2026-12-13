package controllers

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"gohst/app/models"
	"gohst/app/services"
	"gohst/internal/middleware"
	"gohst/internal/session"
	"gohst/views/pages"
	"mime"
	"net/http"
	"strconv"
	"strings"
)

type CampaignFlightController struct {
	*AppController
	accounts *services.AccountService
	flights  *services.FlightService
	files    services.FlightFiles
}

func NewCampaignFlightController(a *services.AccountService, s *services.FlightService, f services.FlightFiles) *CampaignFlightController {
	c := &CampaignFlightController{NewAppController(), a, s, f}
	c.SetWorkspaceLayout()
	return c
}
func (c *CampaignFlightController) RegisterRoutes() http.Handler {
	m := http.NewServeMux()
	for _, p := range []string{"", "/api/v1"} {
		base := p + "/campaigns/{id}/flights"
		m.HandleFunc("GET "+base, c.Index)
		m.HandleFunc("GET "+base+"/coverage", c.Coverage)
		m.HandleFunc("GET "+base+"/history", c.History)
		m.HandleFunc("GET "+base+"/{flightID}", c.Index)
		m.HandleFunc("POST "+base, func(w http.ResponseWriter, r *http.Request) { c.change(w, r, "created") })
		m.HandleFunc("POST "+base+"/{flightID}/edit", func(w http.ResponseWriter, r *http.Request) { c.change(w, r, "updated") })
		for _, action := range []string{"deleted", "restored"} {
			a := action
			m.HandleFunc("POST "+base+"/{flightID}/"+a, func(w http.ResponseWriter, r *http.Request) { c.change(w, r, a) })
			m.HandleFunc("POST "+base+"/{flightID}/{kind}/{recordID}/"+a, func(w http.ResponseWriter, r *http.Request) { c.change(w, r, a) })
		}
		m.HandleFunc("POST "+base+"/{flightID}/rates", c.SyncRates)
		m.HandleFunc("POST "+base+"/{flightID}/conflicts", c.Conflict)
		m.HandleFunc("POST "+base+"/{flightID}/{kind}", func(w http.ResponseWriter, r *http.Request) { c.change(w, r, "created") })
		m.HandleFunc("POST "+base+"/{flightID}/{kind}/{recordID}/edit", func(w http.ResponseWriter, r *http.Request) { c.change(w, r, "updated") })
		m.HandleFunc("GET "+base+"/{flightID}/{kind}/{recordID}/file", c.File)
		m.HandleFunc("GET "+p+"/campaigns/{id}/flight-files/{assetID}", c.Asset)
	}
	b := "/campaigns/{id}/flights"
	m.HandleFunc("GET "+b+"/new", c.Form)
	m.HandleFunc("GET "+b+"/{flightID}/edit", c.Form)
	m.HandleFunc("GET "+b+"/{flightID}/{kind}/new", c.Form)
	m.HandleFunc("GET "+b+"/{flightID}/{kind}/{recordID}/edit", c.Form)
	b = "/api/v1/campaigns/{id}/flights"
	m.HandleFunc("PATCH "+b+"/{flightID}", func(w http.ResponseWriter, r *http.Request) { c.change(w, r, "updated") })
	m.HandleFunc("PATCH "+b+"/{flightID}/{kind}/{recordID}", func(w http.ResponseWriter, r *http.Request) { c.change(w, r, "updated") })
	return middleware.Chain(m, session.SM.SessionMiddleware, middleware.MaxBodySize(18<<20), middleware.CSRF, middleware.NoCacheHeaders)
}
func flightPathID(r *http.Request) int64 {
	v, err := strconv.ParseInt(r.PathValue("flightID"), 10, 64)
	if r.PathValue("flightID") != "" && (err != nil || v <= 0) {
		return -1
	}
	return v
}
func flightTarget(r *http.Request) (string, int64) {
	kind := r.PathValue("kind")
	if kind == "" {
		return "flight", flightPathID(r)
	}
	v, _ := strconv.ParseInt(r.PathValue("recordID"), 10, 64)
	return kind, v
}
func flightURL(campaign, flight int64) string {
	b := fmt.Sprintf("/campaigns/%d/flights", campaign)
	if flight > 0 {
		b += fmt.Sprintf("/%d", flight)
	}
	return b
}
func (c *CampaignFlightController) Index(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	// This view has no market filter. Reject it instead of returning an
	// apparently filtered result containing placements from every market.
	if r.URL.Query().Has("market_id") {
		c.failure(w, r, services.ErrInvalidFilter)
		return
	}
	page := 1
	if raw := r.URL.Query().Get("page"); raw != "" {
		page, _ = strconv.Atoi(raw)
	}
	d, e := c.flights.List(r.Context(), a, pathID(r), flightPathID(r), r.URL.Query().Get("state"), r.URL.Query().Get("q"), page)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	if isAPI(r) {
		c.JSON(w, 200, map[string]any{"data": d})
		return
	}
	c.Render(w, r, pages.CampaignFlightsPage(d))
}
func (c *CampaignFlightController) Form(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, false)
	if !ok {
		return
	}
	c.renderFlightForm(w, r, a, models.FlightChange{}, nil, 0)
}
func (c *CampaignFlightController) renderFlightForm(w http.ResponseWriter, r *http.Request, a models.StaffProfile, change models.FlightChange, problems map[string]string, status int) {
	kind, id := flightTarget(r)
	if len(models.FlightFields(kind)) == 0 {
		c.failure(w, r, services.ErrNotFound)
		return
	}
	flight := flightPathID(r)
	d, e := c.flights.List(r.Context(), a, pathID(r), flight, "all", "", 1)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	if d.Campaign.RowStatus != 1 {
		c.failure(w, r, services.ErrDeleted)
		return
	}
	record := models.FlightRecord{Kind: kind, Values: map[string]string{}}
	found := id == 0
	for _, v := range append(d.Items, d.Records...) {
		if v.Kind == kind && v.ID == id {
			record = v
			found = true
			break
		}
	}
	if !found {
		c.failure(w, r, services.ErrNotFound)
		return
	}
	if record.Deleted {
		c.failure(w, r, services.ErrDeleted)
		return
	}
	if status == 0 {
		change.FlightID = flight
		change.Revision = record.Revision
		change.Fields = map[string]string{}
		for _, f := range models.FlightFields(kind) {
			change.Fields[f.Key] = record.Value(f.Key)
		}
		if id == 0 {
			for k, v := range pages.NewFlightDefaults(kind, d) {
				change.Fields[k] = v
			}
			change.CreativeID, _ = strconv.ParseInt(r.URL.Query().Get("creative_id"), 10, 64)
			var key [24]byte
			if _, e = rand.Read(key[:]); e != nil {
				c.failure(w, r, e)
				return
			}
			change.RequestKey = hex.EncodeToString(key[:])
		}
	}
	if status > 0 {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(status)
	}
	c.Render(w, r, pages.CampaignFlightFormPage(d, record, change, problems))
}
func (c *CampaignFlightController) change(w http.ResponseWriter, r *http.Request, action string) {
	a, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	kind, id := flightTarget(r)
	var change models.FlightChange
	if isAPI(r) {
		if decodeChanges(r, &change) != nil {
			c.JSON(w, 400, map[string]string{"error": "Send supported fields and a revision or creation request key."})
			return
		}
	} else {
		if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data") {
			if e := r.ParseMultipartForm(1 << 20); e != nil {
				c.failure(w, r, services.ErrInvalidFilter)
				return
			}
			defer r.MultipartForm.RemoveAll()
		} else if e := r.ParseForm(); e != nil {
			c.failure(w, r, services.ErrInvalidFilter)
			return
		}
		change.Fields = map[string]string{}
		for _, f := range models.FlightFields(kind) {
			if _, present := r.PostForm[f.Key]; present {
				change.Fields[f.Key] = r.PostForm.Get(f.Key)
			}
		}
		change.RequestKey = r.PostForm.Get("request_key")
		change.Revision, _ = strconv.ParseInt(r.PostForm.Get("revision"), 10, 64)
		change.FlightID = flightPathID(r)
		change.CreativeID, _ = strconv.ParseInt(r.PostForm.Get("creative_id"), 10, 64)
		change.MediaID, _ = strconv.ParseInt(r.PostForm.Get("media_id"), 10, 64)
		change.AssetID, _ = strconv.ParseInt(r.PostForm.Get("asset_id"), 10, 64)
		file, h, e := r.FormFile("file")
		if e == nil {
			defer file.Close()
			asset, err := c.files.Put(r.Context(), h.Filename, file)
			if err == nil {
				asset, err = c.flights.AddAsset(r.Context(), a, pathID(r), asset)
			}
			if err != nil {
				c.renderFlightForm(w, r, a, change, map[string]string{"_form": "The file could not be saved. Use a PNG, JPEG, GIF, WebP, TIFF, PDF or ZIP up to 16 MB."}, 422)
				return
			}
			change.AssetID = asset.ID
		} else if e != http.ErrMissingFile && e != http.ErrNotMultipart {
			c.failure(w, r, services.ErrInvalidFilter)
			return
		}
	}
	// The route owns parent identity; JSON cannot redirect a child mutation.
	if kind != "flight" {
		if change.FlightID != 0 && change.FlightID != flightPathID(r) {
			c.failure(w, r, services.ErrNotFound)
			return
		}
		change.FlightID = flightPathID(r)
	}
	result, e := c.flights.Change(r.Context(), a, pathID(r), kind, id, action, change)
	if e != nil {
		var invalid *services.ValidationError
		if errors.As(e, &invalid) {
			if isAPI(r) {
				c.JSON(w, 422, map[string]any{"error": invalid.Error(), "fields": invalid.Fields})
			} else if action == "deleted" || action == "restored" {
				session.FromContext(r.Context()).SetFlash("error", invalid.Fields["_form"])
				http.Redirect(w, r, flightURL(pathID(r), flightPathID(r))+"?state=all", 303)
			} else {
				c.renderFlightForm(w, r, a, change, invalid.Fields, 422)
			}
			return
		}
		if errors.Is(e, services.ErrConflict) && !isAPI(r) && (action == "created" || action == "updated") {
			c.renderFlightForm(w, r, a, change, map[string]string{"_form": "This record changed. Your entries are kept below; reload the current record before saving again."}, 409)
			return
		}
		c.failure(w, r, e)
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
	session.FromContext(r.Context()).SetFlash("success", "Saved.")
	dest := flightURL(pathID(r), result.FlightID)
	if kind == "flight" && action == "deleted" {
		dest = flightURL(pathID(r), 0)
	}
	http.Redirect(w, r, dest, 303)
}
func (c *CampaignFlightController) SyncRates(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	var change models.FlightRateChange
	if isAPI(r) {
		if decodeChanges(r, &change) != nil {
			c.failure(w, r, services.ErrInvalidFilter)
			return
		}
	} else {
		if r.ParseForm() != nil {
			c.failure(w, r, services.ErrInvalidFilter)
			return
		}
		for _, v := range r.PostForm["assignments"] {
			parts := strings.Split(v, ":")
			if len(parts) != 2 {
				c.failure(w, r, services.ErrInvalidFilter)
				return
			}
			id, _ := strconv.ParseInt(parts[0], 10, 64)
			rev, _ := strconv.ParseInt(parts[1], 10, 64)
			change.Assignments = append(change.Assignments, models.FlightRateChoice{ID: id, Revision: rev})
		}
	}
	if !isAPI(r) && r.PostForm.Get("all") == "1" {
		d, err := c.flights.List(r.Context(), a, pathID(r), flightPathID(r), "current", "", 1)
		if err != nil {
			c.failure(w, r, err)
			return
		}
		change.Assignments = nil
		active := map[int64]bool{}
		for _, v := range d.Records {
			if v.Kind == "creative" && !v.Deleted {
				active[v.ID] = true
			}
		}
		for _, v := range d.Records {
			if v.Kind == "assignment" && !v.Deleted && active[v.CreativeID] {
				change.Assignments = append(change.Assignments, models.FlightRateChoice{ID: v.ID, Revision: v.Revision})
			}
		}
	}
	result, e := c.flights.SyncRates(r.Context(), a, pathID(r), flightPathID(r), change)
	if e != nil {
		var invalid *services.ValidationError
		if errors.As(e, &invalid) {
			if isAPI(r) {
				c.JSON(w, 422, map[string]any{"error": invalid.Error(), "fields": invalid.Fields})
			} else {
				session.FromContext(r.Context()).SetFlash("error", invalid.Fields["_form"])
				http.Redirect(w, r, flightURL(pathID(r), flightPathID(r)), 303)
			}
			return
		}
		c.failure(w, r, e)
		return
	}
	if isAPI(r) {
		c.JSON(w, 200, map[string]any{"data": result})
		return
	}
	session.FromContext(r.Context()).SetFlash("success", fmt.Sprintf("Matched Media rates for %d assignments.", len(result)))
	http.Redirect(w, r, flightURL(pathID(r), flightPathID(r)), 303)
}
func (c *CampaignFlightController) File(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	kind, id := flightTarget(r)
	key, e := c.flights.File(r.Context(), a, pathID(r), flightPathID(r), kind, id)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	c.serveFile(w, r, key, "")
}
func (c *CampaignFlightController) Asset(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	id, _ := strconv.ParseInt(r.PathValue("assetID"), 10, 64)
	asset, e := c.flights.Asset(r.Context(), a, pathID(r), id)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	c.serveFile(w, r, asset.StorageKey, asset.Name)
}
func (c *CampaignFlightController) serveFile(w http.ResponseWriter, r *http.Request, key, name string) {
	if c.files == nil {
		c.failure(w, r, services.ErrNotFound)
		return
	}
	f, info, e := c.files.Open(r.Context(), key)
	if e != nil {
		c.failure(w, r, services.ErrNotFound)
		return
	}
	defer f.Close()
	if name == "" {
		name = info.Name
	}
	disposition := "attachment"
	if info.MIME == "image/png" || info.MIME == "image/jpeg" || info.MIME == "image/gif" || info.MIME == "image/webp" || info.MIME == "application/pdf" {
		disposition = "inline"
	}
	if r.URL.Query().Get("download") == "1" {
		disposition = "attachment"
	}
	w.Header().Set("Content-Type", info.MIME)
	w.Header().Set("Content-Disposition", mime.FormatMediaType(disposition, map[string]string{"filename": name}))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	http.ServeContent(w, r, name, info.Modified, f)
}

func (c *CampaignFlightController) Conflict(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	var change models.FlightConflictChange
	if isAPI(r) {
		if decodeChanges(r, &change) != nil {
			c.failure(w, r, services.ErrInvalidFilter)
			return
		}
	} else {
		if r.ParseForm() != nil {
			c.failure(w, r, services.ErrInvalidFilter)
			return
		}
		change.BoardID, _ = strconv.ParseInt(r.PostForm.Get("board_id"), 10, 64)
		change.CampaignID, _ = strconv.ParseInt(r.PostForm.Get("campaign_id"), 10, 64)
		change.Revision, _ = strconv.ParseInt(r.PostForm.Get("revision"), 10, 64)
		change.Flagged = r.PostForm.Get("flagged") == "1"
	}
	v, e := c.flights.Conflict(r.Context(), a, pathID(r), flightPathID(r), change)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	if isAPI(r) {
		c.JSON(w, 200, map[string]any{"data": v})
		return
	}
	session.FromContext(r.Context()).SetFlash("success", "Conflict flag saved.")
	http.Redirect(w, r, flightURL(pathID(r), flightPathID(r)), 303)
}

func (c *CampaignFlightController) Coverage(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	d, e := c.flights.Coverage(r.Context(), a, pathID(r))
	if e != nil {
		c.failure(w, r, e)
		return
	}
	if isAPI(r) {
		c.JSON(w, 200, map[string]any{"data": d})
		return
	}
	c.Render(w, r, pages.FlightCoveragePage(d))
}

func (c *CampaignFlightController) History(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	page := 1
	if raw := r.URL.Query().Get("page"); raw != "" {
		page, _ = strconv.Atoi(raw)
	}
	d, e := c.flights.History(r.Context(), a, pathID(r), page)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	if isAPI(r) {
		c.JSON(w, 200, map[string]any{"data": d})
		return
	}
	c.Render(w, r, pages.FlightHistoryPage(d))
}
