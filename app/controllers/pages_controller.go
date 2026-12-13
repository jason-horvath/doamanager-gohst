package controllers

import (
	"gohst/internal/middleware"
	"gohst/internal/session"
	"gohst/views/pages"
	"net/http"
)

type PagesController struct{ *AppController }

func NewPagesController() *PagesController { return &PagesController{NewAppController()} }
func (c *PagesController) RegisterRoutes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) { c.Render(w, r, pages.IndexPage()) })
	mux.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		c.Render(w, r, pages.NotFoundPage())
	})
	return middleware.Chain(mux, session.SM.SessionMiddleware, middleware.CSRF)
}
