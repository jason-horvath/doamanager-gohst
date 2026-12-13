package controllers

import (
	"gohst/app/models"
	"gohst/app/services"
	"gohst/internal/middleware"
	"gohst/internal/session"
	"gohst/views/pages"
	"net/http"
	"strconv"
	"strings"
)

type DirectoryController struct {
	*AppController
	accounts  *services.AccountService
	directory *services.DirectoryService
}

func NewDirectoryController(accounts *services.AccountService, directory *services.DirectoryService) *DirectoryController {
	c := &DirectoryController{AppController: NewAppController(), accounts: accounts, directory: directory}
	c.SetWorkspaceLayout()
	return c
}
func (c *DirectoryController) RegisterRoutes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /dashboard", c.Dashboard)
	for _, prefix := range []string{"", "/api/v1"} {
		mux.HandleFunc("GET "+prefix+"/inventory", c.Inventory)
		mux.HandleFunc("GET "+prefix+"/inventory/{id}", c.Unit)
	}
	return middleware.Chain(mux, session.SM.SessionMiddleware, middleware.CSRF, middleware.NoCacheHeaders)
}
func isAPI(r *http.Request) bool { return strings.HasPrefix(r.URL.Path, "/api/") }
func directoryFilter(r *http.Request) (models.DirectoryFilter, error) {
	q := r.URL.Query()
	f := models.DirectoryFilter{Query: q.Get("q"), Status: q.Get("status"), State: q.Get("state"), RecordState: q.Get("record_state")}
	for name, target := range map[string]*int{"page": &f.Page, "page_size": &f.PageSize, "type_id": &f.TypeID} {
		if q.Get(name) != "" {
			v, err := strconv.Atoi(q.Get(name))
			if err != nil {
				return f, services.ErrInvalidFilter
			}
			*target = v
		}
	}
	if q.Get("company_id") != "" {
		v, err := strconv.ParseInt(q.Get("company_id"), 10, 64)
		if err != nil {
			return f, services.ErrInvalidFilter
		}
		f.CompanyID = v
	}
	return f, nil
}
func pathID(r *http.Request) int64 { id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64); return id }
func (c *DirectoryController) Dashboard(w http.ResponseWriter, r *http.Request) {
	actor, ok := c.staff(w, r, c.accounts, false)
	if !ok {
		return
	}
	stats, err := c.directory.Stats(r.Context(), actor)
	if err != nil {
		c.failure(w, r, err)
		return
	}
	c.Render(w, r, pages.OverviewPage(actor, stats))
}
func (c *DirectoryController) Inventory(w http.ResponseWriter, r *http.Request) {
	actor, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	f, err := directoryFilter(r)
	if err != nil {
		c.failure(w, r, err)
		return
	}
	result, err := c.directory.Inventory(r.Context(), actor, f)
	if err != nil {
		c.failure(w, r, err)
		return
	}
	if isAPI(r) {
		c.JSON(w, 200, map[string]any{"data": result})
		return
	}
	c.Render(w, r, pages.InventoryPage(result))
}
func (c *DirectoryController) Unit(w http.ResponseWriter, r *http.Request) {
	actor, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	item, err := c.directory.Unit(r.Context(), actor, pathID(r))
	if err != nil {
		c.failure(w, r, err)
		return
	}
	if isAPI(r) {
		c.JSON(w, 200, map[string]any{"data": item})
		return
	}
	c.Render(w, r, pages.UnitPage(item))
}
