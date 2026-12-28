package storage

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDownloadStoragePublicationAndRetention(t *testing.T) {
	root := t.TempDir()
	s, e := NewDownloadLocal(root)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	ctx := context.Background()
	a, e := s.Put(ctx, "photos.zip", strings.NewReader("original bytes"))
	if e != nil {
		t.Fatal(e)
	}
	f, _, e := s.Open(ctx, a.StorageKey)
	if e != nil {
		t.Fatal(e)
	}
	old := time.Now().Add(-25 * time.Hour)
	if e = os.Chtimes(filepath.Join(root, a.StorageKey), old, old); e != nil {
		t.Fatal(e)
	}
	if e = s.Prune(ctx, map[string]bool{a.StorageKey: true}); e != nil {
		t.Fatal(e)
	}
	if e = s.Prune(ctx, map[string]bool{}); e != nil {
		t.Fatal(e)
	}
	if _, _, e = s.Open(ctx, a.StorageKey); e == nil {
		t.Fatal("expired file retained")
	}
	raw, e := io.ReadAll(f)
	f.Close()
	if e != nil || string(raw) != "original bytes" {
		t.Fatal("already-open download interrupted", e)
	}
	if _, _, e = s.Open(ctx, "../../etc/passwd"); e == nil {
		t.Fatal("unsafe path")
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, e = s.Put(cancelled, "cancel.zip", strings.NewReader("incomplete")); e == nil {
		t.Fatal("cancelled publication")
	}
	entries, _ := os.ReadDir(root)
	if len(entries) != 0 {
		t.Fatal("partial files visible")
	}
}
