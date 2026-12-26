package maildelivery

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"io"
	"mime"
	"mime/multipart"
	"net/mail"
	"strings"
	"testing"
	"time"
)

func TestCapturedAttachments(t *testing.T) {
	cfg := Config{From: "sender@example.invalid", Name: "DOA", ReplyTo: "reply@example.invalid", PortalURL: "https://vendor.example.invalid", Composition: "stable", Provider: "sendgrid", BindKey: "private"}
	n := Notice{ID: 5, CreatedAt: time.Date(2026, 12, 15, 1, 0, 0, 0, time.UTC), Name: "Vendor", Email: "vendor@example.invalid", Subject: "Review files", RequestID: 3}
	base, e := assemble(n, cfg, "Text alternative", "<p>HTML alternative</p>", "rfp")
	if e != nil {
		t.Fatal(e)
	}
	raw := []byte("%PDF-1.4\x00\xff original\n")
	second := []byte("state,quantity\nNY,4\n")
	refs := []AttachmentBytes{{File: Attachment{FileID: 7, DocumentID: 2, LinkID: 1, Name: "Specification ü.pdf", MIME: "application/pdf", Size: int64(len(raw)), Digest: Digest(raw)}, Data: raw}, {File: Attachment{FileID: 8, DocumentID: 3, LinkID: 2, Name: "Locations.csv", MIME: "text/csv", Size: int64(len(second)), Digest: Digest(second)}, Data: second}}
	captured, e := Attach(base, refs, cfg)
	if e != nil {
		t.Fatal(e)
	}
	again, e := Attach(base, refs, cfg)
	if e != nil || !bytes.Equal(captured.MIME, again.MIME) || !bytes.Equal(captured.ProviderRequest, again.ProviderRequest) {
		t.Fatal("Capture not deterministic", e)
	}
	parsed, e := mail.ReadMessage(bytes.NewReader(captured.MIME))
	if e != nil {
		t.Fatal(e)
	}
	if parsed.Header.Get("To") != "\"Vendor\" <vendor@example.invalid>" || parsed.Header.Get("Message-ID") != base.MessageID || parsed.Header.Get("Reply-To") != cfg.ReplyTo {
		t.Fatal("Recipient/header changed", parsed.Header)
	}
	kind, params, _ := mime.ParseMediaType(parsed.Header.Get("Content-Type"))
	if kind != "multipart/mixed" {
		t.Fatal(kind)
	}
	parts := multipart.NewReader(parsed.Body, params["boundary"])
	first, e := parts.NextPart()
	if e != nil {
		t.Fatal(e)
	}
	alternativeKind, alternativeParams, _ := mime.ParseMediaType(first.Header.Get("Content-Type"))
	if alternativeKind != "multipart/alternative" {
		t.Fatal(alternativeKind)
	}
	alternatives := multipart.NewReader(first, alternativeParams["boundary"])
	for _, expected := range []string{"Text alternative", "<p>HTML alternative</p>"} {
		p, e := alternatives.NextPart()
		if e != nil {
			t.Fatal(e)
		}
		body, _ := io.ReadAll(p)
		if string(body) != expected {
			t.Fatal("Alternative body changed", string(body))
		}
	}
	for _, file := range refs {
		part, e := parts.NextRawPart()
		if e != nil {
			t.Fatal(e)
		}
		_, p, _ := mime.ParseMediaType(part.Header.Get("Content-Disposition"))
		if p["filename"] != file.File.Name {
			t.Fatal("Unicode filename lost")
		}
		body, e := io.ReadAll(base64.NewDecoder(base64.StdEncoding, part))
		if e != nil || !bytes.Equal(body, file.Data) {
			t.Fatal("Actual MIME file bytes differ", e)
		}
		_, download, e := ExtractAttachment(captured, file.File.FileID)
		if e != nil || !bytes.Equal(download, file.Data) {
			t.Fatal("Retained download differs", e)
		}
	}
	var api struct {
		Attachments []struct{ Content, Filename, Type, Disposition string }
	}
	if e = json.Unmarshal(captured.ProviderRequest, &api); e != nil {
		t.Fatal(e)
	}
	if len(api.Attachments) != 2 {
		t.Fatal("Missing API attachments")
	}
	for i, f := range api.Attachments {
		actual, _ := base64.StdEncoding.DecodeString(f.Content)
		if !bytes.Equal(actual, refs[i].Data) || f.Filename != refs[i].File.Name || f.Disposition != "attachment" {
			t.Fatal("API content differs")
		}
	}
	if captured.Correlation == base.Correlation || captured.Digest == base.Digest || captured.RequestDigest != Digest(captured.ProviderRequest) {
		t.Fatal("Attachment bytes not bound to provider correlation")
	}
	if _, e = Attach(base, []AttachmentBytes{refs[0], refs[0]}, cfg); e == nil {
		t.Fatal("Duplicate file accepted")
	}
	bad := refs[0]
	bad.Data = []byte("corrupt")
	if _, e = Attach(base, []AttachmentBytes{bad}, cfg); e == nil {
		t.Fatal("Corrupt bytes accepted")
	}
	oversize := AttachmentBytes{File: Attachment{FileID: 9, Name: "huge.bin", Size: MaxAttachmentBytes + 1, MIME: "application/octet-stream"}, Data: []byte(strings.Repeat("x", MaxAttachmentBytes+1))}
	oversize.File.Digest = Digest(oversize.Data)
	if _, e = Attach(base, []AttachmentBytes{oversize}, cfg); e == nil {
		t.Fatal("Oversized bytes accepted")
	}
	unchanged, e := Attach(base, nil, cfg)
	if e != nil || !bytes.Equal(unchanged.MIME, base.MIME) {
		t.Fatal("Unattached old capture changed")
	}
}
