package storage

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestLocalAssetsRejectTraversalSymlinksAndActiveContent(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "documents"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outside, "secret.pdf"), []byte("%PDF-1.7\nprivate"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "secret.pdf"), filepath.Join(root, "documents", "escape.pdf")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "documents", "fake.jpg"), []byte("<html><script>bad()</script></html>"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "documents", "real.pdf"), []byte("%PDF-1.7\nexample"), 0600); err != nil {
		t.Fatal(err)
	}
	adapter, err := NewActivityLocal(root)
	if err != nil {
		t.Fatal(err)
	}
	defer adapter.Close()
	for _, key := range []string{"documents/escape.pdf", "documents/fake.jpg", "../secret.pdf"} {
		f, _, err := adapter.Open(context.Background(), key)
		if err == nil {
			f.Close()
			t.Fatalf("unsafe asset opened: %s", key)
		}
	}
	f, info, err := adapter.Open(context.Background(), "documents/real.pdf")
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
	if info.MIME != "application/pdf" {
		t.Fatal("PDF detected incorrectly")
	}
}

func TestDeployedDOADocumentTree(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "DOA", "documents"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "DOA", "documents", "source.pdf"), []byte("%PDF-1.7\nlegacy"), 0600); err != nil {
		t.Fatal(err)
	}
	adapter, err := NewActivityLocal(root)
	if err != nil {
		t.Fatal(err)
	}
	defer adapter.Close()
	f, info, err := adapter.Open(context.Background(), "documents/source.pdf")
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
	if info.MIME != "application/pdf" {
		t.Fatal("deployed source alias changed content type")
	}
}
