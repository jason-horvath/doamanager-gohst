package sendgrid

import (
	"bytes"
	"context"
	"errors"
	"gohst/app/integrations/confirmationsmtp"
	"gohst/app/maildelivery"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

type Settings interface {
	Snapshot(context.Context, []string) (map[string]string, int64, error)
	Signature(any) string
}
type Client struct {
	Settings Settings
	SMTP     *confirmationsmtp.Client
	BaseURL  string
	Fixture  bool
}
type fixed struct {
	v        map[string]string
	revision int64
	s        Settings
}

func (f fixed) Snapshot(context.Context, []string) (map[string]string, int64, error) {
	return f.v, f.revision, nil
}
func (f fixed) Signature(v any) string { return f.s.Signature(v) }

var Keys = []string{"mail_provider", "mail_sendgrid_api_key", "mail_sendgrid_region", "mail_sendgrid_group", "mail_sendgrid_open_tracking"}

func (c *Client) Resolve(ctx context.Context) (maildelivery.Config, error) {
	return c.resolve(ctx, false)
}
func (c *Client) ProbeConfig(ctx context.Context) (maildelivery.Config, error) {
	return c.resolve(ctx, true)
}
func (c *Client) resolve(ctx context.Context, probe bool) (maildelivery.Config, error) {
	keys := append(append([]string{}, confirmationsmtp.Keys...), Keys...)
	v, rev, e := c.Settings.Snapshot(ctx, keys)
	if e != nil {
		return maildelivery.Config{Problem: "Email settings could not be opened."}, nil
	}
	if v["mail_provider"] != "" && v["mail_provider"] != "smtp" && v["mail_provider"] != "sendgrid" {
		return maildelivery.Config{Problem: "Select a supported email provider in admin settings."}, nil
	}
	if v["mail_provider"] != "sendgrid" {
		cfg, e := c.SMTP.Resolve(ctx)
		cfg.Provider = "smtp"
		return cfg, e
	}
	if probe {
		v["mail_enabled"] = "true"
	}
	original := map[string]string{}
	for k, x := range v {
		original[k] = x
	}
	v["mail_host"] = "smtp.sendgrid.net"
	v["mail_port"] = "587"
	v["mail_security"] = "starttls"
	v["mail_username"] = "apikey"
	v["mail_password"] = v["mail_sendgrid_api_key"]
	helper := confirmationsmtp.Client{Settings: fixed{v, rev, c.Settings}, Development: c.SMTP.Development, AppURL: c.SMTP.AppURL}
	cfg, e := helper.Resolve(ctx)
	cfg.Provider = "sendgrid"
	cfg.Security = "sendgrid_https"
	cfg.APIKey = original["mail_sendgrid_api_key"]
	cfg.APIBase = "https://api.sendgrid.com"
	if original["mail_sendgrid_region"] == "eu" {
		cfg.APIBase = "https://api.eu.sendgrid.com"
	}
	cfg.GroupID, _ = strconv.ParseInt(original["mail_sendgrid_group"], 10, 64)
	cfg.OpenTracking = original["mail_sendgrid_open_tracking"] == "true"
	cfg.BindKey = c.Settings.Signature("mail-provider-correlation-v1")
	cfg.Signature = c.Settings.Signature(map[string]any{"provider": "sendgrid", "enabled": cfg.Enabled, "key": cfg.APIKey, "base": cfg.APIBase, "from": cfg.From, "name": cfg.Name, "reply_to": cfg.ReplyTo, "portal": cfg.PortalURL, "group": cfg.GroupID, "opens": cfg.OpenTracking})
	cfg.Composition = maildelivery.Hash([]any{cfg.Composition, "sendgrid", cfg.APIBase, cfg.GroupID, cfg.OpenTracking})
	if cfg.APIKey == "" {
		cfg.Ready = false
		cfg.Problem = "Save a SendGrid API key in Admin → Email delivery."
	}
	return cfg, e
}

type authorizedBody struct {
	*bytes.Reader
	check   func(context.Context) error
	ctx     context.Context
	checked bool
	started atomic.Bool
	denied  atomic.Bool
}

func (b *authorizedBody) Read(p []byte) (int, error) {
	if !b.checked {
		b.checked = true
		if e := b.check(b.ctx); e != nil {
			b.denied.Store(true)
			return 0, e
		}
	}
	n, e := b.Reader.Read(p)
	if n > 0 {
		b.started.Store(true)
	}
	return n, e
}
func (b *authorizedBody) Close() error { return nil }
func (c *Client) endpoint(cfg maildelivery.Config) (string, error) {
	if c.BaseURL != "" {
		u, e := url.Parse(c.BaseURL)
		if e != nil || !c.Fixture || u.Scheme != "http" || net.ParseIP(u.Hostname()) == nil || !net.ParseIP(u.Hostname()).IsLoopback() {
			return "", errors.New("Invalid local provider fixture")
		}
		return strings.TrimRight(c.BaseURL, "/"), nil
	}
	if cfg.APIBase != "https://api.sendgrid.com" && cfg.APIBase != "https://api.eu.sendgrid.com" {
		return "", errors.New("Invalid SendGrid API origin")
	}
	return cfg.APIBase, nil
}
func (c *Client) Send(ctx context.Context, cfg maildelivery.Config, m maildelivery.Message, check func(context.Context) error) maildelivery.Outcome {
	if cfg.Provider != "sendgrid" {
		if m.Transport != "" && m.Transport != "smtp" {
			return maildelivery.Outcome{State: "blocked", Stage: "preflight", Code: "provider_changed", Message: "Prepare a fresh message for the selected provider."}
		}
		return c.SMTP.Send(ctx, cfg, m, check)
	}
	outcome := func(state, code, message string) maildelivery.Outcome {
		return maildelivery.Outcome{State: state, Code: code, Stage: "sendgrid_api", Message: message, Provider: "sendgrid"}
	}
	if !cfg.Ready || m.Transport != "sendgrid" || m.Digest != maildelivery.Digest(m.MIME) || m.RequestDigest != maildelivery.Digest(m.ProviderRequest) || len(m.ProviderRequest) == 0 || len(m.ProviderRequest) > maildelivery.MaxWireBytes {
		return outcome("blocked", "message_integrity", "SendGrid settings or retained request integrity changed; review a fresh message.")
	}
	base, e := c.endpoint(cfg)
	if e != nil {
		return outcome("blocked", "endpoint_invalid", "SendGrid API origin is invalid.")
	}
	body := &authorizedBody{Reader: bytes.NewReader(m.ProviderRequest), check: check, ctx: ctx}
	req, e := http.NewRequestWithContext(ctx, "POST", base+"/v3/mail/send", body)
	if e != nil {
		return outcome("blocked", "request_invalid", "Could not construct the retained provider request.")
	}
	req.ContentLength = int64(len(m.ProviderRequest))
	req.Header.Set("Authorization", "Bearer "+cfg.APIKey)
	req.Header.Set("Content-Type", "application/json")
	client := &http.Client{Timeout: 25 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, e := client.Do(req)
	if e != nil {
		if body.denied.Load() {
			return outcome("blocked", "body_not_authorized", "Current task, authorization or suppression changed before request transfer.")
		}
		if body.started.Load() {
			return outcome("uncertain", "transport_unknown", "SendGrid acceptance is unknown after request transfer. Reconcile provider evidence before resending.")
		}
		return outcome("failed", "connect_failure", "SendGrid connection failed before request transfer. Review before retrying.")
	}
	defer res.Body.Close()
	io.Copy(io.Discard, io.LimitReader(res.Body, 8192))
	if res.StatusCode == 202 {
		o := outcome("accepted", "http_202", "SendGrid accepted the API request. This is separate from downstream delivery or a human read.")
		o.ProviderID = strings.TrimSpace(res.Header.Get("X-Message-Id"))
		if len(o.ProviderID) > 250 {
			o.ProviderID = o.ProviderID[:250]
		}
		return o
	}
	if res.StatusCode >= 500 {
		return outcome("uncertain", "http_"+strconv.Itoa(res.StatusCode), "SendGrid returned a server error after request transfer. Acceptance is uncertain; reconcile signed provider evidence before any resend.")
	}
	if res.StatusCode == 429 {
		o := outcome("failed", "http_429", "SendGrid rejected the request due to rate limiting. Only the approved bounded retry budget may retry these exact bytes.")
		if header := strings.TrimSpace(res.Header.Get("Retry-After")); header != "" {
			if seconds, e := strconv.ParseInt(header, 10, 64); e == nil && seconds > 0 {
				if seconds > 30*86400 {
					o.Code = "http_429_review"
				} else {
					o.RetryNotBefore = time.Now().Add(time.Duration(seconds) * time.Second)
				}
			} else if at, e := http.ParseTime(header); e == nil {
				o.RetryNotBefore = at
			}
		}
		return o
	}
	if res.StatusCode == 401 || res.StatusCode == 403 {
		return outcome("blocked", "http_"+strconv.Itoa(res.StatusCode), "SendGrid rejected the API credentials or permissions. Check the admin email configuration.")
	}
	return outcome("failed", "http_"+strconv.Itoa(res.StatusCode), "SendGrid rejected the request (HTTP "+strconv.Itoa(res.StatusCode)+"). Review configuration and provider diagnostics.")
}
