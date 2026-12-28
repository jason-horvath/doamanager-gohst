package storage

import (
	"context"
	"gohst/app/mailoperations"
	"os"
	"path/filepath"
	"testing"
)

func TestRootedArchiveCopy(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	f, e := NewFlightLocal(t.TempDir(), nil)
	if e != nil {
		t.Fatal(e)
	}
	defer f.Close()
	copy := ArchiveCopy{Files: &DocumentLocal{f}}
	raw := []byte("%PDF-1.4 retained original")
	os.WriteFile(filepath.Join(root, "original.pdf"), raw, 0600)
	os.WriteFile(filepath.Join(outside, "secret.pdf"), raw, 0600)
	os.Symlink(filepath.Join(outside, "secret.pdf"), filepath.Join(root, "escape.pdf"))
	for _, v := range []struct {
		path  string
		size  int64
		state string
	}{{"original.pdf", int64(len(raw)), "copied"}, {"original.pdf", 123, "size_mismatch"}, {"missing.pdf", 0, "missing"}, {"../secret.pdf", 0, "unsafe"}, {"/etc/passwd", 0, "unsafe"}, {"https://example.com/file", 0, "unsafe"}, {"escape.pdf", 0, "missing"}} {
		t.Run(v.path, func(t *testing.T) {
			a, state, _, e := copy.Copy(context.Background(), root, mailoperations.AssetTarget{Path: v.path, Name: "original.pdf", Expected: v.size})
			if e != nil || state != v.state {
				t.Fatal(state, e)
			}
			if state == "copied" && (len(a.Digest) != 64 || a.Size != int64(len(raw))) {
				t.Fatal("Missing file integrity")
			}
		})
	}
	if e := copy.CheckRoot("/"); e == nil {
		t.Fatal("Unbounded root permitted")
	}
	after, _ := os.ReadFile(filepath.Join(root, "original.pdf"))
	if string(after) != string(raw) {
		t.Fatal("Source modified")
	}
}
