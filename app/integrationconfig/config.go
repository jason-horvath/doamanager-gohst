package integrationconfig

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
)

var ErrKey = errors.New("The integration encryption key is unavailable or does not match the saved credentials")

type Vault struct{ key []byte }

func LoadVault(encoded, path string, development bool) (*Vault, error) {
	if encoded == "" && development {
		data, e := os.ReadFile(path)
		if os.IsNotExist(e) {
			if e = os.MkdirAll(filepath.Dir(path), 0700); e != nil {
				return nil, e
			}
			key := make([]byte, 32)
			if _, e = rand.Read(key); e != nil {
				return nil, e
			}
			encoded = base64.StdEncoding.EncodeToString(key)
			file, e := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
			if os.IsExist(e) {
				data, e = os.ReadFile(path)
				if e != nil {
					return nil, e
				}
				encoded = string(data)
			} else if e != nil {
				return nil, e
			} else {
				_, e = file.WriteString(encoded)
				file.Close()
				if e != nil {
					return nil, e
				}
			}
		} else if e != nil {
			return nil, e
		} else {
			encoded = string(data)
		}
		if info, e := os.Stat(path); e != nil || info.Mode().Perm()&0077 != 0 {
			return nil, ErrKey
		}
	}
	if encoded == "" {
		return &Vault{}, nil
	}
	key, e := base64.StdEncoding.DecodeString(encoded)
	if e != nil || len(key) != 32 {
		return nil, ErrKey
	}
	return &Vault{key: key}, nil
}
func (v *Vault) Ready() bool { return v != nil && len(v.key) == 32 }
func (v *Vault) ID() string {
	if !v.Ready() {
		return ""
	}
	hash := sha256.Sum256(v.key)
	return hex.EncodeToString(hash[:8])
}
func (v *Vault) Seal(values map[string]string) ([]byte, error) {
	if !v.Ready() {
		return nil, ErrKey
	}
	block, e := aes.NewCipher(v.key)
	if e != nil {
		return nil, e
	}
	aead, e := cipher.NewGCM(block)
	if e != nil {
		return nil, e
	}
	nonce := make([]byte, aead.NonceSize())
	if _, e = rand.Read(nonce); e != nil {
		return nil, e
	}
	data, e := json.Marshal(values)
	if e != nil {
		return nil, e
	}
	return aead.Seal(nonce, nonce, data, []byte("doa-manager/integration-settings/v1")), nil
}
func (v *Vault) Open(data []byte, keyID string) (map[string]string, error) {
	if len(data) == 0 {
		return map[string]string{}, nil
	}
	if !v.Ready() || keyID != v.ID() {
		return nil, ErrKey
	}
	block, e := aes.NewCipher(v.key)
	if e != nil {
		return nil, ErrKey
	}
	aead, e := cipher.NewGCM(block)
	if e != nil || len(data) < aead.NonceSize() {
		return nil, ErrKey
	}
	raw, e := aead.Open(nil, data[:aead.NonceSize()], data[aead.NonceSize():], []byte("doa-manager/integration-settings/v1"))
	if e != nil {
		return nil, ErrKey
	}
	values := map[string]string{}
	if json.Unmarshal(raw, &values) != nil {
		return nil, ErrKey
	}
	return values, nil
}
func (v *Vault) Fingerprint(data any) string {
	if !v.Ready() {
		return ""
	}
	raw, _ := json.Marshal(data)
	m := hmac.New(sha256.New, v.key)
	m.Write([]byte("integration-settings-command/v1\x00"))
	m.Write(raw)
	return hex.EncodeToString(m.Sum(nil))
}

type Definition struct {
	Key         string `json:"key"`
	Label       string `json:"label"`
	Group       string `json:"group"`
	Secret      bool   `json:"secret"`
	Environment string `json:"environment"`
	Help        string `json:"help"`
}

