package controllers

import (
	"encoding/json"
	"errors"
	"fmt"
	"gohst/app/imagerepair"
	"gohst/app/models"
	"gohst/app/services"
	"gohst/internal/middleware"
	"gohst/internal/session"
	"gohst/views/pages"
	"io"
	"net/http"
	"strconv"
	"strings"
)

type ImageRepairController struct {
	*AppController
	accounts *services.AccountService
	images   *services.ImageRepairService
}

func NewImageRepairController(a *services.AccountService, s *services.ImageRepairService) *ImageRepairController {
	c := &ImageRepairController{NewAppController(), a, s}
	c.SetWorkspaceLayout()
	return c
}
func (c *ImageRepairController) RegisterRoutes() http.Handler {
	m := http.NewServeMux()
	for _, prefix := range []string{"", "/api/v1"} {
		b := prefix + "/campaigns/{id}/image-repair"
		m.HandleFunc("GET "+b, c.Page)
		m.HandleFunc("GET "+b+"/export", c.Export)
		m.HandleFunc("GET "+b+"/{unitID}", c.Page)
		m.HandleFunc("GET "+b+"/{unitID}/file", c.File)
		m.HandleFunc("POST "+b+"/{unitID}/actions", c.Save)
		m.HandleFunc("POST "+b+"/{unitID}/previews", c.CreatePreview)
		m.HandleFunc("GET "+b+"/{unitID}/previews/{previewID}", c.GetPreview)
		m.HandleFunc("GET "+b+"/{unitID}/previews/{previewID}/file", c.PreviewFile)
		m.HandleFunc("POST "+b+"/{unitID}/previews/{previewID}/cancel", c.CancelPreview)
	}
	return middleware.Chain(m, session.SM.SessionMiddleware, middleware.MaxBodySize(36<<20), middleware.CSRF, middleware.NoCacheHeaders)
}
func repairUnit(r *http.Request) int64 {
	n, _ := strconv.ParseInt(r.PathValue("unitID"), 10, 64)
	return n
}
func repairQuery(r *http.Request) (models.ImageRepairQuery, int, error) {
	q := models.ImageRepairQuery{Scope: r.URL.Query().Get("scope"), Query: r.URL.Query().Get("q"), Page: 1, UnitID: repairUnit(r)}
	history := 1
	for key, p := range map[string]*int{"page": &q.Page, "history_page": &history} {
		if raw := r.URL.Query().Get(key); raw != "" {
			n, e := strconv.Atoi(raw)
			if e != nil {
				return q, history, services.ErrInvalidFilter
			}
			*p = n
		}
	}
	return q, history, nil
}
func (c *ImageRepairController) Page(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	q, h, e := repairQuery(r)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	d, e := c.images.Page(r.Context(), a, pathID(r), q, h)
	if e != nil {
		c.failure(w, r, e)
		return
	}
	if isAPI(r) {
		c.JSON(w, 200, map[string]any{"data": d})
		return
	}
	d.RequestKey = contractKey()
	c.Render(w, r, pages.ImageRepairPage(d, nil))
}
func (c *ImageRepairController) File(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	kind := r.URL.Query().Get("source")
	if kind == "" {
		kind = "current"
	}
	version, _ := strconv.ParseInt(r.URL.Query().Get("version_id"), 10, 64)
	f, info, e := c.images.Source(r.Context(), a, pathID(r), repairUnit(r), kind, version)
	if e != nil {
		c.failure(w, r, services.ErrNotFound)
		return
	}
	defer f.Close()
	if !strings.HasPrefix(info.MIME, "image/") || info.MIME == "image/svg+xml" {
		c.failure(w, r, services.ErrNotFound)
		return
	}
	w.Header().Set("Content-Type", info.MIME)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "private, no-store")
	http.ServeContent(w, r, info.Name, info.Modified, f)
}
func (c *ImageRepairController) Save(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	var cmd models.ImageRepairCommand
	var reader io.Reader
	var originalReader io.Reader
	name := "edited-image.png"
	if strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		if e := decodeChanges(r, &cmd); e != nil {
			c.failure(w, r, services.ErrInvalidFilter)
			return
		}
	} else {
		if e := r.ParseMultipartForm(2 << 20); e != nil && !errors.Is(e, http.ErrNotMultipart) {
			c.failure(w, r, services.ErrInvalidFilter)
			return
		}
		if r.MultipartForm != nil {
			defer r.MultipartForm.RemoveAll()
		}
		if e := r.ParseForm(); e != nil {
			c.failure(w, r, services.ErrInvalidFilter)
			return
		}
		cmd.Action = r.PostForm.Get("action")
		cmd.RequestKey = r.PostForm.Get("request_key")
		cmd.Source = r.PostForm.Get("source")
		cmd.Reason = r.PostForm.Get("reason")
		cmd.SourceFingerprint = r.PostForm.Get("source_fingerprint")
		var e error
		cmd.Revision, e = strconv.ParseInt(r.PostForm.Get("revision"), 10, 64)
		if e != nil {
			c.failure(w, r, services.ErrInvalidFilter)
			return
		}
		cmd.VersionID, _ = strconv.ParseInt(r.PostForm.Get("version_id"), 10, 64)
		cmd.PreviewID, _ = strconv.ParseInt(r.PostForm.Get("preview_id"), 10, 64)
		cmd.Fields = map[string]string{}
		for k, v := range r.PostForm {
			if strings.HasPrefix(k, "field_") && len(v) > 0 {
				field := strings.TrimPrefix(k, "field_")
				blankNumeric := false
				for _, n := range imagerepair.NumericFields {
					if field == n && strings.TrimSpace(v[0]) == "" {
						blankNumeric = true
					}
				}
				if !blankNumeric {
					cmd.Fields[field] = v[0]
				}
			}
		}
		cmd.Recipe = json.RawMessage(r.PostForm.Get("recipe"))
		cmd.Detections = json.RawMessage(r.PostForm.Get("detections"))
		cmd.Suggestions = json.RawMessage(r.PostForm.Get("suggestions"))
		cmd.Review.Rating, _ = strconv.Atoi(r.PostForm.Get("rating"))
		cmd.Review.Usable = r.PostForm.Get("usable") == "1"
		cmd.Review.NeedsEdit = r.PostForm.Get("needs_edit") == "1"
		cmd.Review.Vehicles = r.PostForm.Get("vehicles")
		cmd.Review.Flags = r.PostForm["flags"]
		if r.MultipartForm != nil {
			if originals := r.MultipartForm.File["original_image"]; len(originals) > 1 {
				c.failure(w, r, services.ErrInvalidFilter)
				return
			} else if len(originals) == 1 {
				f, e := originals[0].Open()
				if e != nil {
					c.failure(w, r, e)
					return
				}
				defer f.Close()
				originalReader = f
			}
		}
		if r.MultipartForm != nil {
			if files := r.MultipartForm.File["image"]; len(files) > 1 {
				c.failure(w, r, services.ErrInvalidFilter)
				return
			} else if len(files) == 1 {
				f, e := files[0].Open()
				if e != nil {
					c.failure(w, r, e)
					return
				}
				defer f.Close()
				reader = f
				name = files[0].Filename
			}
		}
	}
	result, e := c.images.Save(r.Context(), a, pathID(r), repairUnit(r), cmd, name, reader, originalReader)
	if e != nil {
		var v *services.ValidationError
		if errors.As(e, &v) {
			if isAPI(r) {
				c.JSON(w, 422, map[string]any{"error": "Review the highlighted fields.", "fields": v.Fields})
				return
			}
			d, err := c.images.Page(r.Context(), a, pathID(r), models.ImageRepairQuery{UnitID: repairUnit(r), Scope: "all"}, 1)
			if err == nil {
				for k, v := range cmd.Fields {
					d.Current.Values[k] = v
				}
				d.RequestKey = cmd.RequestKey
				w.WriteHeader(422)
				c.Render(w, r, pages.ImageRepairPage(d, v.Fields))
				return
			}
		}
		c.failure(w, r, e)
		return
	}
	if isAPI(r) {
		c.JSON(w, 200, map[string]any{"data": result})
		return
	}
	session.FromContext(r.Context()).SetFlash("success", "Inventory correction saved with retained history.")
	target := fmt.Sprintf("/campaigns/%d/image-repair/%d?scope=all", pathID(r), repairUnit(r))
	if r.PostForm.Get("next") == "1" {
		target = fmt.Sprintf("/campaigns/%d/image-repair", pathID(r))
	}
	c.Redirect(w, r, target, 303)
}
