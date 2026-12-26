package maildelivery

import (
	"bytes"
	"encoding/json"
	"fmt"
	"html/template"
	"net/url"
	"strings"
)

type StaffRecipient struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	Email      string `json:"email"`
	Proof      string `json:"proof"`
	ExistingID int64  `json:"existing_id"`
}
type CoordinationQuery struct {
	Search      string `json:"q"`
	Page        int    `json:"page"`
	HistoryPage int    `json:"history_page"`
}
type CoordinationCommand struct {
	RequestKey   string           `json:"request_key"`
	ParentDigest string           `json:"parent_digest"`
	Recipients   []StaffRecipient `json:"recipients"`
	Note         string           `json:"note"`
	Reason       string           `json:"reason"`
	Acknowledged bool             `json:"acknowledged"`
}
type CoordinationPage struct {
	CampaignID  int64              `json:"campaign_id"`
	NoticeID    int64              `json:"notice_id"`
	Subject     string             `json:"subject"`
	Recipient   string             `json:"recipient"`
	Vendor      string             `json:"vendor"`
	Digest      string             `json:"digest"`
	Captured    bool               `json:"captured"`
	Candidates  []StaffRecipient   `json:"candidates"`
	Copies      []CoordinationCopy `json:"copies"`
	More        bool               `json:"has_more"`
	HistoryMore bool               `json:"history_more"`
	Query       CoordinationQuery  `json:"query"`
	RequestKey  string             `json:"-"`
}
type CoordinationCopy struct {
	ID     int64  `json:"id"`
	Email  string `json:"email"`
	Name   string `json:"name"`
	State  string `json:"state"`
	Actor  string `json:"actor"`
	At     string `json:"at"`
	Note   string `json:"note"`
	Reason string `json:"reason"`
}
type CoordinationResult struct {
	IDs      []int64 `json:"ids"`
	Created  int     `json:"created"`
	Existing int     `json:"existing"`
}
type CoordinationPayload struct {
	ParentID  int64  `json:"parent_id"`
	Digest    string `json:"parent_digest"`
	Subject   string `json:"original_subject"`
	Recipient string `json:"original_recipient"`
	Vendor    string `json:"vendor"`
	Note      string `json:"note"`
	Reason    string `json:"reason"`
}

var coordinationTemplate = template.Must(template.New("coordination").Parse(`<!doctype html><html lang="en"><body style="margin:0;background:#f3f6fa;color:#182234;font:15px Arial,sans-serif"><main style="max-width:720px;margin:24px auto;background:white;border:1px solid #dce4ef;border-radius:12px;padding:28px"><p style="font-size:12px;letter-spacing:2px;color:#2277a5">DOA · INTERNAL COORDINATION</p><h1>Campaign email coordination</h1><h2>{{.Campaign}}</h2><p>Hello {{.Name}},</p><p style="white-space:pre-wrap">{{.Payload.Note}}</p><p><b>Vendor:</b> {{.Payload.Vendor}}<br><b>Original recipient:</b> {{.Payload.Recipient}}<br><b>Original subject:</b> {{.Payload.Subject}}</p><p><a href="{{.Link}}">Open original email, files and current delivery history</a></p><p>This is a separately prepared internal summary. It does not establish that the vendor email was sent, accepted, delivered or read. Sign in with your staff account to inspect the original captured message and current status. Vendor content and attachments have not been forwarded.</p><p style="font-size:12px;word-break:break-all">Original email SHA-256: {{.Payload.Digest}}</p></main></body></html>`))

func RenderCoordination(n Notice, c Config) (Message, error) {
	var p CoordinationPayload
	if json.Unmarshal(n.Payload, &p) != nil || p.ParentID < 1 || len(p.Digest) != 64 || !SingleAddress(p.Recipient) || !SingleAddress(n.Email) || !SingleAddress(c.From) || !Text(n.Subject, 250) || strings.ContainsAny(n.Subject+n.Name, "\r\n") || !Text(n.Name, 250) || !Text(p.Note, 2000) || !Text(p.Reason, 1000) || !Text(p.Subject, 250) || !Text(p.Vendor, 500) || !Text(n.Campaign, 500) {
		return Message{}, ErrInvalid
	}
	origin := strings.TrimRight(c.WorkspaceURL, "/")
	if origin == "" {
		origin = strings.TrimRight(c.PortalURL, "/")
	}
	u, e := url.Parse(origin)
	if e != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Path != "" || (u.Scheme != "https" && u.Scheme != "http") {
		return Message{}, ErrInvalid
	}
	link := origin + fmt.Sprintf("/campaigns/%d/email-queue/delivery/%d", n.CampaignID, p.ParentID)
	data := struct {
		Campaign, Name, Link string
		Payload              CoordinationPayload
	}{n.Campaign, n.Name, link, p}
	var html bytes.Buffer
	if e := coordinationTemplate.Execute(&html, data); e != nil {
		return Message{}, e
	}
	text := fmt.Sprintf("Campaign email coordination\n%s\n\nHello %s,\n\n%s\n\nVendor: %s\nOriginal recipient: %s\nOriginal subject: %s\nOriginal email SHA-256: %s\n\nOpen original email, files and current delivery history: %s\n\nThis separately prepared internal summary does not establish that the vendor email was sent, accepted, delivered or read. Sign in with your staff account. Vendor content and attachments have not been forwarded.\n", n.Campaign, n.Name, p.Note, p.Vendor, p.Recipient, p.Subject, p.Digest, link)
	m, e := assemble(n, c, text, html.String(), "staff-coordination")
	m.WorkspaceURL = origin
	return m, e
}

// CompatibleWorkspace keeps retained staff links bound to the current canonical app origin.
func CompatibleWorkspace(m Message, c Config) bool {
	if m.WorkspaceURL == "" {
		return true
	}
	origin := strings.TrimRight(c.WorkspaceURL, "/")
	if origin == "" {
		origin = strings.TrimRight(c.PortalURL, "/")
	}
	return m.WorkspaceURL == origin
}
