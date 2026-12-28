package storage

import (
	"context"
	"gohst/app/mailoperations"
	"gohst/app/models"
	"gohst/app/services"
	"os"
	"path/filepath"
	"strings"
)

type ArchiveCopy struct{ Files services.DocumentFiles }

func (c *ArchiveCopy) CheckRoot(root string) error {
	if filepath.Clean(root) == string(filepath.Separator) {
		return os.ErrPermission
	}
	r, e := os.OpenRoot(root)
	if e != nil {
		return e
	}
	return r.Close()
}
func (c *ArchiveCopy) Copy(ctx context.Context, root string, t mailoperations.AssetTarget) (models.FlightAsset, string, string, error) {
	key := strings.ReplaceAll(t.Path, "\\", "/")
	if key == "" || strings.ContainsAny(key, "\x00\r\n") || strings.Contains(key, ":") || !filepath.IsLocal(key) || strings.Contains(key, "../") {
		return models.FlightAsset{}, "unsafe", "Source key is not a safe local relative file path.", nil
	}
	r, e := os.OpenRoot(root)
	if e != nil {
		return models.FlightAsset{}, "error", "Source folder is unavailable.", nil
	}
	defer r.Close()
	f, e := r.Open(key)
	if os.IsNotExist(e) && !strings.HasPrefix(key, "DOA/") {
		f, e = r.Open("DOA/" + key)
	}
	if e != nil {
		return models.FlightAsset{}, "missing", "The original file is not available beneath the configured source folder.", nil
	}
	defer f.Close()
	stat, e := f.Stat()
	if e != nil || !stat.Mode().IsRegular() {
		return models.FlightAsset{}, "unsafe", "Source is not a regular accessible file.", nil
	}
	if stat.Size() == 0 || stat.Size() > 32<<20 {
		return models.FlightAsset{}, "size_mismatch", "Source file must contain 1 byte–32 MB.", nil
	}
	if t.Expected > 0 && t.Expected != stat.Size() {
		return models.FlightAsset{}, "size_mismatch", "Source byte count differs from its historical descriptor; review an approved upload.", nil
	}
	a, e := c.Files.Put(ctx, t.Name, f)
	if e != nil {
		return a, "error", "Copy could not be retained.", e
	}
	if a.Size != stat.Size() {
		return models.FlightAsset{}, "size_mismatch", "Source changed while copying; no file binding was created.", nil
	}
	return a, "copied", "Source bytes copied into private content-addressed storage with SHA-256 and size verification.", nil
}
