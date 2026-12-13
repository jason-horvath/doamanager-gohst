package controllers

import (
	"encoding/json"
	"errors"
	"gohst/app/models"
	"gohst/app/services"
	"gohst/views/pages"
	"net/http"
	"strconv"
	"strings"
)

func previewID(r *http.Request) int64 {
	n, _ := strconv.ParseInt(r.PathValue("previewID"), 10, 64)
	return n
}
func (c *ImageRepairController) CreatePreview(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, true)
	if !ok {
		return
	}
	if e := r.ParseMultipartForm(2 << 20); e != nil {
		c.failure(w, r, services.ErrInvalidFilter)
		return
	}
	defer r.MultipartForm.RemoveAll()
	files := r.MultipartForm.File["image"]
	if len(files) != 1 {
		c.failure(w, r, services.ErrInvalidFilter)
		return
	}
	f, e := files[0].Open()
	if e != nil {
		c.failure(w, r, e)
		return
	}
	defer f.Close()
	p := models.ImagePreview{Action: r.PostForm.Get("action"), RequestKey: r.PostForm.Get("request_key"), Options: json.RawMessage(r.PostForm.Get("options"))}
	p.Revision, e = strconv.ParseInt(r.PostForm.Get("revision"), 10, 64)
	if e != nil {
		c.failure(w, r, services.ErrInvalidFilter)
		return
	}
	result, e := c.images.CreatePreview(r.Context(), a, pathID(r), repairUnit(r), p, f)
	if e != nil {
		c.imageFailure(w, r, e)
		return
	}
	c.JSON(w, 202, map[string]any{"data": result})
}
func (c *ImageRepairController) GetPreview(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, true)
	if !ok {
		return
	}
	p, e := c.images.Preview(r.Context(), a, pathID(r), repairUnit(r), previewID(r))
	if e != nil {
		c.failure(w, r, e)
		return
	}
	c.JSON(w, 200, map[string]any{"data": p})
}
func (c *ImageRepairController) CancelPreview(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, true)
	if !ok {
		return
	}
	if e := c.images.CancelPreview(r.Context(), a, pathID(r), repairUnit(r), previewID(r)); e != nil {
		c.failure(w, r, e)
		return
	}
	c.JSON(w, 200, map[string]any{"cancelled": true})
}
func (c *ImageRepairController) PreviewFile(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, true)
	if !ok {
		return
	}
	f, info, e := c.images.PreviewFile(r.Context(), a, pathID(r), repairUnit(r), previewID(r))
	if e != nil {
		c.failure(w, r, e)
		return
	}
	defer f.Close()
	if !strings.HasPrefix(info.MIME, "image/") {
		c.failure(w, r, services.ErrNotFound)
		return
	}
	w.Header().Set("Content-Type", info.MIME)
	w.Header().Set("Cache-Control", "private,no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeContent(w, r, info.Name, info.Modified, f)
}

func (c *ImageRepairController) imageFailure(w http.ResponseWriter, r *http.Request, e error) {
	var v *services.ValidationError
	if errors.As(e, &v) {
		c.JSON(w, 422, map[string]any{"error": "Review the image request.", "fields": v.Fields})
		return
	}
	c.failure(w, r, e)
}

func (c *ImageRepairController) failure(w http.ResponseWriter, r *http.Request, e error) {
	var v *services.ValidationError
	if !errors.As(e, &v) {
		c.AppController.failure(w, r, e)
		return
	}
	if isAPI(r) {
		c.JSON(w, 422, map[string]any{"error": "Review the image request.", "fields": v.Fields})
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(422)
	c.Render(w, r, pages.WorkspaceErrorPage(422, v.Error()))
}
