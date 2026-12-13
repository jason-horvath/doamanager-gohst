package integrationconfig

import (
	"bytes"
	"encoding/base64"
	"os"
	"path/filepath"
	"testing"
)

func TestVault(t *testing.T) {
	path := filepath.Join(t.TempDir(), "secret.key")
	v, e := LoadVault("", path, true)
	if e != nil || !v.Ready() {
		t.Fatal(e)
	}
	info, e := os.Stat(path)
	if e != nil || info.Mode().Perm() != 0600 {
		t.Fatal("private master key", e)
	}
	again, e := LoadVault("", path, true)
	if e != nil || again.ID() != v.ID() {
		t.Fatal("key did not persist")
	}
	secret := map[string]string{"gemini_api_key": "fixture-key-never-in-plaintext"}
	a, e := v.Seal(secret)
	if e != nil {
		t.Fatal(e)
	}
	b, _ := v.Seal(secret)
	if bytes.Equal(a, b) || bytes.Contains(a, []byte(secret["gemini_api_key"])) {
		t.Fatal("encryption nonce/plaintext")
	}
	opened, e := v.Open(a, v.ID())
	if e != nil || opened["gemini_api_key"] != secret["gemini_api_key"] {
		t.Fatal(e)
	}
	a[len(a)-1] ^= 1
	if _, e = v.Open(a, v.ID()); e == nil {
		t.Fatal("tampering accepted")
	}
	other, _ := LoadVault(base64.StdEncoding.EncodeToString(make([]byte, 32)), "", false)
	if _, e = other.Open(b, v.ID()); e == nil {
		t.Fatal("wrong key accepted")
	}
	if _, e = LoadVault("not-a-key", "", false); e == nil {
		t.Fatal("malformed master key")
	}
}
