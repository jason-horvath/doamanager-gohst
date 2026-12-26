package sendgrid

import (
	"bytes"
	"context"
	"encoding/json"
	"gohst/app/maildelivery"
	"gohst/app/mailoperations"
	"io"
	"net/http"
	"time"
)

func (c *Client) Probe(ctx context.Context, cfg maildelivery.Config) (mailoperations.Result, error) {
	base, e := c.endpoint(cfg)
	if e != nil {
		return mailoperations.Result{}, e
	}
	body := map[string]any{"from": map[string]string{"email": cfg.From}, "personalizations": []any{map[string]any{"to": []any{map[string]string{"email": cfg.From}}}}, "subject": "DOA configuration validation", "content": []any{map[string]string{"type": "text/plain", "value": "Configuration validation only. No email is delivered."}}, "mail_settings": map[string]any{"sandbox_mode": map[string]bool{"enable": true}}}
	raw, _ := json.Marshal(body)
	r, e := http.NewRequestWithContext(ctx, "POST", base+"/v3/mail/send", bytes.NewReader(raw))
	if e != nil {
		return mailoperations.Result{}, e
	}
	r.Header.Set("Authorization", "Bearer "+cfg.APIKey)
	r.Header.Set("Content-Type", "application/json")
	res, e := (&http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}).Do(r)
	if e != nil {
		return mailoperations.Result{}, e
	}
	defer res.Body.Close()
	io.Copy(io.Discard, io.LimitReader(res.Body, 8192))
	if res.StatusCode == 200 {
		return mailoperations.Result{Passed: true, Message: "SendGrid accepted the sandbox configuration validation. No email was delivered. Domain deliverability remains a separate check."}, nil
	}
	return mailoperations.Result{Message: "SendGrid did not accept sandbox validation. Check the key's Mail Send permission and verified sender; no email was delivered."}, nil
}
