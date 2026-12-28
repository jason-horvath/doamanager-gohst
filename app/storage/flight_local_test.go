package storage

import (
	"bytes"
	"context"
	"encoding/base64"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func TestFlightFilesKeepVersionsAndServeOnlyRootedKnownFiles(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	if e := os.MkdirAll(filepath.Join(root, "documents", "creative"), 0700); e != nil {
		t.Fatal(e)
	}
	legacy, e := NewActivityLocal(root)
	if e != nil {
		t.Fatal(e)
	}
	defer legacy.Close()
	store, e := NewFlightLocal(t.TempDir(), legacy)
	if e != nil {
		t.Fatal(e)
	}
	defer store.Close()
	png, _ := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+jRZkAAAAASUVORK5CYII=")
	first, e := store.Put(ctx, "first.png", bytes.NewReader(png))
	if e != nil || first.Width != 1 || first.Height != 1 {
		t.Fatal(first, e)
	}
	second, e := store.Put(ctx, "second.png", bytes.NewReader(png))
	if e != nil || first.StorageKey != second.StorageKey {
		t.Fatal("immutable content key changed", e)
	}
	file, _, e := store.Open(ctx, first.StorageKey)
	if e != nil {
		t.Fatal(e)
	}
	content, e := io.ReadAll(file)
	file.Close()
	if e != nil || !bytes.Equal(content, png) {
		t.Fatal("creative bytes changed")
	}
	if _, e = store.Put(ctx, "bad.png", bytes.NewReader([]byte("<html>unsafe</html>"))); e == nil {
		t.Fatal("active upload accepted")
	}
	if e = os.WriteFile(filepath.Join(root, "documents", "creative", "original.tif"), []byte("II*\x00\x08\x00\x00\x00legacy"), 0600); e != nil {
		t.Fatal(e)
	}
	file, info, e := store.Open(ctx, "documents/creative/original.tif")
	if e != nil {
		t.Fatal("legacy TIFF unavailable", e)
	}
	file.Close()
	if info.MIME != "image/tiff" {
		t.Fatal(info.MIME)
	}
	if e = os.WriteFile(filepath.Join(root, "documents", "creative", "extensionless"), []byte("source artwork retained"), 0600); e != nil {
		t.Fatal(e)
	}
	file, info, e = store.Open(ctx, "documents/creative/extensionless")
	if e != nil {
		t.Fatal(e)
	}
	file.Close()
	if info.MIME != "application/octet-stream" {
		t.Fatal("unknown source should download", info.MIME)
	}
	outside := filepath.Join(t.TempDir(), "outside.pdf")
	_ = os.WriteFile(outside, []byte("%PDF-1.7"), 0600)
	_ = os.Symlink(outside, filepath.Join(root, "documents", "creative", "escape.pdf"))
	for _, key := range []string{"documents/creative/escape.pdf", "../.env", "native/../../.env"} {
		if f, _, e := store.Open(ctx, key); e == nil {
			f.Close()
			t.Fatal("escaped creative root", key)
		}
	}
}
