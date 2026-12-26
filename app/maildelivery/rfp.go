package maildelivery

import (
	"bytes"
	"encoding/json"
	"fmt"
	"gohst/app/models"
	"html/template"
	"net/url"
	"strings"
)

type RFPPayload struct {
	Path    string          `json:"portal_path"`
	Message string          `json:"message"`
	Brief   models.RFPBrief `json:"brief"`
}

var rfpTemplate = template.Must(template.New("rfp").Parse(`<!doctype html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"></head><body style="margin:0;background:#f3f6fa;color:#182234;font:15px Arial,sans-serif"><main style="max-width:760px;margin:24px auto;background:white;border:1px solid #dce4ef;border-radius:12px;padding:28px"><p style="font-size:12px;letter-spacing:2px;color:#2277a5">DIGITAL OUTDOOR ADVERTISING</p><h1>Request for proposal</h1><h2>{{.Brief.Name}}</h2><p>Hello {{.Name}},</p><p style="white-space:pre-wrap">{{.Message}}</p><p><b>Client:</b> {{.Brief.Client}}<br><b>Campaign:</b> {{.Brief.Start}} – {{.Brief.End}}<br><b>Respond by:</b> {{.Brief.Due}} Eastern<br><b>Markets:</b> {{.Brief.Markets}}<br><b>Formats:</b> {{.Brief.Formats}}</p>{{if .Brief.Budget}}<p><b>Planning budget:</b> {{.Brief.Budget}}</p>{{end}}{{if .Brief.Coverage}}<p><b>Coverage:</b> {{.Brief.Coverage}}</p>{{end}}{{if .Brief.HardTakeDown}}<p><b>Hard take-down:</b> {{.Brief.HardTakeDown}}</p>{{end}}{{if .Brief.Specifics}}<h3>Campaign specifics</h3><p style="white-space:pre-wrap">{{.Brief.Specifics}}</p>{{end}}{{if .Brief.Audience}}<h3>Target audience</h3><p style="white-space:pre-wrap">{{.Brief.Audience}}</p>{{end}}{{range .Brief.Fields}}<p style="white-space:pre-wrap"><b>{{.Label}}:</b> {{.Content}}</p>{{end}}{{if .Brief.Flights}}<h3>Requested flights</h3><ul>{{range .Brief.Flights}}<li>{{.Start}} – {{.End}}</li>{{end}}</ul>{{end}}<p><a href="{{.Link}}" style="display:inline-block;background:#123451;color:white;text-decoration:none;padding:13px 20px;border-radius:8px">Review RFP and quote availability</a></p><p>Sign in with your authorized vendor account. This link does not grant access by itself.</p><p style="font-size:12px;color:#526277">Campaign information is confidential and must stay within your organization. This request is not a purchase order or a contract. Submit pricing and availability through the secure portal. Contact your campaign coordinator if these captured details changed.</p><p style="word-break:break-all">{{.Link}}</p></main></body></html>`))

func RenderRFP(n Notice, c Config) (Message, error) {
	var p RFPPayload
	if json.Unmarshal(n.Payload, &p) != nil || p.Path != fmt.Sprintf("/portal/companies/%d/rfps/%d", n.CompanyID, n.RequestID) || !SingleAddress(n.Email) || !SingleAddress(c.From) || !Text(n.Subject, 250) || strings.ContainsAny(n.Subject+n.Name, "\r\n") || !Text(n.Name, 250) || !Text(p.Message, 10000) || p.Brief.Name == "" || len(n.Payload) > 1<<20 {
		return Message{}, ErrInvalid
	}
	u, e := url.Parse(c.PortalURL)
	if e != nil || u.Host == "" {
		return Message{}, ErrInvalid
	}
	link := strings.TrimRight(c.PortalURL, "/") + p.Path
	p.Message = strings.ReplaceAll(p.Message, "{PORTAL_LINK}", link)
	data := struct {
		Name, Message, Link string
		Brief               models.RFPBrief
	}{n.Name, p.Message, link, p.Brief}
	var html bytes.Buffer
	if e = rfpTemplate.Execute(&html, data); e != nil {
		return Message{}, e
	}
	var text strings.Builder
	fmt.Fprintf(&text, "Request for proposal\n%s\n\nHello %s,\n\n%s\n\nClient: %s\nCampaign: %s – %s\nRespond by: %s Eastern\nMarkets: %s\nFormats: %s\nPlanning budget: %s\nCoverage: %s\nHard take-down: %s\nCampaign specifics: %s\nTarget audience: %s\n", p.Brief.Name, n.Name, p.Message, p.Brief.Client, p.Brief.Start, p.Brief.End, p.Brief.Due, p.Brief.Markets, p.Brief.Formats, p.Brief.Budget, p.Brief.Coverage, p.Brief.HardTakeDown, p.Brief.Specifics, p.Brief.Audience)
	for _, field := range p.Brief.Fields {
		fmt.Fprintf(&text, "%s: %s\n", field.Label, field.Content)
	}
	for _, flight := range p.Brief.Flights {
		fmt.Fprintf(&text, "Requested flight: %s – %s\n", flight.Start, flight.End)
	}
	fmt.Fprintf(&text, "\nReview RFP and quote availability: %s\nSign in with your authorized vendor account.\nThis request is not a purchase order or contract.\n", link)
	return assemble(n, c, text.String(), html.String(), "rfp")
}
