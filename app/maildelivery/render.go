package maildelivery

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"gohst/app/confirmation"
	"html/template"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net/mail"
	"net/textproto"
	"net/url"
	"strings"
)

type Item struct {
	ID         int64                 `json:"id"`
	Generation int                   `json:"generation"`
	Question   confirmation.Question `json:"question"`
}
type Payload struct {
	Path    string `json:"portal_path"`
	Message string `json:"message"`
	Rows    []Item `json:"rows"`
	Due     string `json:"response_due"`
	Hold    string `json:"hold_until"`
}

var emailTemplate = template.Must(template.New("notice").Parse(`<!doctype html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"></head><body style="margin:0;background:#f3f6fa;color:#182234;font:15px Arial,sans-serif"><main style="max-width:760px;margin:24px auto;background:white;border:1px solid #dce4ef;border-radius:12px;padding:28px"><p style="font-size:12px;letter-spacing:2px;color:#2277a5">DIGITAL OUTDOOR ADVERTISING</p><h1 style="font-size:26px">{{.Title}}</h1><h2 style="font-size:20px">{{.Campaign}}</h2><p>Hello {{.Name}},</p><p style="white-space:pre-wrap">{{.Message}}</p><p><b>Respond by:</b> {{.Due}} Eastern{{if .Hold}}<br><b>Hold through:</b> {{.Hold}} (end of day Eastern){{end}}</p><p><a href="{{.Link}}" style="display:inline-block;background:#123451;color:white;text-decoration:none;padding:13px 20px;border-radius:8px">Review and respond securely</a></p><p style="color:#526277">Sign in with your authorized vendor account. This link does not grant access by itself.</p><table style="width:100%;border-collapse:collapse;font-size:13px"><thead><tr style="background:#eef4f8"><th style="padding:10px;text-align:left">Unit / market</th><th style="padding:10px;text-align:left">Flight dates</th><th style="padding:10px;text-align:left">Vendor period cost</th></tr></thead><tbody>{{range .Rows}}<tr><td style="padding:10px;border-bottom:1px solid #e2e8f0">{{.Question.Number}}<br>{{.Question.Market}} · {{.Question.Format}}</td><td style="padding:10px;border-bottom:1px solid #e2e8f0">{{range .Question.Windows}}{{.Start}} – {{.End}}<br>{{else}}{{.Question.Start}} – {{.Question.End}}{{end}}</td><td style="padding:10px;border-bottom:1px solid #e2e8f0">{{.Question.VendorCost}}{{if .Question.QuotedCost}}<br><small>Original quote (4-week equivalent): {{.Question.QuotedCost}}</small>{{end}}<br><small>Spots: {{.Question.Spots}}</small></td></tr>{{end}}</tbody></table><p style="font-size:12px;color:#526277">This email requests a response to the captured questions. It does not issue or amend a contract. If these details have changed, contact your campaign coordinator for a new request.</p><p style="font-size:12px;word-break:break-all">Secure portal: {{.Link}}</p></main></body></html>`))

