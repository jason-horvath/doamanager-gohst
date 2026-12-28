package services

import (
	"context"
	"gohst/app/integrationconfig"
	"gohst/app/integrations/sendgrid"
	"gohst/app/maildelivery"
	"gohst/app/models"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

type IntegrationSettingsRepository interface {
	Load(context.Context) (integrationconfig.Stored, error)
	AdminLoad(context.Context, models.StaffProfile) (integrationconfig.Stored, error)
	Save(context.Context, models.StaffProfile, integrationconfig.Command, integrationconfig.Stored, string, []string) (integrationconfig.Receipt, error)
}
type IntegrationSettingsService struct {
	probes      *IntegrationProbeService
	repo        IntegrationSettingsRepository
	vault       *integrationconfig.Vault
	environment map[string]string
	development bool
}

func NewIntegrationSettingsService(r IntegrationSettingsRepository, v *integrationconfig.Vault, env map[string]string, development bool) *IntegrationSettingsService {
	return &IntegrationSettingsService{repo: r, vault: v, environment: env, development: development}
}
func (s *IntegrationSettingsService) fallback(key string) string {
	switch key {
	case "mail_provider":
		return "smtp"
	case "mail_sendgrid_region":
		return "us"
	case "mail_sendgrid_group":
		return "0"
	case "mail_sendgrid_webhook_enabled", "mail_sendgrid_open_tracking":
		return "false"
	case "mail_archive_batch_size":
		return "5"
	case "mail_enabled":
		return "false"
	case "mail_port":
		return "587"
	case "mail_security":
		return "starttls"
	case "mail_from_name":
		return "DOA Manager"
	}
	if key == "geocoding_daily_limit" {
		return "1000"
	}
	if key == "quickbooks_environment" {
		return "production"
	}
	if key == "signal_model" {
		return "board-ranker-v1"
	}
	if key == "signal_url" && s.development {
		return "http://127.0.0.1:8091"
	}
	return ""
}
func (s *IntegrationSettingsService) Page(ctx context.Context, a models.StaffProfile) (integrationconfig.Page, error) {
	out := integrationconfig.Page{Fields: []integrationconfig.Field{}, EncryptionReady: s.vault.Ready()}
	if !canBrowse(a) {
		return out, ErrForbidden
	}
	v, e := s.repo.AdminLoad(ctx, a)
	if e != nil {
		return out, e
	}
	out.Revision = v.Revision
	for _, d := range integrationconfig.Definitions {
		if strings.HasPrefix(d.Key, "mail_") && a.Role != "admin" {
			continue
		}
		f := integrationconfig.Field{Definition: d}
		var stored bool
		f.Value, stored = v.Values[d.Key]
		if !stored {
			f.Value = s.fallback(d.Key)
		}
		for _, key := range v.Configured {
			if key == d.Key {
				f.Configured = true
			}
		}
		if value := s.environment[d.Environment]; value != "" {
			f.Override = true
			f.Value = value
			f.Configured = true
		}
		if d.Secret {
			f.Value = ""
		} else {
			f.Configured = f.Value != ""
		}
		out.Fields = append(out.Fields, f)
	}
	return out, nil
}
func (s *IntegrationSettingsService) Value(ctx context.Context, key string) (string, error) {
	var definition *integrationconfig.Definition
	for i := range integrationconfig.Definitions {
		if integrationconfig.Definitions[i].Key == key {
			definition = &integrationconfig.Definitions[i]
			break
		}
	}
	if definition == nil {
		return "", ErrInvalidFilter
	}
	if value := s.environment[definition.Environment]; value != "" {
		return value, nil
	}
	stored, e := s.repo.Load(ctx)
	if e != nil {
		return "", e
	}
	if !definition.Secret {
		if value, ok := stored.Values[key]; ok {
			return value, nil
		}
		return s.fallback(key), nil
	}
	values, e := s.vault.Open(stored.SecretCipher, stored.KeyID)
	if e != nil {
		return "", e
	}
	return values[key], nil
}

var integrationModel = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/-]{0,179}$`)

func (s *IntegrationSettingsService) Save(ctx context.Context, a models.StaffProfile, cmd integrationconfig.Command) (integrationconfig.Receipt, error) {
	if !canBrowse(a) {
		return integrationconfig.Receipt{}, ErrForbidden
	}
	if !noteRequestKey.MatchString(cmd.RequestKey) || cmd.Revision < 0 {
		return integrationconfig.Receipt{}, ErrInvalidFilter
	}
	if !s.vault.Ready() {
		return integrationconfig.Receipt{}, rfpProblem("Configure the application encryption key before saving integration settings.")
	}
	old, e := s.repo.AdminLoad(ctx, a)
	if e != nil {
		return integrationconfig.Receipt{}, e
	}
	values := map[string]string{}
	for k, v := range old.Values {
		values[k] = v
	}
	secrets, e := s.vault.Open(old.SecretCipher, old.KeyID)
	if e != nil {
		return integrationconfig.Receipt{}, rfpProblem("The configured encryption key cannot open the saved credentials. Restore the correct key before changing settings.")
	}
	definitions := map[string]integrationconfig.Definition{}
	for _, d := range integrationconfig.Definitions {
		definitions[d.Key] = d
	}
	changed := []string{}
	for key, value := range cmd.Values {
		d, ok := definitions[key]
		if !ok || d.Secret {
			return integrationconfig.Receipt{}, ErrInvalidFilter
		}
		if s.environment[d.Environment] != "" {
			continue
		}
		value = strings.TrimSpace(value)
		if len(value) > 2048 {
			return integrationconfig.Receipt{}, ErrInvalidFilter
		}
		if (strings.HasPrefix(key, "quickbooks_") || strings.HasPrefix(key, "mail_")) && a.Role != "admin" {
			previous, ok := values[key]
			if !ok {
				previous = s.fallback(key)
			}
			if value != previous {
				return integrationconfig.Receipt{}, ErrForbidden
			}
			continue
		}
		if value != "" {
			if strings.HasPrefix(key, "mail_") {
				if !maildelivery.Text(value, 500) || strings.ContainsAny(value, "\r\n\x00") {
					return integrationconfig.Receipt{}, rfpProblem("Mail settings must be single-line values within 500 characters.")
				}
				switch key {
				case "mail_provider":
					if !oneOf(value, "smtp", "sendgrid") {
						return integrationconfig.Receipt{}, rfpProblem("Choose smtp or sendgrid as the delivery provider.")
					}
				case "mail_sendgrid_callback_origin":
					u, e := url.Parse(value)
					if e != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
						return integrationconfig.Receipt{}, rfpProblem("Use an HTTPS public origin without a path, credentials, query or fragment.")
					}
					value = strings.TrimRight(value, "/")
				case "mail_sendgrid_region":
					if !oneOf(value, "us", "eu") {
						return integrationconfig.Receipt{}, rfpProblem("Choose the us or eu SendGrid region.")
					}
				case "mail_sendgrid_group":
					n, e := strconv.ParseInt(value, 10, 32)
					if e != nil || n < 0 {
						return integrationconfig.Receipt{}, rfpProblem("Use a nonnegative SendGrid group ID.")
					}
				case "mail_archive_batch_size":
					n, e := strconv.Atoi(value)
					if e != nil || n < 1 || n > 25 {
						return integrationconfig.Receipt{}, rfpProblem("Transfer batches must contain 1–25 files.")
					}
				case "mail_archive_source_root":
					if strings.HasPrefix(value, "~/") {
						home, e := os.UserHomeDir()
						if e != nil {
							return integrationconfig.Receipt{}, e
						}
						value = filepath.Join(home, strings.TrimPrefix(value, "~/"))
					}
					if !filepath.IsAbs(value) {
						return integrationconfig.Receipt{}, rfpProblem("Use an absolute local source folder, or a path starting with ~/.")
					}
					value = filepath.Clean(value)
				case "mail_sendgrid_webhook_key", "mail_sendgrid_previous_webhook_key":
					if _, e := sendgrid.PublicKey(value); e != nil {
						return integrationconfig.Receipt{}, rfpProblem("Paste a valid base64 ECDSA P-256 public verification key.")
					}
				case "mail_sendgrid_webhook_enabled", "mail_sendgrid_open_tracking":
					if !oneOf(value, "true", "false") {
						return integrationconfig.Receipt{}, rfpProblem("Webhook enabled must be true or false.")
					}
				case "mail_enabled":
					if !oneOf(value, "true", "false") {
						return integrationconfig.Receipt{}, rfpProblem("Mail enabled must be true or false.")
					}
				case "mail_port":
					n, err := strconv.Atoi(value)
					if err != nil || n < 1 || n > 65535 {
						return integrationconfig.Receipt{}, rfpProblem("SMTP port must be between 1 and 65535.")
					}
				case "mail_security":
					if !oneOf(value, "starttls", "tls", "loopback") {
						return integrationconfig.Receipt{}, rfpProblem("Choose starttls, tls or development loopback.")
					}
				case "mail_host":
					if strings.ContainsAny(value, " /\\") || strings.Contains(value, ":") && net.ParseIP(value) == nil {
						return integrationconfig.Receipt{}, rfpProblem("Use an SMTP hostname or IP without URL, path or port.")
					}
				case "mail_from", "mail_reply_to":
					if !maildelivery.SingleAddress(value) {
						return integrationconfig.Receipt{}, rfpProblem("Use a single email address without a display name.")
					}
				case "mail_portal_url":
					u, err := url.Parse(value)
					if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") || (u.Scheme != "https" && !(s.development && u.Scheme == "http" && (u.Hostname() == "localhost" || net.ParseIP(u.Hostname()) != nil && net.ParseIP(u.Hostname()).IsLoopback()))) {
						return integrationconfig.Receipt{}, rfpProblem("Use an HTTPS portal origin, or a local development origin without a path.")
					}
				}
			} else if key == "geocoding_daily_limit" {
				n, e := strconv.Atoi(value)
				if e != nil || n < 1 || n > 100000 {
					return integrationconfig.Receipt{}, rfpProblem("Daily geocoding limit must be 1–100,000 lookup units")
				}
			} else if key == "quickbooks_environment" {
				if !oneOf(value, "production", "sandbox") {
					return integrationconfig.Receipt{}, rfpProblem("QuickBooks environment must be production or sandbox.")
				}
			} else if key == "signal_url" || key == "quickbooks_redirect_uri" {
				u, e := url.Parse(value)
				if e != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
					return integrationconfig.Receipt{}, rfpProblem("Enter an HTTP or HTTPS provider/redirect URL without credentials, query strings or fragments.")
				}
				value = strings.TrimRight(value, "/")
			} else if key == "gemini_fallback_models" {
				models := strings.Split(value, ",")
				if len(models) > 2 {
					return integrationconfig.Receipt{}, rfpProblem("Specify at most two Gemini fallback model IDs.")
				}
				for i, m := range models {
					m = strings.TrimSpace(m)
					if !integrationModel.MatchString(m) {
						return integrationconfig.Receipt{}, rfpProblem("Enter valid Gemini fallback model IDs.")
					}
					models[i] = m
				}
				value = strings.Join(models, ",")
			} else if !integrationModel.MatchString(value) {
				return integrationconfig.Receipt{}, rfpProblem("Enter a valid model identifier.")
			}
		}
		if value != values[key] {
			values[key] = value
			changed = append(changed, key)
		}
	}
	for key, value := range cmd.Secrets {
		d, ok := definitions[key]
		if !ok || !d.Secret {
			return integrationconfig.Receipt{}, ErrInvalidFilter
		}
		if s.environment[d.Environment] != "" || value == "" {
			continue
		}
		if len(value) > 8192 || strings.ContainsAny(value, "\x00\r\n") {
			return integrationconfig.Receipt{}, rfpProblem("Check the credential fields; multi-line keys are not accepted here.")
		}
		if (strings.HasPrefix(key, "quickbooks_") || strings.HasPrefix(key, "mail_")) && a.Role != "admin" && secrets[key] != value {
			return integrationconfig.Receipt{}, ErrForbidden
		}
		if secrets[key] != value {
			secrets[key] = value
			changed = append(changed, key)
		}
	}
	for _, key := range cmd.Clear {
		d, ok := definitions[key]
		if !ok || !d.Secret {
			return integrationconfig.Receipt{}, ErrInvalidFilter
		}
		if s.environment[d.Environment] != "" {
			return integrationconfig.Receipt{}, rfpProblem("An environment override must be removed from the deployment configuration.")
		}
		if cmd.Secrets[key] != "" {
			return integrationconfig.Receipt{}, rfpProblem("Choose either replace or clear for a credential.")
		}
		if (strings.HasPrefix(key, "quickbooks_") || strings.HasPrefix(key, "mail_")) && a.Role != "admin" && secrets[key] != "" {
			return integrationconfig.Receipt{}, ErrForbidden
		}
		if secrets[key] != "" {
			delete(secrets, key)
			changed = append(changed, key)
		}
	}
	sort.Strings(changed)
	configured := []string{}
	for key, value := range secrets {
		if value != "" {
			configured = append(configured, key)
		}
	}
	sort.Strings(configured)
	cipher := old.SecretCipher
	if !sameSecrets(old.Configured, configured) || hasSecretChanges(changed, definitions) {
		cipher, e = s.vault.Seal(secrets)
		if e != nil {
			return integrationconfig.Receipt{}, e
		}
	}
	if cipher == nil {
		cipher = []byte{}
	}
	next := integrationconfig.Stored{Values: values, SecretCipher: cipher, KeyID: s.vault.ID(), Configured: configured}
	return s.repo.Save(ctx, a, cmd, next, s.vault.Fingerprint(cmd), changed)
}
func sameSecrets(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	x := append([]string{}, a...)
	sort.Strings(x)
	for i := range x {
		if x[i] != b[i] {
			return false
		}
	}
	return true
}
func hasSecretChanges(v []string, d map[string]integrationconfig.Definition) bool {
	for _, k := range v {
		if d[k].Secret {
			return true
		}
	}
	return false
}

// Resolve related provider settings from one revision, with encrypted secrets kept server-side.
func (s *IntegrationSettingsService) Signature(value any) string { return s.vault.Fingerprint(value) }
func (s *IntegrationSettingsService) Effective(ctx context.Context, keys []string) (map[string]string, error) {
	values, _, err := s.Snapshot(ctx, keys)
	return values, err
}
func (s *IntegrationSettingsService) Snapshot(ctx context.Context, keys []string) (map[string]string, int64, error) {
	stored, e := s.repo.Load(ctx)
	if e != nil {
		return nil, 0, e
	}
	secrets, e := s.vault.Open(stored.SecretCipher, stored.KeyID)
	if e != nil {
		return nil, 0, e
	}
	out := map[string]string{}
	for _, key := range keys {
		found := false
		for _, d := range integrationconfig.Definitions {
			if d.Key != key {
				continue
			}
			found = true
			value := s.fallback(key)
			if d.Secret {
				value = secrets[key]
			} else if v, ok := stored.Values[key]; ok {
				value = v
			}
			if override := s.environment[d.Environment]; override != "" {
				value = override
			}
			out[key] = value
			break
		}
		if !found {
			return nil, 0, ErrInvalidFilter
		}
	}
	return out, stored.Revision, nil
}

func (s *IntegrationSettingsService) WithProbes(r IntegrationProbeRepository, g IntegrationProbeGateway) *IntegrationSettingsService {
	s.probes = NewIntegrationProbeService(s, r, g)
	return s
}
func (s *IntegrationSettingsService) Probe(ctx context.Context, a models.StaffProfile, c integrationconfig.ProbeCommand) (integrationconfig.ProbeResult, error) {
	if s.probes == nil {
		return integrationconfig.ProbeResult{}, ErrNotFound
	}
	return s.probes.Test(ctx, a, c)
}
