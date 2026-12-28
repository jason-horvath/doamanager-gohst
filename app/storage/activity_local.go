package storage

import (
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"gohst/app/activity"
	"gohst/app/services"
)

// Rooted local adapter is read-only and only serves known document keys. A GCS
// implementation can satisfy the same port without changing feed services.
type ActivityLocal struct{ root *os.Root }

func NewActivityLocal(directory string) (*ActivityLocal, error) {
	if directory == "" {
		return &ActivityLocal{}, nil
	}
	r, err := os.OpenRoot(directory)
	return &ActivityLocal{r}, err
}
func (s *ActivityLocal) Available(ctx context.Context, keys []string) map[string]bool {
	r := map[string]bool{}
	for _, key := range keys {
		f, _, err := s.Open(ctx, key)
		if err == nil {
			r[key] = true
			f.Close()
		}
	}
	return r
}
func (s *ActivityLocal) Open(ctx context.Context, key string) (services.ActivityAsset, services.ActivityAssetInfo, error) {
	var result services.ActivityAssetInfo
	if ctx.Err() != nil {
		return nil, result, ctx.Err()
	}
	if s.root == nil || key == "" || activity.AssetKey(key) != key {
		return nil, result, os.ErrNotExist
	}
	f, err := s.root.Open(key)
	// Local legacy checkouts contain both documents/ and the deployed DOA/documents/ tree.
	// Resolve only these explicit aliases beneath the same traversal-resistant root.
	if os.IsNotExist(err) {
		f, err = s.root.Open("DOA/" + key)
	}
	if err != nil {
		return nil, result, os.ErrNotExist
	}
	fail := func() (services.ActivityAsset, services.ActivityAssetInfo, error) {
		f.Close()
		return nil, result, os.ErrNotExist
	}
	stat, err := f.Stat()
	if err != nil || !stat.Mode().IsRegular() || stat.Size() > 128<<20 {
		return fail()
	}
	var sample [512]byte
	n, err := f.Read(sample[:])
	if err != nil && err != io.EOF {
		return fail()
	}
	mime := http.DetectContentType(sample[:n])
	ext := strings.ToLower(filepath.Ext(key))
	image := strings.HasPrefix(mime, "image/") && (mime == "image/jpeg" || mime == "image/png" || mime == "image/gif" || mime == "image/webp")
	if ext == ".jpg" || ext == ".jpeg" || ext == ".png" || ext == ".gif" || ext == ".webp" {
		if !image {
			return fail()
		}
	}
	if !image && mime != "application/pdf" && mime != "application/zip" && mime != "application/octet-stream" && !strings.HasPrefix(mime, "text/plain") {
		return fail()
	}
	if _, err = f.Seek(0, io.SeekStart); err != nil {
		return fail()
	}
	return f, services.ActivityAssetInfo{Name: stat.Name(), Size: stat.Size(), Modified: stat.ModTime(), MIME: mime}, nil
}

func (s *ActivityLocal) Close() error {
	if s.root != nil {
		return s.root.Close()
	}
	return nil
}
