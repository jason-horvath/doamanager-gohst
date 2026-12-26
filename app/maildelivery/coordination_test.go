package maildelivery

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestCoordinationCapturesInternalSummary(t *testing.T) {
	p := CoordinationPayload{ParentID: 42, Digest: strings.Repeat("a", 64), Subject: "Original <subject>", Recipient: "vendor@example.invalid", Vendor: "Vendor & Company", Note: "Review <script>alert(1)</script>", Reason: "Coordinate review"}
	raw, _ := json.Marshal(p)
	n := Notice{ID: 43, CampaignID: 7, RequestID: 42, Kind: "staff_copy", Email: "staff@example.invalid", Name: "Staff", Subject: "Internal coordination", Campaign: "Campaign", Payload: raw, CreatedAt: time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)}
	c := Config{From: "sender@example.invalid", PortalURL: "https://vendor.example.invalid", WorkspaceURL: "https://app.example.invalid", Composition: "fixture"}
	m, e := Render(n, c)
	if e != nil {
		t.Fatal(e)
	}
	if m.To != n.Email || strings.Contains(string(m.MIME), "\r\nCc:") || strings.Contains(m.HTML, "<script>") || !strings.Contains(m.Text, "https://app.example.invalid/campaigns/7/email-queue/delivery/42") || !strings.Contains(m.Text, "does not establish") || len(m.Attachments) != 0 {
		t.Fatal("Internal isolation or summary contract failed")
	}
	second, e := Render(n, c)
	if e != nil || m.Digest != second.Digest {
		t.Fatal("Summary capture is not deterministic", e)
	}
	if !strings.Contains(m.HTML, "&lt;script&gt;") || !strings.Contains(m.HTML, "Vendor &amp; Company") {
		t.Fatal("Summary HTML was not escaped")
	}

	changed := c
	changed.WorkspaceURL = "https://changed.example.invalid"
	if CompatibleWorkspace(m, changed) {
		t.Fatal("Changed staff workspace origin accepted for retained mail")
	}
	c.Provider = "sendgrid"
	c.BindKey = "fixture-correlation-only"
	sg, e := Render(n, c)
	if e != nil {
		t.Fatal(e)
	}
	var request struct {
		Personalizations []struct {
			To  []struct{ Email string }
			Cc  []any
			Bcc []any
		}
		Attachments []any
	}
	if e = json.Unmarshal(sg.ProviderRequest, &request); e != nil {
		t.Fatal(e)
	}
	if len(request.Personalizations) != 1 || len(request.Personalizations[0].To) != 1 || request.Personalizations[0].To[0].Email != n.Email || len(request.Personalizations[0].Cc) > 0 || len(request.Personalizations[0].Bcc) > 0 || len(request.Attachments) > 0 || sg.RequestDigest != Digest(sg.ProviderRequest) {
		t.Fatal("SendGrid staff isolation failed")
	}
	n.Email = "staff@example.invalid\r\nBcc:other@example.invalid"
	if _, e = Render(n, c); e == nil {
		t.Fatal("Recipient injection accepted")
	}
}
