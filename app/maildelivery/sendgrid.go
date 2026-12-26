package maildelivery

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
)

// FreezeSendGrid captures the exact API request independently of provider-generated wire MIME.
func FreezeSendGrid(m *Message, c Config) error {
	if c.BindKey == "" {
		return fmt.Errorf("The mail correlation key is unavailable")
	}
	mac := hmac.New(sha256.New, []byte(c.BindKey))
	mac.Write([]byte(m.MessageID + "\x00" + m.To + "\x00" + m.Digest))
	m.Correlation = hex.EncodeToString(mac.Sum(nil))
	m.Transport = "sendgrid"
	m.GroupID = c.GroupID
	from := map[string]string{"email": m.From}
	if c.Name != "" {
		from["name"] = c.Name
	}
	body := map[string]any{"personalizations": []any{map[string]any{"to": []any{map[string]string{"email": m.To}}}}, "from": from, "subject": m.Subject, "content": []any{map[string]string{"type": "text/plain", "value": m.Text}, map[string]string{"type": "text/html", "value": m.HTML}}, "headers": map[string]string{"Message-ID": m.MessageID}, "custom_args": map[string]string{"doa_correlation": m.Correlation}, "tracking_settings": map[string]any{"click_tracking": map[string]bool{"enable": false, "enable_text": false}, "open_tracking": map[string]bool{"enable": c.OpenTracking}}}
	if c.ReplyTo != "" {
		body["reply_to"] = map[string]string{"email": c.ReplyTo}
	}
	if c.GroupID > 0 {
		body["asm"] = map[string]int64{"group_id": c.GroupID}
	}
	raw, e := json.Marshal(body)
	if e != nil {
		return e
	}
	m.ProviderRequest = raw
	m.RequestDigest = Digest(raw)
	return nil
}
