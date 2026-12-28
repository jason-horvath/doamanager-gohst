package storage

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"gohst/app/creative"
	"gohst/app/models"
	"gohst/app/services"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"
)

type FlightLocal struct {
	root   *os.Root
	legacy *ActivityLocal
}

func NewFlightLocal(directory string, legacy *ActivityLocal) (*FlightLocal, error) {
	if e := os.MkdirAll(directory, 0700); e != nil {
		return nil, e
	}
	r, e := os.OpenRoot(directory)
	return &FlightLocal{r, legacy}, e
}
func (s *FlightLocal) Close() error { return s.root.Close() }
func (s *FlightLocal) Put(ctx context.Context, name string, reader io.Reader) (models.FlightAsset, error) {
	a := models.FlightAsset{}
	if ctx.Err() != nil {
		return a, ctx.Err()
	}
	payload, e := io.ReadAll(io.LimitReader(reader, (16<<20)+1))
	if e != nil {
		return a, e
	}
	if len(payload) == 0 || len(payload) > 16<<20 {
		return a, errors.New("Upload a file between one byte and 16 MB.")
	}
	mime := flightMIME(payload)
	switch mime {
	case "image/jpeg", "image/png", "image/gif", "image/webp", "image/tiff", "application/zip", "application/pdf":
	default:
		return a, errors.New("Upload a PNG, JPEG, GIF, WebP, TIFF, PDF or ZIP creative.")
	}
	config, _, decodeError := image.DecodeConfig(bytes.NewReader(payload))
	if mime != "application/pdf" && mime != "application/zip" && mime != "image/tiff" && mime != "image/webp" && decodeError != nil {
		return a, errors.New("The image is not valid.")
	}
	if config.Width > 0 && (config.Width > 30000 || config.Height > 30000 || int64(config.Width)*int64(config.Height) > 100000000) {
		return a, errors.New("Creative dimensions exceed the preview limit.")
	}
	digest := sha256.Sum256(payload)
	hash := hex.EncodeToString(digest[:])

	var token [16]byte
	if _, e = rand.Read(token[:]); e != nil {
		return a, e
	}
	temporary := ".upload-" + hex.EncodeToString(token[:])
	defer s.root.Remove(temporary)
	f, e := s.root.OpenFile(temporary, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return a, e
	}
	_, e = f.Write(payload)
	if e == nil {
		e = f.Sync()
	}
	closeError := f.Close()
	if e == nil {
		e = closeError
	}
	if e != nil {
		return a, e
	}
	if e = s.root.Rename(temporary, hash); e != nil {
		return a, e
	}

	name = filepath.Base(strings.ReplaceAll(name, "\\", "/"))
	if len(name) > 200 {
		for len(name) > 200 {
			_, size := utf8.DecodeLastRuneInString(name)
			name = name[:len(name)-size]
		}
	}

	name = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, name)
	if name == "" || name == "." {
		name = "creative"
	}
	a = models.FlightAsset{Width: config.Width, Height: config.Height, StorageKey: "native/" + hash, Name: name, MIME: mime, Size: int64(len(payload)), Digest: hash}
	return a, nil
}
func (s *FlightLocal) Open(ctx context.Context, key string) (services.ActivityAsset, services.ActivityAssetInfo, error) {
	if !strings.HasPrefix(key, "native/") {
		return s.openLegacy(ctx, creative.SourceAssetKey(key))
	}
	hash := strings.TrimPrefix(key, "native/")
	decoded, e := hex.DecodeString(hash)
	if e != nil || len(decoded) != 32 || strings.Contains(hash, "/") {
		return nil, services.ActivityAssetInfo{}, os.ErrNotExist
	}
	if ctx.Err() != nil {
		return nil, services.ActivityAssetInfo{}, ctx.Err()
	}
	f, e := s.root.Open(hash)
	if e != nil {
		return nil, services.ActivityAssetInfo{}, e
	}
	stat, e := f.Stat()
	if e != nil || !stat.Mode().IsRegular() {
		f.Close()
		return nil, services.ActivityAssetInfo{}, os.ErrNotExist
	}
	var sample [512]byte
	n, e := f.Read(sample[:])
	if e != nil && e != io.EOF {
		f.Close()
		return nil, services.ActivityAssetInfo{}, e
	}
	if _, e = f.Seek(0, 0); e != nil {
		f.Close()
		return nil, services.ActivityAssetInfo{}, e
	}
	return f, services.ActivityAssetInfo{Name: hash, Size: stat.Size(), Modified: stat.ModTime(), MIME: flightMIME(sample[:n])}, nil
}

func flightMIME(payload []byte) string {
	if len(payload) >= 8 && (string(payload[:4]) == "II*\x00" || string(payload[:4]) == "MM\x00*") {
		return "image/tiff"
	}
	return http.DetectContentType(payload)
}
func (s *FlightLocal) openLegacy(ctx context.Context, key string) (services.ActivityAsset, services.ActivityAssetInfo, error) {
	info := services.ActivityAssetInfo{}
	if ctx.Err() != nil {
		return nil, info, ctx.Err()
	}
	if s.legacy == nil || s.legacy.root == nil || creative.SourceAssetKey(key) != key {
		return nil, info, os.ErrNotExist
	}
	f, e := s.legacy.root.Open(key)
	if os.IsNotExist(e) {
		f, e = s.legacy.root.Open("DOA/" + key)
	}
	if e != nil {
		return nil, info, os.ErrNotExist
	}
	stat, e := f.Stat()
	if e != nil || !stat.Mode().IsRegular() {
		f.Close()
		return nil, info, os.ErrNotExist
	}
	var sample [512]byte
	n, e := f.Read(sample[:])
	if e != nil && e != io.EOF {
		f.Close()
		return nil, info, e
	}
	if _, e = f.Seek(0, 0); e != nil {
		f.Close()
		return nil, info, e
	}
	kind := flightMIME(sample[:n])
	switch kind {
	case "image/jpeg", "image/png", "image/gif", "image/webp", "application/pdf", "application/zip", "image/tiff":
	default:
		kind = "application/octet-stream"
	}
	return f, services.ActivityAssetInfo{Name: stat.Name(), Size: stat.Size(), Modified: stat.ModTime(), MIME: kind}, nil
}
