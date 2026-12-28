package storage

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"gohst/app/models"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Grid artifacts use a separate private content-addressed store. Opaque
// office/archive formats are preserved and served only as attachments.
type GridLocal struct{ *FlightLocal }

func (s *GridLocal) Put(ctx context.Context, name string, reader io.Reader) (models.FlightAsset, error) {
	var a models.FlightAsset
	if e := ctx.Err(); e != nil {
		return a, e
	}
	payload, e := io.ReadAll(io.LimitReader(reader, (128<<20)+1))
	if e != nil {
		return a, e
	}
	if len(payload) == 0 || len(payload) > 128<<20 {
		return a, errors.New("Upload a nonempty file up to 128 MB.")
	}
	name = filepath.Base(strings.ReplaceAll(name, "\\", "/"))
	name = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, name)
	if !utf8.ValidString(name) || name == "." || name == "" {
		return a, errors.New("Provide a valid file name.")
	}
	for len(name) > 200 {
		_, n := utf8.DecodeLastRuneInString(name)
		name = name[:len(name)-n]
	}
	hash := sha256.Sum256(payload)
	digest := hex.EncodeToString(hash[:])
	var token [16]byte
	if _, e = rand.Read(token[:]); e != nil {
		return a, e
	}
	temporary := ".document-" + hex.EncodeToString(token[:])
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
	if e = s.root.Rename(temporary, digest); e != nil {
		return a, e
	}
	mime := http.DetectContentType(payload)
	return models.FlightAsset{StorageKey: "native/" + digest, Name: name, MIME: mime, Size: int64(len(payload)), Digest: digest}, nil
}
