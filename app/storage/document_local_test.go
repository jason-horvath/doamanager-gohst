package storage

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDocumentOriginalBytesNamesAndRootBoundary(t *testing.T) {
	root := t.TempDir()
	legacy, e := NewActivityLocal(root)
	if e != nil {
		t.Fatal(e)
	}
	defer legacy.Close()
	local, e := NewFlightLocal(t.TempDir(), legacy)
	if e != nil {
		t.Fatal(e)
	}
	defer local.Close()
	store := &DocumentLocal{FlightLocal: local}
	ctx := context.Background()
	payload := []byte("Unit,Rate\nA1,123.4500\nB2,-20.50\n")
	file, e := store.Put(ctx, `../../untrusted\vendor-rates.csv`, bytes.NewReader(payload))
	if e != nil {
		t.Fatal(e)
	}
	if file.Name != "vendor-rates.csv" || len(file.Digest) != 64 {
		t.Fatal(file)
	}
	f, info, e := store.Open(ctx, file.StorageKey)
	if e != nil {
		t.Fatal(e)
	}
	got, e := io.ReadAll(f)
	f.Close()
	if e != nil || !bytes.Equal(payload, got) || info.Size != int64(len(payload)) {
		t.Fatal("file bytes changed", e)
	}
	again, e := store.Put(ctx, "another-name.csv", bytes.NewReader(payload))
	if e != nil || again.StorageKey != file.StorageKey || again.Name == file.Name {
		t.Fatal("content addressing lost logical names", e)
	}
	if _, e = store.Put(ctx, "empty.txt", strings.NewReader("")); e == nil {
		t.Fatal("empty file accepted")
	}
	if _, e = store.Put(ctx, "large.txt", io.LimitReader(zeroDocumentReader{}, (32<<20)+1)); e == nil {
		t.Fatal("oversized file accepted")
	}
	outside := filepath.Join(t.TempDir(), "outside.pdf")
	if e = os.WriteFile(outside, []byte("%PDF-1.4 outside"), 0600); e != nil {
		t.Fatal(e)
	}
	if e = os.Mkdir(filepath.Join(root, "documents"), 0700); e != nil {
		t.Fatal(e)
	}
	if e = os.Symlink(outside, filepath.Join(root, "documents", "escape.pdf")); e != nil {
		t.Fatal(e)
	}
	for _, key := range []string{"../../outside.pdf", "https://example.invalid/private.pdf", "documents/escape.pdf", "native/../outside.pdf"} {
		if f, _, e := store.Open(ctx, key); e == nil {
			f.Close()
			t.Fatal("untrusted path opened", key)
		}
	}
}

type zeroDocumentReader struct{}

func (zeroDocumentReader) Read(p []byte) (int, error) { clear(p); return len(p), nil }
