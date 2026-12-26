// Package confirmationsmtp submits one immutable confirmation message at a time.
package confirmationsmtp

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"gohst/app/maildelivery"
	"net"
	"net/smtp"
	"net/textproto"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

type Settings interface {
	Snapshot(context.Context, []string) (map[string]string, int64, error)
	Signature(any) string
}
type Client struct {
	CAFile      string
	roots       *x509.CertPool
	Settings    Settings
	Development bool
	AppURL      string
}

var Keys = []string{"mail_enabled", "mail_host", "mail_port", "mail_security", "mail_username", "mail_password", "mail_from", "mail_from_name", "mail_reply_to", "mail_portal_url"}

func (c *Client) Resolve(ctx context.Context) (maildelivery.Config, error) {
	v, revision, e := c.Settings.Snapshot(ctx, Keys)
	if e != nil {
		return maildelivery.Config{Problem: "Mail settings could not be opened. Check the integration encryption key."}, nil
	}
	if v["mail_portal_url"] == "" {
		v["mail_portal_url"] = c.AppURL
	}
	n, _ := strconv.Atoi(v["mail_port"])
	out := maildelivery.Config{WorkspaceURL: strings.TrimRight(c.AppURL, "/"), Enabled: v["mail_enabled"] == "true", Host: v["mail_host"], Port: n, Security: v["mail_security"], Username: v["mail_username"], Password: v["mail_password"], From: v["mail_from"], Name: v["mail_from_name"], ReplyTo: v["mail_reply_to"], PortalURL: strings.TrimRight(v["mail_portal_url"], "/"), Signature: c.Settings.Signature(v), Revision: revision}
	out.Composition = maildelivery.Hash([]string{out.From, out.Name, out.ReplyTo, out.PortalURL})
	problem := func(message string) (maildelivery.Config, error) { out.Problem = message; return out, nil }
	if !out.Enabled {
		return problem("Mail delivery is disabled in Integration settings.")
	}
	if out.Signature == "" {
		return problem("The integration encryption key is required before mail can be authorized.")
	}
	if out.Host == "" || strings.ContainsAny(out.Host, " /\\\r\n\x00") || out.Port < 1 || out.Port > 65535 {
		return problem("Set a valid SMTP host and port.")
	}
	if out.Security != "starttls" && out.Security != "tls" && out.Security != "loopback" {
		return problem("Choose required STARTTLS or implicit TLS. Loopback is limited to development fixtures.")
	}
	if out.Security == "loopback" && (!c.Development || net.ParseIP(out.Host) == nil || !net.ParseIP(out.Host).IsLoopback()) {
		return problem("Unencrypted mail is permitted only to an explicit loopback IP in development.")
	}
	if !maildelivery.SingleAddress(out.From) || (out.ReplyTo != "" && !maildelivery.SingleAddress(out.ReplyTo)) || !maildelivery.Text(out.Name, 150) || strings.ContainsAny(out.Name, "\r\n") {
		return problem("Set a single sender address and optional single reply-to address.")
	}
	if (out.Username == "") != (out.Password == "") {
		return problem("Provide both SMTP username and password, or neither for a trusted relay.")
	}
	u, e := url.Parse(out.PortalURL)
	if e != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
		return problem("Set the canonical portal origin without a path, credentials, query or fragment.")
	}
	if u.Scheme != "https" && !(c.Development && u.Scheme == "http" && (u.Hostname() == "localhost" || net.ParseIP(u.Hostname()) != nil && net.ParseIP(u.Hostname()).IsLoopback())) {
		return problem("The portal origin requires HTTPS outside local development.")
	}
	if c.CAFile != "" {
		raw, err := os.ReadFile(c.CAFile)
		if err != nil || len(raw) > 65536 {
			return problem("The configured SMTP trust bundle could not be read.")
		}
		roots, err := x509.SystemCertPool()
		if err != nil {
			roots = x509.NewCertPool()
		}
		if !roots.AppendCertsFromPEM(raw) {
			return problem("The SMTP trust bundle contains no valid certificates.")
		}
		out.Roots = roots
		v["__ca_digest"] = maildelivery.Digest(raw)
		out.Signature = c.Settings.Signature(v)
	}
	out.Ready = true
	return out, nil
}

