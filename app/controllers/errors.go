package controllers

import (
	"errors"
	"gohst/app/services"
	"gohst/views/pages"
	"log/slog"
	"net/http"
	"strings"
)

func (c *AppController) failure(w http.ResponseWriter, r *http.Request, err error) {
	status, message := 503, "This information is temporarily unavailable. Please try again."
	switch {
	case errors.Is(err, services.ErrConflict):
		status, message = 409, "This record changed. Reload the current version before saving again."
	case errors.Is(err, services.ErrDeleted):
		status, message = 409, "Restore this deleted record before editing it."
	case errors.Is(err, services.ErrNotFound):
		status, message = 404, "This record could not be found."
	case errors.Is(err, services.ErrForbidden):
		status, message = 403, "You do not have access to this information."
	case errors.Is(err, services.ErrInvalidFilter):
		status, message = 400, "Check the search filters and page number."
	default:
		slog.Error("application query unavailable", "error", err)
	}
	if isAPI(r) {
		c.JSON(w, status, map[string]string{"error": message})
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	if strings.HasPrefix(r.URL.Path, "/portal") {
		c.Render(w, r, pages.VendorErrorPage(message, "/portal/companies"))
	} else {
		c.Render(w, r, pages.WorkspaceErrorPage(status, message))
	}
}
