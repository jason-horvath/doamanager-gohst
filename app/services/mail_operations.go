package services

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"gohst/app/integrations/sendgrid"
	"gohst/app/maildelivery"
	"gohst/app/mailoperations"
	"gohst/app/models"
	"strconv"
	"strings"
	"time"
)

type MailOperationsRepository interface {
	Page(context.Context, models.StaffProfile, string, int) (mailoperations.Page, error)
	Ingest(context.Context, mailoperations.Batch) (mailoperations.IngestResult, error)
	AdminAction(context.Context, models.StaffProfile, mailoperations.Command, mailoperations.Result) (mailoperations.Result, error)
}
type MailProbe interface {
	Resolve(context.Context) (maildelivery.Config, error)
	ProbeConfig(context.Context) (maildelivery.Config, error)
	Probe(context.Context, maildelivery.Config) (mailoperations.Result, error)
}
type MailOperationsService struct {
	repo     MailOperationsRepository
	settings *IntegrationSettingsService
	gateway  MailProbe
	appURL   string
}

func NewMailOperationsService(r MailOperationsRepository, s *IntegrationSettingsService, g MailProbe, appURL string) *MailOperationsService {
	return &MailOperationsService{r, s, g, strings.TrimRight(appURL, "/")}
}
func (s *MailOperationsService) Page(ctx context.Context, a models.StaffProfile, q string, page int) (mailoperations.Page, error) {
	if a.Role != "admin" {
		return mailoperations.Page{}, ErrForbidden
	}
	if page == 0 {
		page = 1
	}
	if page < 1 || page > 100000 || !maildelivery.Text(q, 160) {
		return mailoperations.Page{}, ErrInvalidFilter
	}
	p, e := s.repo.Page(ctx, a, q, page)
	if e != nil {
		return p, e
	}
	p.Settings, e = s.settings.Page(ctx, a)
	if e != nil {
		return p, e
	}
	fields := p.Settings.Fields[:0]
	for _, f := range p.Settings.Fields {
		if strings.HasPrefix(f.Key, "mail_") {
			fields = append(fields, f)
		}
	}
	p.Settings.Fields = fields
	p.WebhookURL = s.appURL + "/integrations/sendgrid/events"
	for _, f := range fields {
		if f.Key == "mail_sendgrid_callback_origin" && f.Value != "" {
			p.WebhookURL = strings.TrimRight(f.Value, "/") + "/integrations/sendgrid/events"
		}
		if f.Key == "mail_sendgrid_webhook_key" {
			_, err := sendgrid.PublicKey(f.Value)
			p.WebhookKeyValid = err == nil
		}
	}
	cfg, e := s.gateway.Resolve(ctx)
	if e != nil {
		return p, e
	}
	p.ProviderReady = cfg.Ready
	p.ProviderProblem = cfg.Problem
	return p, nil
}
func (s *MailOperationsService) Command(ctx context.Context, a models.StaffProfile, c mailoperations.Command) (mailoperations.Result, error) {
	if a.Role != "admin" {
		return mailoperations.Result{}, ErrForbidden
	}
	if !noteRequestKey.MatchString(c.RequestKey) || !maildelivery.Text(c.Reason, 1000) || strings.TrimSpace(c.Reason) == "" || !maildelivery.Text(c.Evidence, 2000) || !c.Acknowledged {
		return mailoperations.Result{}, rfpProblem("Provide a reason and acknowledge the consequences.")
	}
	if c.Action == "clear_suppression" {
		if !maildelivery.SingleAddress(c.Email) || c.Scope == "" || c.Revision < 1 || strings.TrimSpace(c.Evidence) == "" {
			return mailoperations.Result{}, rfpProblem("Select a current suppression and record external verification evidence.")
		}
		return s.repo.AdminAction(ctx, a, c, mailoperations.Result{Passed: true, Message: "Local suppression cleared with retained history. SendGrid may still suppress this address; its provider list is unchanged."})
	}
	if c.Action != "probe" {
		return mailoperations.Result{}, ErrInvalidFilter
	}
	cfg, e := s.gateway.ProbeConfig(ctx)
	if e != nil {
		return mailoperations.Result{}, e
	}
	if c.Revision != cfg.Revision {
		return mailoperations.Result{}, ErrConflict
	}
	if !cfg.Ready || cfg.Provider != "sendgrid" {
		return mailoperations.Result{}, rfpProblem("Save a complete SendGrid API configuration before validating it.")
	}
	reserved, e := s.repo.AdminAction(ctx, a, c, mailoperations.Result{Message: "Validation started; no email will be delivered."})
	if e != nil || reserved.Duplicate {
		return reserved, e
	}
	out, e := s.gateway.Probe(ctx, cfg)
	if e != nil {
		out = mailoperations.Result{Message: "Configuration validation could not establish a response; no automatic repeat was attempted."}
	}
	c.Action = "probe_result"
	c.RequestKey += ":result"
	return s.repo.AdminAction(ctx, a, c, out)
}
func (s *MailOperationsService) Webhook(ctx context.Context, timestamp, signature string, raw []byte) (mailoperations.IngestResult, error) {
	if len(raw) == 0 || len(raw) > 4<<20 || len(signature) > 1024 || len(timestamp) > 20 {
		return mailoperations.IngestResult{}, ErrInvalidFilter
	}
	v, e := s.settings.Effective(ctx, []string{"mail_sendgrid_webhook_enabled", "mail_sendgrid_webhook_key", "mail_sendgrid_previous_webhook_key"})
	if e != nil || v["mail_sendgrid_webhook_enabled"] != "true" {
		return mailoperations.IngestResult{}, ErrForbidden
	}
	keys := []string{v["mail_sendgrid_webhook_key"], v["mail_sendgrid_previous_webhook_key"]}
	fingerprint, e := sendgrid.Verify(keys, timestamp, signature, raw, time.Now())
	if e != nil {
		return mailoperations.IngestResult{}, ErrForbidden
	}
	var verified string
	for _, key := range keys {
		h := sha256.Sum256([]byte(key))
		if base64.RawURLEncoding.EncodeToString(h[:]) == fingerprint {
			verified = key
		}
	}
	var events []json.RawMessage
	if json.Unmarshal(raw, &events) != nil || len(events) > 1000 {
		return mailoperations.IngestResult{}, ErrInvalidFilter
	}
	batch := mailoperations.Batch{Digest: maildelivery.Digest(raw), KeyFingerprint: fingerprint, Key: verified, Signature: signature, Raw: raw}
	n, _ := strconv.ParseInt(timestamp, 10, 64)
	batch.HeaderAt = time.Unix(n, 0)
	for _, r := range events {
		var event mailoperations.Event
		if len(r) <= 32768 && json.Unmarshal(r, &event) == nil {
			event.Raw = r
			if len(event.ID) <= 250 && event.ID != "" && len(event.ProviderID) <= 1000 && maildelivery.SingleAddress(event.Email) && len(event.Correlation) == 64 {
				if _, err := hex.DecodeString(event.Correlation); err == nil {
					at := time.Unix(event.Timestamp, 0)
					if at.After(time.Unix(0, 0)) && at.Before(time.Now().Add(5*time.Minute)) {
						event.Email = strings.ToLower(event.Email)
						if len(event.Reason) > 4000 {
							event.Reason = event.Reason[:4000]
						}
						if event.Reason == "" {
							event.Reason = event.Response
						}
						if len(event.Reason) > 4000 {
							event.Reason = event.Reason[:4000]
						}
						batch.Events = append(batch.Events, event)
						continue
					}
				}
			}
		}
		batch.Events = append(batch.Events, mailoperations.Event{})
	}
	return s.repo.Ingest(ctx, batch)
}
