package integrationconfig

import "time"

type ProbeSpec struct {
	ID, Group, Label, Help string
	Paid                   bool
	Keys                   []string
}

var ProbeSpecs = []ProbeSpec{
	{"signal", "DOA Signal", "Test DOA Signal", "Checks service health and ranks two sample boards. No campaign is changed.", false, []string{"signal_url", "signal_model"}},
	{"gemini", "Gemini", "Test Gemini model access", "Checks access to the entered primary and fallback models. No AI content is generated.", false, []string{"gemini_api_key", "gemini_model", "gemini_fallback_models"}},
	{"sendgrid", "SendGrid", "Test SendGrid without delivery", "Validates a sandbox request with the entered API key and sender. No email is delivered.", false, []string{"mail_provider", "mail_sendgrid_api_key", "mail_sendgrid_region", "mail_sendgrid_group", "mail_from", "mail_from_name", "mail_reply_to", "mail_portal_url"}},
	{"smtp", "Email delivery", "Test SMTP connection", "Checks the entered relay's TLS connection and authentication. No email is sent.", false, []string{"mail_host", "mail_port", "mail_security", "mail_username", "mail_password", "mail_from", "mail_from_name", "mail_reply_to", "mail_portal_url"}},
	{"geocodio", "Coordinate enrichment", "Test sample geocoding", "Looks up one fixed public sample address. This may consume provider quota or incur a charge.", true, []string{"geocodio_api_key", "geocoding_daily_limit"}},
	{"quickbooks", "QuickBooks", "Check QuickBooks setup", "Checks required OAuth fields. Complete Connect QuickBooks to validate credentials with Intuit.", false, []string{"quickbooks_client_id", "quickbooks_client_secret", "quickbooks_environment", "quickbooks_redirect_uri"}},
	{"maps_static", "Google Maps", "Test static-map key", "Requests one small sample map. This may consume provider quota or incur a charge.", true, []string{"maps_static_key"}},
	{"maps_streetview", "Google Maps", "Test Street View key", "Checks metadata for a fixed public sample location. This is a provider request; billing or quota rules may apply.", true, []string{"maps_streetview_key"}},
	{"maps_places", "Google Maps", "Test Places key", "Requests one sample place ID with minimal fields. This may consume provider quota or incur a charge.", true, []string{"maps_places_key"}},
	{"maps_browser", "Google Maps", "Check browser-map setup", "A browser-restricted key requires a matching browser origin and Maps API. This checks setup only.", false, []string{"maps_browser_key"}},
}

func ProbeDefinition(id string) (ProbeSpec, bool) {
	for _, v := range ProbeSpecs {
		if v.ID == id {
			return v, true
		}
	}
	return ProbeSpec{}, false
}

type ProbeCommand struct {
	Command
	Provider         string `json:"provider"`
	CostAcknowledged bool   `json:"cost_acknowledged"`
}
type ProbeStep struct {
	Name   string `json:"name"`
	State  string `json:"state"`
	Detail string `json:"detail"`
}
type ProbeResult struct {
	ID               int64             `json:"id"`
	Provider         string            `json:"provider"`
	State            string            `json:"state"`
	Summary          string            `json:"summary"`
	Steps            []ProbeStep       `json:"steps"`
	Sources          map[string]string `json:"credential_sources"`
	DurationMS       int64             `json:"duration_ms"`
	CheckedAt        time.Time         `json:"checked_at"`
	SettingsRevision int64             `json:"settings_revision"`
	Duplicate        bool              `json:"duplicate,omitempty"`
}
type ProbeReservation struct {
	ID       int64
	Existing *ProbeResult
}