var Definitions = []Definition{
	{"quickbooks_client_id", "QuickBooks client ID", "QuickBooks", false, "QUICKBOOKS_CLIENT_ID", "From your Intuit developer app. Connection and synchronization are explicitly initiated; credentials are never copied from legacy hosts."},
	{"quickbooks_client_secret", "QuickBooks client secret", "QuickBooks", true, "QUICKBOOKS_CLIENT_SECRET", "Encrypted at rest. Leave blank to retain. Changing client credentials requires reconnecting the company."},
	{"quickbooks_environment", "QuickBooks environment", "QuickBooks", false, "QUICKBOOKS_ENVIRONMENT", "production or sandbox. Each environment/company has its own reconciliation namespace."},
	{"quickbooks_redirect_uri", "QuickBooks OAuth redirect URI", "QuickBooks", false, "QUICKBOOKS_REDIRECT_URI", "Register this exact callback in your Intuit app. Default: application URL plus /integrations/quickbooks/callback."},
	{"signal_url", "DOA Signal service URL", "DOA Signal", false, "DOA_SIGNAL_URL", "Server-side base URL. The running local service uses http://127.0.0.1:8091; the optional app-owned Compose profile defaults to port 8092."},
	{"signal_model", "Signal model key", "DOA Signal", false, "DOA_SIGNAL_MODEL_KEY", "Requested model key; the service controls its active trained model. Changing this identifier does not promote a model. Each run records the actual model version and fallback status returned by Signal."},
	{"gemini_fallback_models", "Gemini fallback models", "Gemini", false, "DOA_GEMINI_FALLBACK_MODELS", "Optional comma-separated model IDs (at most two). Tried only after explicit transient HTTP rejection; transport uncertainty and invalid output never trigger paid repeats."},
	{"gemini_model", "Gemini model", "Gemini", false, "DOA_GEMINI_MODEL", "Model identifier for native Gemini integrations. Set an explicit supported model when enabling a Gemini workflow."},
	{"gemini_api_key", "Gemini API key", "Gemini", true, "DOA_GEMINI_API_KEY", "Encrypted at rest. Leave blank to keep the saved key. Used only by an explicitly requested Gemini or dual-engine planning run."},
	{"maps_static_key", "Google Maps static-map key", "Google Maps", true, "CAMPAIGN_STATIC_MAP_KEY", "Server-side campaign PDF and export maps. Restrict this key to the required Google APIs and deployment addresses."},
	{"maps_browser_key", "Google Maps browser key", "Google Maps", true, "GOOGLE_MAPS_BROWSER_KEY", "For future Google browser maps; browser keys must use referrer and API restrictions. Existing interactive maps use OpenStreetMap."},
	{"maps_streetview_key", "Google Street View key", "Google Maps", true, "IMAGE_STREETVIEW_KEY", "Server-side Street View image previews. Restrict the key to the required API and deployment addresses."},
	{"maps_places_key", "Google Places server key", "Google Maps", true, "GOOGLE_MAPS_PLACES_KEY", "For native Places integrations. Saving a key does not activate a Places lookup or send a request."},
}

type Stored struct {
	Revision     int64
	Values       map[string]string
	SecretCipher []byte `json:"-"`
	KeyID        string `json:"-"`
	Configured   []string
}
type Field struct {
	Definition
	Value      string `json:"value,omitempty"`
	Configured bool   `json:"configured"`
	Override   bool   `json:"environment_override"`
}
type Page struct {
	Revision        int64   `json:"revision"`
	Fields          []Field `json:"fields"`
	EncryptionReady bool    `json:"encryption_ready"`
}
type Command struct {
	RequestKey string            `json:"request_key"`
	Revision   int64             `json:"revision"`
	Values     map[string]string `json:"values"`
	Secrets    map[string]string `json:"secrets"`
	Clear      []string          `json:"clear"`
}
type Receipt struct {
	Revision int64    `json:"revision"`
	Changed  []string `json:"changed"`
	Replayed bool     `json:"replayed"`
}