// Send never retries. After the body starts, a lost final acknowledgment is uncertain.
func (c *Client) Send(ctx context.Context, config maildelivery.Config, m maildelivery.Message, beforeBody func(context.Context) error) maildelivery.Outcome {
	fail := func(stage string, err error, body bool) maildelivery.Outcome {
		state := "failed"
		code := "transport_failure"
		message := "SMTP did not accept this message. Review the configuration and attempt before retrying."
		var smtpError *textproto.Error
		if errors.As(err, &smtpError) {
			code = strconv.Itoa(smtpError.Code)
		} else if body {
			state = "uncertain"
			message = "The final SMTP acceptance could not be established after body transfer began. Reconcile using delivery logs; do not resend automatically."
		}
		return maildelivery.Outcome{State: state, Code: code, Stage: stage, Message: message}
	}
	if config.Security != "starttls" && config.Security != "tls" && config.Security != "loopback" || config.Security == "loopback" && (!c.Development || net.ParseIP(config.Host) == nil || !net.ParseIP(config.Host).IsLoopback()) {
		return maildelivery.Outcome{State: "blocked", Code: "insecure_transport", Stage: "preflight", Message: "SMTP security policy rejected this transport."}
	}
	if !config.Ready {
		return maildelivery.Outcome{State: "blocked", Code: "settings_unavailable", Stage: "preflight", Message: config.Problem}
	}
	if !maildelivery.SingleAddress(m.From) || !maildelivery.SingleAddress(m.To) || m.Digest != maildelivery.Digest(m.MIME) || len(m.MIME) == 0 || len(m.MIME) > maildelivery.MaxWireBytes {
		return maildelivery.Outcome{State: "blocked", Code: "message_integrity", Stage: "preflight", Message: "The retained message integrity check failed."}
	}
	deadline := time.Now().Add(25 * time.Second)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	dialer := net.Dialer{Timeout: 8 * time.Second}
	conn, e := dialer.DialContext(ctx, "tcp", net.JoinHostPort(config.Host, strconv.Itoa(config.Port)))
	if e != nil {
		return fail("connect", e, false)
	}
	defer conn.Close()
	_ = conn.SetDeadline(deadline)
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	roots := config.Roots
	if roots == nil {
		roots = c.roots
	}
	secure := &tls.Config{ServerName: config.Host, MinVersion: tls.VersionTLS12, RootCAs: roots}
	if config.Security == "tls" {
		tlsConn := tls.Client(conn, secure)
		if e = tlsConn.HandshakeContext(ctx); e != nil {
			return fail("tls", e, false)
		}
		conn = tlsConn
	}
	client, e := smtp.NewClient(conn, config.Host)
	if e != nil {
		return fail("greeting", e, false)
	}
	defer client.Close()
	if config.Security == "starttls" {
		if e = client.StartTLS(secure); e != nil {
			return fail("starttls", e, false)
		}
	}
	if config.Username != "" {
		if e = client.Auth(smtp.PlainAuth("", config.Username, config.Password, config.Host)); e != nil {
			return fail("authentication", e, false)
		}
	}
	if e = client.Mail(m.From); e != nil {
		return fail("sender", e, false)
	}
	if e = client.Rcpt(m.To); e != nil {
		return fail("recipient", e, false)
	}
	writer, e := client.Data()
	if e != nil {
		return fail("data_command", e, false)
	}
	if e = beforeBody(ctx); e != nil {
		return maildelivery.Outcome{State: "blocked", Code: "body_not_authorized", Stage: "before_body", Message: "The task, authorization, cancellation or lease changed before body transfer."}
	}
	if _, e = writer.Write(m.MIME); e != nil {
		return fail("body", e, true)
	}
	if e = writer.Close(); e != nil {
		return fail("final_acknowledgment", e, true)
	}
	// QUIT failure cannot revoke the server's successful final DATA acknowledgment.
	_ = client.Quit()
	return maildelivery.Outcome{State: "accepted", Code: "250", Stage: "final_acknowledgment", Message: fmt.Sprintf("SMTP server accepted the message. This is not proof of inbox delivery or a human read.")}
}