// Render accepts only typed vendor-visible question fields; arbitrary payload keys never become mail.
func Render(n Notice, c Config) (Message, error) {
	if n.Kind == "staff_copy" {
		return RenderCoordination(n, c)
	}
	if n.Kind == "rfp" {
		return RenderRFP(n, c)
	}
	var p Payload
	if json.Unmarshal(n.Payload, &p) != nil || len(p.Rows) < 1 || len(p.Rows) > 5000 || !SingleAddress(n.Email) || !SingleAddress(c.From) || !Text(n.Subject, 250) || strings.ContainsAny(n.Subject, "\r\n") {
		return Message{}, ErrInvalid
	}
	expected := fmt.Sprintf("/portal/companies/%d/campaigns/%d/confirmations?kind=%s", n.CompanyID, n.CampaignID, n.Kind)
	if p.Path != expected || !Text(p.Message, 10000) || !Text(n.Name, 250) || strings.ContainsAny(n.Name, "\r\n") || !Text(n.Campaign, 500) {
		return Message{}, ErrInvalid
	}
	u, e := url.Parse(c.PortalURL)
	if e != nil || u.Host == "" {
		return Message{}, ErrInvalid
	}
	link := strings.TrimRight(c.PortalURL, "/") + p.Path
	title := "Please confirm availability"
	if n.Kind == "hold" {
		title = "Please confirm holds"
	}
	data := struct {
		Title, Campaign, Name, Message, Due, Hold, Link string
		Rows                                            []Item
	}{title, n.Campaign, n.Name, p.Message, p.Due, p.Hold, link, p.Rows}
	var html bytes.Buffer
	if e = emailTemplate.Execute(&html, data); e != nil {
		return Message{}, e
	}
	var text strings.Builder
	fmt.Fprintf(&text, "%s\n%s\n\nHello %s,\n\n%s\n\nRespond by: %s Eastern\n", title, n.Campaign, n.Name, p.Message, p.Due)
	if p.Hold != "" {
		fmt.Fprintf(&text, "Hold through: %s (end of day Eastern)\n", p.Hold)
	}
	fmt.Fprintf(&text, "\nReview and respond securely: %s\nSign in with your authorized vendor account.\n\n", link)
	for _, i := range p.Rows {
		fmt.Fprintf(&text, "%s · %s · %s\n", i.Question.Number, i.Question.Market, i.Question.Format)
		for _, w := range i.Question.Windows {
			fmt.Fprintf(&text, "  %s – %s\n", w.Start, w.End)
		}
		fmt.Fprintf(&text, "  Vendor period cost: %s; original quote (4-week equivalent): %s; spots: %s\n", i.Question.VendorCost, i.Question.QuotedCost, i.Question.Spots)
	}
	text.WriteString("\nThis request does not issue or amend a contract. Contact your campaign coordinator if the captured details changed.\n")
	return assemble(n, c, text.String(), html.String(), "confirmation")
}

func assemble(n Notice, c Config, text, html, prefix string) (Message, error) {
	u, e := url.Parse(c.PortalURL)
	if e != nil || u.Host == "" {
		return Message{}, ErrInvalid
	}
	id := "<" + prefix + "-" + Hash([]any{n.ID, n.CreatedAt, n.RequestID})[:40] + "@" + u.Hostname() + ">"
	m := Message{From: c.From, To: n.Email, Subject: n.Subject, MessageID: id, Text: text, HTML: html, Composition: c.Composition}
	var wire bytes.Buffer
	from := (&mail.Address{Name: c.Name, Address: c.From}).String()
	to := (&mail.Address{Name: n.Name, Address: n.Email}).String()
	fmt.Fprintf(&wire, "From: %s\r\nTo: %s\r\nSubject: %s\r\nDate: %s\r\nMessage-ID: %s\r\nMIME-Version: 1.0\r\n", from, to, mime.QEncoding.Encode("UTF-8", n.Subject), n.CreatedAt.UTC().Format("Mon, 02 Jan 2006 15:04:05 -0700"), id)
	if c.ReplyTo != "" {
		fmt.Fprintf(&wire, "Reply-To: %s\r\n", c.ReplyTo)
	}
	// A deterministic boundary makes reviewed captures and exact retries byte-identical.
	multi := multipart.NewWriter(&wire)
	boundary := "doa-" + base64.RawURLEncoding.EncodeToString([]byte(Hash([]any{n.ID, n.RequestID, c.Composition, m.Text, m.HTML})[:32]))
	_ = multi.SetBoundary(boundary)
	fmt.Fprintf(&wire, "Content-Type: multipart/alternative; boundary=%q\r\n\r\n", boundary)
	for _, part := range []struct{ kind, body string }{{"text/plain", m.Text}, {"text/html", m.HTML}} {
		h := textproto.MIMEHeader{}
		h.Set("Content-Type", part.kind+"; charset=UTF-8")
		h.Set("Content-Transfer-Encoding", "quoted-printable")
		out, err := multi.CreatePart(h)
		if err != nil {
			return m, err
		}
		q := quotedprintable.NewWriter(out)
		if _, err = q.Write([]byte(part.body)); err != nil {
			return m, err
		}
		if err = q.Close(); err != nil {
			return m, err
		}
	}
	if e = multi.Close(); e != nil {
		return m, e
	}
	m.MIME = wire.Bytes()
	if len(m.MIME) > 2<<20 {
		return m, fmt.Errorf("This message exceeds the 2 MiB mail limit; request fewer rows")
	}
	m.Digest = Digest(m.MIME)
	if c.Provider == "sendgrid" {
		if err := FreezeSendGrid(&m, c); err != nil {
			return m, err
		}
	}
	return m, nil
}
