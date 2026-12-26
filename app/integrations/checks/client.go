package checks

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"gohst/app/integrationconfig"
	"gohst/app/integrations/geocodio"
	"gohst/app/integrations/signal"
	"gohst/app/locations"
	"gohst/app/maildelivery"
	"gohst/app/planner"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"net"
	"net/http"
	"net/smtp"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

// FixtureURL is accepted only with Fixture=true and a numeric loopback HTTP origin.
// It is an installation/test seam, never an input field or an external endpoint override.
type Client struct {
	HTTP        *http.Client
	FixtureURL  string
	Fixture     bool
	Development bool
	AppURL      string
	Roots       *x509.CertPool
	CAFile      string
}

func (c *Client) endpoint(origin, path string) (string, error) {
	if c.FixtureURL != "" {
		u, e := url.Parse(c.FixtureURL)
		if e != nil || !c.Fixture || u.Scheme != "http" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Path != "" && u.Path != "/" || net.ParseIP(u.Hostname()) == nil || !net.ParseIP(u.Hostname()).IsLoopback() {
			return "", fmt.Errorf("Invalid local integration fixture")
		}
		origin = strings.TrimRight(c.FixtureURL, "/")
	}
	return origin + path, nil
}
func (c *Client) request(ctx context.Context, method, origin, path string, headers map[string]string, body any) (int, http.Header, []byte) {
	endpoint, e := c.endpoint(origin, path)
	if e != nil {
		return 0, nil, nil
	}
	var raw []byte
	if body != nil {
		raw, e = json.Marshal(body)
		if e != nil {
			return 0, nil, nil
		}
	}
	req, e := http.NewRequestWithContext(ctx, method, endpoint, bytes.NewReader(raw))
	if e != nil {
		return 0, nil, nil
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	client := &http.Client{Timeout: 12 * time.Second}
	if c.HTTP != nil {
		*client = *c.HTTP
	}
	// A fresh connection prevents net/http from replaying a GET after a lost response
	// on a reused connection. Some sample GETs can incur provider charges.
	if client.Transport == nil {
		transport := http.DefaultTransport.(*http.Transport).Clone()
		transport.DisableKeepAlives = true
		client.Transport = transport
	} else if base, ok := client.Transport.(*http.Transport); ok {
		transport := base.Clone()
		transport.DisableKeepAlives = true
		client.Transport = transport
	}
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	response, e := client.Do(req)
	if e != nil {
		return 0, nil, nil
	}
	defer response.Body.Close()
	data, e := io.ReadAll(io.LimitReader(response.Body, (1<<20)+1))
	if e != nil || len(data) > 1<<20 {
		return response.StatusCode, response.Header, nil
	}
	return response.StatusCode, response.Header, data
}
func (c *Client) Validate(provider string, v map[string]string) error {
	required := []string{}
	switch provider {
	case "signal":
		if !signal.New(v["signal_url"], v["signal_model"]).Configured() {
			return fmt.Errorf("Enter a valid DOA Signal service URL before testing")
		}
		required = []string{"signal_model"}
	case "gemini":
		required = []string{"gemini_api_key", "gemini_model"}
	case "sendgrid":
		required = []string{"mail_sendgrid_api_key", "mail_from"}
		if !maildelivery.SingleAddress(v["mail_from"]) {
			return fmt.Errorf("Enter a single sender email before SendGrid sandbox validation")
		}
	case "smtp":
		if v["mail_security"] != "tls" && v["mail_security"] != "starttls" && v["mail_security"] != "loopback" {
			return fmt.Errorf("Choose required STARTTLS or TLS before testing SMTP")
		}
		required = []string{"mail_host", "mail_port", "mail_security"}
		n, e := strconv.Atoi(v["mail_port"])
		if e != nil || n < 1 || n > 65535 {
			return fmt.Errorf("Enter a valid SMTP port")
		}
		if (v["mail_username"] == "") != (v["mail_password"] == "") {
			return fmt.Errorf("Provide both SMTP username and password, or neither for a trusted relay")
		}
		if v["mail_security"] == "loopback" && (!c.Development || net.ParseIP(v["mail_host"]) == nil || !net.ParseIP(v["mail_host"]).IsLoopback()) {
			return fmt.Errorf("Unencrypted SMTP testing is restricted to explicit local development IPs")
		}
	case "geocodio":
		required = []string{"geocodio_api_key"}
	case "quickbooks":
		required = []string{"quickbooks_client_id", "quickbooks_client_secret"}
	case "maps_static":
		required = []string{"maps_static_key"}
	case "maps_streetview":
		required = []string{"maps_streetview_key"}
	case "maps_places":
		required = []string{"maps_places_key"}
	case "maps_browser":
		required = []string{"maps_browser_key"}
	default:
		return fmt.Errorf("Choose a supported integration test")
	}
	for _, key := range required {
		if strings.TrimSpace(v[key]) == "" {
			label := key
			for _, d := range integrationconfig.Definitions {
				if d.Key == key {
					label = d.Label
				}
			}
			return fmt.Errorf("Enter or retain a configured %s before testing", label)
		}
	}
	return nil
}
func result(state, summary string, steps ...integrationconfig.ProbeStep) integrationconfig.ProbeResult {
	return integrationconfig.ProbeResult{State: state, Summary: summary, Steps: steps}
}
func step(name, state, detail string) integrationconfig.ProbeStep {
	return integrationconfig.ProbeStep{Name: name, State: state, Detail: detail}
}
func networkFailure(code int) integrationconfig.ProbeResult {
	switch code {
	case 0:
		return result("unknown", "The service could not be reached or a response could not be established. Check the address/network; no automatic retry was attempted.")
	case 401, 403:
		return result("failed", "The provider rejected these credentials, permissions or API restrictions. Check the entered key and the required API access.")
	case 404:
		return result("failed", "The requested API or model was not found. Check the configured endpoint and model name.")
	case 429:
		return result("failed", "The provider rate or usage limit was reached. No automatic retry was attempted.")
	}
	return result("failed", fmt.Sprintf("The provider did not validate this request (HTTP %d). No automatic retry was attempted.", code))
}
func (c *Client) Run(ctx context.Context, provider string, v map[string]string) integrationconfig.ProbeResult {
	switch provider {
	case "signal":
		service := signal.New(v["signal_url"], v["signal_model"])
		if !service.Health(ctx) {
			return result("failed", "DOA Signal did not pass its health check at the entered address. For the existing local container, check port 8091; port 8092 requires the optional app-owned container.", step("Service health", "failed", "No ranking request was made."))
		}
		ranked, e := service.Rank(ctx, 1, []planner.RankCandidate{{BillboardID: 1, Features: map[string]*float64{"impressions": number(10000), "cost": number(1000)}}, {BillboardID: 2, Features: map[string]*float64{"impressions": number(20000), "cost": number(1500)}}})
		if e != nil {
			return result("failed", "Signal is reachable, but the sample ranking did not match the planner contract.", step("Service health", "passed", "DOA Signal responded."), step("Sample ranking", "failed", "Check the requested model and service version."))
		}
		actual := ranked.ModelVersion
		if len(actual) > 180 || strings.ContainsAny(actual, "\r\n") {
			return result("failed", "Signal returned an invalid model identity.")
		}
		detail := "Actual model: " + actual
		if actual == "fallback-v0" {
			detail += " (deterministic fallback; no trained model loaded)"
		}
		return result("passed", "DOA Signal is reachable and the sample ranking passed. No campaign was changed.", step("Service health", "passed", "DOA Signal responded."), step("Sample ranking", "passed", detail))
	case "gemini":
		models := []string{v["gemini_model"]}
		for _, model := range strings.Split(v["gemini_fallback_models"], ",") {
			if strings.TrimSpace(model) != "" {
				models = append(models, strings.TrimSpace(model))
			}
		}
		steps := []integrationconfig.ProbeStep{}
		for _, model := range models {
			model = strings.TrimPrefix(model, "models/")
			code, _, raw := c.request(ctx, "GET", "https://generativelanguage.googleapis.com", "/v1beta/models/"+url.PathEscape(model), map[string]string{"x-goog-api-key": v["gemini_api_key"]}, nil)
			if code != 200 {
				out := networkFailure(code)
				out.Steps = append(steps, step("Model access", "failed", model))
				return out
			}
			var response struct {
				Name    string   `json:"name"`
				Methods []string `json:"supportedGenerationMethods"`
			}
			if json.Unmarshal(raw, &response) != nil || response.Name != "models/"+model {
				return result("failed", "Gemini returned an unexpected model metadata response.")
			}
			supported := false
			for _, m := range response.Methods {
				if m == "generateContent" {
					supported = true
				}
			}
			if !supported {
				return result("failed", "The entered Gemini model does not advertise content-generation support.", step("Model access", "failed", model))
			}
			steps = append(steps, step("Model access", "passed", model))
		}
		return result("passed", "The key can access the entered Gemini models. No AI content was generated; generation quotas and billing were not tested.", steps...)
	case "sendgrid":
		origin := "https://api.sendgrid.com"
		if v["mail_sendgrid_region"] == "eu" {
			origin = "https://api.eu.sendgrid.com"
		}
		body := map[string]any{"from": map[string]string{"email": v["mail_from"]}, "personalizations": []any{map[string]any{"to": []any{map[string]string{"email": v["mail_from"]}}}}, "subject": "DOA integration validation", "content": []any{map[string]string{"type": "text/plain", "value": "Sandbox validation only."}}, "mail_settings": map[string]any{"sandbox_mode": map[string]bool{"enable": true}}}
		code, _, _ := c.request(ctx, "POST", origin, "/v3/mail/send", map[string]string{"Authorization": "Bearer " + v["mail_sendgrid_api_key"]}, body)
		if code != 200 {
			return networkFailure(code)
		}
		return result("passed", "SendGrid accepted sandbox validation. No email was delivered. Domain deliverability was not tested.")
	case "smtp":
		return c.smtp(ctx, v)
	case "quickbooks":
		redirect := v["quickbooks_redirect_uri"]
		if redirect == "" {
			redirect = strings.TrimRight(c.AppURL, "/") + "/integrations/quickbooks/callback"
		}
		u, e := url.Parse(redirect)
		if e != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Scheme != "https" && !(u.Scheme == "http" && (u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1"))) {
			return result("failed", "Enter a valid HTTPS OAuth redirect URI, or a local development HTTP callback.")
		}
		return result("incomplete", "OAuth fields are present. The client secret has not been authenticated. Save these values, then use Manage QuickBooks connection to authorize the company. No company connection was changed.")
	case "maps_browser":
		return result("incomplete", "A browser-map key must be tested from its allowed browser origin against its enabled Maps API. The current app uses OpenStreetMap. This server check cannot verify browser/referrer restrictions.")
	case "geocodio":
		settings := values{v}
		client := &geocodio.Client{Settings: settings, HTTP: c.HTTP}
		if c.FixtureURL != "" && c.Fixture {
			if _, e := c.endpoint("", ""); e != nil {
				return result("failed", "The local geocoding fixture is invalid.")
			}
			client.BaseURL = c.FixtureURL
		}
		cfg, e := client.Config(ctx)
		if e != nil {
			return result("failed", "Geocodio configuration is unavailable.")
		}
		address := locations.GeoAddress{Street: "1600 Pennsylvania Avenue NW", City: "Washington", State: "DC", Postal: "20500", Country: "US"}
		key := address.Key()
		answers := client.Lookup(ctx, cfg, []locations.GeoQuery{{Key: key, Address: address}})
		if len(answers) != 1 {
			return result("failed", "The sample geocoding response was incomplete.")
		}
		if answers[0].Status != "matched" && answers[0].Status != "no_match" {
			return result("failed", "The provider did not validate the sample geocoding lookup. Check the key, permissions and quota.")
		}
		return result("passed", "Geocodio accepted one sample lookup. No location record was created or updated.")
	case "maps_static":
		query := url.Values{"center": {"37.422,-122.084"}, "zoom": {"12"}, "size": {"100x100"}, "key": {v["maps_static_key"]}}
		code, headers, raw := c.request(ctx, "GET", "https://maps.googleapis.com", "/maps/api/staticmap?"+query.Encode(), nil, nil)
		if code != 200 {
			return networkFailure(code)
		}
		if !strings.HasPrefix(headers.Get("Content-Type"), "image/") {
			return result("failed", "The map provider did not return a sample image. Check API access, billing and key restrictions.")
		}
		config, _, e := image.DecodeConfig(bytes.NewReader(raw))
		if e != nil || config.Width != 100 || config.Height != 100 {
			return result("failed", "The map provider returned an unexpected sample image.")
		}
		return result("passed", "Google returned the sample static map. This test made one provider request; no image was saved.")
	case "maps_streetview":
		query := url.Values{"location": {"37.422,-122.084"}, "key": {v["maps_streetview_key"]}}
		code, _, raw := c.request(ctx, "GET", "https://maps.googleapis.com", "/maps/api/streetview/metadata?"+query.Encode(), nil, nil)
		if code != 200 {
			return networkFailure(code)
		}
		var data struct {
			Status string `json:"status"`
		}
		if json.Unmarshal(raw, &data) != nil || data.Status != "OK" {
			return result("failed", "Street View did not validate the sample location. Check API access, billing and key restrictions.")
		}
		return result("passed", "Street View accepted the sample metadata request. Image downloads and other locations were not tested.")
	case "maps_places":
		code, _, raw := c.request(ctx, "POST", "https://places.googleapis.com", "/v1/places:searchText", map[string]string{"X-Goog-Api-Key": v["maps_places_key"], "X-Goog-FieldMask": "places.id"}, map[string]any{"textQuery": "Central Park New York", "pageSize": 1})
		if code != 200 {
			return networkFailure(code)
		}
		var data struct {
			Places []struct {
				ID string `json:"id"`
			} `json:"places"`
		}
		if json.Unmarshal(raw, &data) != nil || len(data.Places) != 1 || data.Places[0].ID == "" {
			return result("failed", "Places did not return the expected single sample place ID.")
		}
		return result("passed", "Places accepted the sample search. Only one place ID was requested; no place record was saved.")
	}
	return result("failed", "This integration test is unavailable.")
}

type values struct{ v map[string]string }

func (v values) Value(_ context.Context, k string) (string, error) { return v.v[k], nil }
func (c *Client) smtp(ctx context.Context, v map[string]string) integrationconfig.ProbeResult {
	port, _ := strconv.Atoi(v["mail_port"])
	dialer := net.Dialer{Timeout: 5 * time.Second}
	conn, e := dialer.DialContext(ctx, "tcp", net.JoinHostPort(v["mail_host"], strconv.Itoa(port)))
	if e != nil {
		return result("failed", "The SMTP relay could not be reached with the entered host and port.")
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(10 * time.Second))
	rawConn := conn
	stop := context.AfterFunc(ctx, func() { rawConn.Close() })
	defer stop()
	roots := c.Roots
	if roots == nil && c.CAFile != "" {
		raw, err := os.ReadFile(c.CAFile)
		if err != nil || len(raw) > 65536 {
			return result("failed", "The configured SMTP trust bundle could not be read.")
		}
		roots, err = x509.SystemCertPool()
		if err != nil {
			roots = x509.NewCertPool()
		}
		if !roots.AppendCertsFromPEM(raw) {
			return result("failed", "The configured SMTP trust bundle contains no valid certificates.")
		}
	}
	secure := &tls.Config{ServerName: v["mail_host"], MinVersion: tls.VersionTLS12, RootCAs: roots}
	if v["mail_security"] == "tls" {
		wrapped := tls.Client(conn, secure)
		if e = wrapped.HandshakeContext(ctx); e != nil {
			return result("failed", "The SMTP TLS handshake or certificate verification failed.")
		}
		conn = wrapped
	}
	relay, e := smtp.NewClient(conn, v["mail_host"])
	if e != nil {
		return result("failed", "The SMTP relay did not provide a valid greeting.")
	}
	defer relay.Close()
	if v["mail_security"] == "starttls" {
		if e = relay.StartTLS(secure); e != nil {
			return result("failed", "The relay did not complete required STARTTLS with a verified certificate.")
		}
	}
	if v["mail_username"] != "" {
		if e = relay.Auth(smtp.PlainAuth("", v["mail_username"], v["mail_password"], v["mail_host"])); e != nil {
			return result("failed", "The SMTP relay rejected authentication. Check the username/password and relay policy.")
		}
	}
	relay.Quit()
	return result("passed", "SMTP connection and configured authentication passed. No MAIL, RCPT or DATA commands were sent; sender and deliverability were not tested.")
}

func number(value float64) *float64 { return &value }
