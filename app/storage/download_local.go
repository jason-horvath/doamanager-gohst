package storage

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"gohst/app/models"
	"gohst/app/services"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type DownloadLocal struct{ root *os.Root }

func NewDownloadLocal(path string) (*DownloadLocal, error) {
	if e := os.MkdirAll(path, 0700); e != nil {
		return nil, e
	}
	r, e := os.OpenRoot(path)
	return &DownloadLocal{r}, e
}
func (s *DownloadLocal) Close() error { return s.root.Close() }

type downloadReader struct {
	ctx context.Context
	r   io.Reader
}

func (r downloadReader) Read(b []byte) (int, error) {
	if e := r.ctx.Err(); e != nil {
		return 0, e
	}
	return r.r.Read(b)
}
func (s *DownloadLocal) Put(ctx context.Context, name string, r io.Reader) (models.FlightAsset, error) {
	var a models.FlightAsset
	var nonce [16]byte
	if _, e := rand.Read(nonce[:]); e != nil {
		return a, e
	}
	tmp := "pending-" + hex.EncodeToString(nonce[:])
	f, e := s.root.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if e != nil {
		return a, e
	}
	defer s.root.Remove(tmp)
	defer f.Close()
	h := sha256.New()
	n, e := io.Copy(io.MultiWriter(f, h), io.LimitReader(downloadReader{ctx, r}, (2<<30)+1))
	if e != nil {
		return a, e
	}
	if n == 0 || n > 2<<30 {
		return a, errors.New("download exceeds the 2 GB archive limit")
	}
	if e = f.Sync(); e != nil {
		return a, e
	}
	if _, e = f.Seek(0, 0); e != nil {
		return a, e
	}
	head := make([]byte, 512)
	read, _ := f.Read(head)
	m := http.DetectContentType(head[:read])
	if e = f.Close(); e != nil {
		return a, e
	}
	if e = ctx.Err(); e != nil {
		return a, e
	}
	key := hex.EncodeToString(h.Sum(nil))
	if e = s.root.Rename(tmp, key); e != nil {
		return a, e
	}
	return models.FlightAsset{Name: filepath.Base(name), StorageKey: key, Digest: key, Size: n, MIME: m}, nil
}
func (s *DownloadLocal) Open(ctx context.Context, key string) (services.ActivityAsset, services.ActivityAssetInfo, error) {
	var info services.ActivityAssetInfo
	if ctx.Err() != nil {
		return nil, info, ctx.Err()
	}
	if len(key) != 64 || strings.Trim(key, "0123456789abcdef") != "" {
		return nil, info, os.ErrNotExist
	}
	f, e := s.root.Open(key)
	if e != nil {
		return nil, info, e
	}
	st, e := f.Stat()
	if e != nil || !st.Mode().IsRegular() {
		f.Close()
		return nil, info, os.ErrNotExist
	}
	return f, services.ActivityAssetInfo{Name: key, Size: st.Size(), Modified: st.ModTime()}, nil
}
func (s *DownloadLocal) Prune(ctx context.Context, live map[string]bool) error {
	dir, e := s.root.Open(".")
	if e != nil {
		return e
	}
	defer dir.Close()
	entries, e := dir.ReadDir(-1)
	if e != nil {
		return e
	}
	for _, v := range entries {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if live[v.Name()] {
			continue
		}
		if len(v.Name()) != 64 && !strings.HasPrefix(v.Name(), "pending-") {
			continue
		}
		st, e := v.Info()
		if e == nil && st.Mode().IsRegular() && time.Since(st.ModTime()) > 24*time.Hour {
			_ = s.root.Remove(v.Name())
		}
	}
	return nil
}

// Only captured download blobs are visible to the campaign renderer.
type DownloadDocuments struct{ Store *DownloadLocal }

func (s *DownloadDocuments) Put(ctx context.Context, n string, r io.Reader) (models.FlightAsset, error) {
	return s.Store.Put(ctx, n, r)
}
func (s *DownloadDocuments) Open(ctx context.Context, k string) (services.ActivityAsset, services.ActivityAssetInfo, error) {
	if !strings.HasPrefix(k, "download/") {
		return nil, services.ActivityAssetInfo{}, os.ErrNotExist
	}
	return s.Store.Open(ctx, strings.TrimPrefix(k, "download/"))
}
