package mailoperations

import (
	"encoding/json"
	"gohst/app/integrationconfig"
	"time"
)

type Event struct {
	ID          string          `json:"sg_event_id"`
	Correlation string          `json:"doa_correlation"`
	Email       string          `json:"email"`
	Kind        string          `json:"event"`
	Timestamp   int64           `json:"timestamp"`
	ProviderID  string          `json:"sg_message_id"`
	Reason      string          `json:"reason"`
	Response    string          `json:"response"`
	Type        string          `json:"type"`
	GroupID     int64           `json:"asm_group_id"`
	Machine     bool            `json:"sg_machine_open"`
	Raw         json.RawMessage `json:"-"`
}
type Batch struct {
	Digest, KeyFingerprint, Key, Signature string
	HeaderAt                               time.Time
	Raw                                    []byte
	Events                                 []Event
}
type IngestResult struct {
	Matched    int `json:"matched"`
	Ignored    int `json:"ignored"`
	Duplicates int `json:"duplicates"`
}
type Suppression struct {
	Email    string    `json:"email"`
	Scope    string    `json:"scope"`
	Reason   string    `json:"reason"`
	Revision int64     `json:"revision"`
	At       time.Time `json:"occurred_at"`
}
type Diagnostic struct {
	Action string          `json:"action"`
	Actor  string          `json:"actor"`
	At     time.Time       `json:"created_at"`
	Result json.RawMessage `json:"result"`
}
type Page struct {
	Settings           integrationconfig.Page `json:"settings"`
	WebhookURL         string                 `json:"webhook_url"`
	WebhookKeyValid    bool                   `json:"webhook_key_valid"`
	ProviderReady      bool                   `json:"provider_ready"`
	ProviderProblem    string                 `json:"provider_problem"`
	LastWebhook        *time.Time             `json:"last_verified_webhook"`
	Events             int64                  `json:"events"`
	Ignored            int64                  `json:"ignored"`
	ActiveSuppressions int64                  `json:"active_suppressions"`
	Suppressions       []Suppression          `json:"suppressions"`
	Diagnostics        []Diagnostic           `json:"diagnostics"`
	Query              string                 `json:"q"`
	Page               int                    `json:"page"`
	More               bool                   `json:"has_more"`
}
type Command struct {
	Action       string `json:"action"`
	RequestKey   string `json:"request_key"`
	Revision     int64  `json:"revision"`
	Email        string `json:"email"`
	Scope        string `json:"scope"`
	Reason       string `json:"reason"`
	Evidence     string `json:"evidence"`
	Acknowledged bool   `json:"acknowledged"`
}
type Result struct {
	Duplicate bool   `json:"duplicate,omitempty"`
	Message   string `json:"message"`
	Passed    bool   `json:"passed"`
}
