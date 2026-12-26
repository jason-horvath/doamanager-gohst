package maildelivery

import (
	"bytes"
	"encoding/json"
	"gohst/app/confirmation"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net/mail"
	"strings"
	"testing"
	"time"
)

func TestFrozenConfirmationMessage(t *testing.T) {
	payload, _ := json.Marshal(Payload{Path: "/portal/companies/2/campaigns/1/confirmations?kind=hold", Message: "<script>alert('not markup')</script>\nKeep the captured dates", Due: "2030-01-15 12:00:00", Hold: "2030-01-31", Rows: []Item{{ID: 10, Generation: 1, Question: confirmation.Question{Number: "UNIT-ONE", Market: "Example", VendorCost: "90.00", QuotedCost: "100.00", Windows: []confirmation.Window{{Start: "2030-01-01", End: "2030-01-28"}}}}}})
	n := Notice{ID: 11, RequestID: 20, CompanyID: 2, CampaignID: 1, Kind: "hold", Campaign: "Sample campaign", Name: "Renée Example", Email: "recipient@example.invalid", Subject: "Please confirm holds", CreatedAt: time.Date(2026, 12, 15, 1, 0, 0, 0, time.UTC), Payload: payload}
	config := Config{From: "sender@example.invalid", Name: "DOA Manager", PortalURL: "https://vendor.example.invalid", Composition: "frozen"}
	m, e := Render(n, config)
	if e != nil {
		t.Fatal(e)
	}
	again, e := Render(n, config)
	if e != nil || !bytes.Equal(m.MIME, again.MIME) {
		t.Fatal("exact deterministic retained bytes", e)
	}
	if strings.Contains(m.HTML, "<script>") || !strings.Contains(m.HTML, "&lt;script&gt;") || strings.Contains(m.HTML, "privateKey") {
		t.Fatal("unsafe body")
	}
	parsed, e := mail.ReadMessage(bytes.NewReader(m.MIME))
	if e != nil {
		t.Fatal(e)
	}
	if parsed.Header.Get("To") == "" || parsed.Header.Get("Bcc") != "" || parsed.Header.Get("Cc") != "" || parsed.Header.Get("Message-ID") != m.MessageID {
		t.Fatal("envelope headers")
	}
	_, params, e := mime.ParseMediaType(parsed.Header.Get("Content-Type"))
	if e != nil {
		t.Fatal(e)
	}
	parts := multipart.NewReader(parsed.Body, params["boundary"])
	count := 0
	for {
		p, e := parts.NextRawPart()
		if e == io.EOF {
			break
		}
		if e != nil {
			t.Fatal(e)
		}
		body, e := io.ReadAll(quotedprintable.NewReader(p))
		if e != nil {
			t.Fatal(e)
		}
		if !bytes.Contains(body, []byte("https://vendor.example.invalid/portal/companies/2/campaigns/1/confirmations?kind=hold")) {
			t.Fatal("authenticated exact portal link missing")
		}
		count++
	}
	if count != 2 {
		t.Fatal("missing text/HTML alternative")
	}
	n.Email = "one@example.invalid,two@example.invalid"
	if _, e = Render(n, config); e == nil {
		t.Fatal("multiple recipients accepted")
	}
	n.Email = "recipient@example.invalid"
	n.Subject = "bad\r\nBcc: evil@example.invalid"
	if _, e = Render(n, config); e == nil {
		t.Fatal("header injection accepted")
	}
}
