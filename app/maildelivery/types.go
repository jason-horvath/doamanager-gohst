// Package maildelivery models reviewed vendor mail and provider-independent delivery.
package maildelivery

import (
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/mail"
	"strings"
	"time"
	"unicode/utf8"
)

type Config struct {
	WorkspaceURL string         `json:"workspace_url"`
	OpenTracking bool           `json:"open_tracking"`
	Provider     string         `json:"provider"`
	APIKey       string         `json:"-"`
	APIBase      string         `json:"-"`
	BindKey      string         `json:"-"`
	GroupID      int64          `json:"group_id"`
	Roots        *x509.CertPool `json:"-"`
	Enabled      bool           `json:"enabled"`
	Host         string         `json:"host"`
	Port         int            `json:"port"`
	Security     string         `json:"security"`
	Username     string         `json:"-"`
	Password     string         `json:"-"`
	From         string         `json:"from"`
	Name         string         `json:"name"`
	ReplyTo      string         `json:"reply_to"`
	PortalURL    string         `json:"portal_url"`
	Signature    string         `json:"signature"`
	Composition  string         `json:"composition"`
	Revision     int64          `json:"-"`
	Ready        bool           `json:"ready"`
	Problem      string         `json:"problem,omitempty"`
}
type Query struct {
	ProviderPage int    `json:"provider_page"`
	State        string `json:"state"`
	Kind         string `json:"kind"`
	Search       string `json:"q"`
	Vendor       int64  `json:"vendor"`
	Page         int    `json:"page"`
}
type Count struct {
	State string `json:"state"`
	Total int64  `json:"total"`
}
type Vendor struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}
type Target struct {
	ID       int64  `json:"id"`
	Revision int64  `json:"revision"`
	Proof    string `json:"proof"`
}
type Command struct {
	Prepared     map[int64]Prepared `json:"-"`
	RetryLimit   int                `json:"retry_limit"`
	ScheduleAt   string             `json:"schedule_at"`
	Action       string             `json:"action"`
	Preview      bool               `json:"preview"`
	RequestKey   string             `json:"request_key"`
	ReviewToken  string             `json:"review_token"`
	Reason       string             `json:"reason"`
	Evidence     string             `json:"evidence"`
	Acknowledged bool               `json:"acknowledged"`
	Targets      []Target           `json:"targets"`
}
type Message struct {
	WorkspaceURL    string       `json:"workspace_url,omitempty"`
	Attachments     []Attachment `json:"attachments,omitempty"`
	Transport       string       `json:"transport,omitempty"`
	Correlation     string       `json:"correlation,omitempty"`
	ProviderRequest []byte       `json:"provider_request,omitempty"`
	RequestDigest   string       `json:"request_digest,omitempty"`
	GroupID         int64        `json:"group_id,omitempty"`
	From            string       `json:"from"`
	To              string       `json:"to"`
	Subject         string       `json:"subject"`
	MessageID       string       `json:"message_id"`
	Text            string       `json:"text"`
	HTML            string       `json:"html"`
	MIME            []byte       `json:"mime"`
	Digest          string       `json:"digest"`
	Composition     string       `json:"composition"`
}
type Content struct {
	Attachments   []Attachment `json:"attachments,omitempty"`
	Transport     string       `json:"transport"`
	RequestDigest string       `json:"request_digest"`
	From          string       `json:"from"`
	To            string       `json:"to"`
	Subject       string       `json:"subject"`
	MessageID     string       `json:"message_id"`
	Text          string       `json:"text"`
	HTML          string       `json:"html"`
	Digest        string       `json:"digest"`
}

func (m Message) Content() Content {
	return Content{Attachments: m.Attachments, From: m.From, To: m.To, Subject: m.Subject, MessageID: m.MessageID, Text: m.Text, HTML: m.HTML, Digest: m.Digest, Transport: m.Transport, RequestDigest: m.RequestDigest}
}

type Notice struct {
	AttachmentRevision int64           `json:"attachment_revision"`
	Attachments        []Attachment    `json:"attachments,omitempty"`
	Origin             string          `json:"origin"`
	SourceID           int64           `json:"source_id"`
	RequestRevision    int64           `json:"request_revision"`
	ResponseDue        *time.Time      `json:"response_due"`
	AvailableAt        *time.Time      `json:"available_at"`
	RetryRemaining     int             `json:"retry_remaining"`
	RetryLimit         int             `json:"retry_limit"`
	LastCode           string          `json:"last_code"`
	LastStage          string          `json:"last_stage"`
	ID                 int64           `json:"id"`
	CampaignID         int64           `json:"campaign_id"`
	CompanyID          int64           `json:"company_id"`
	ContactID          int64           `json:"contact_id"`
	RequestID          int64           `json:"request_id"`
	Campaign           string          `json:"campaign"`
	Vendor             string          `json:"vendor"`
	Kind               string          `json:"kind"`
	Name               string          `json:"name"`
	Email              string          `json:"email"`
	Subject            string          `json:"subject"`
	State              string          `json:"state"`
	OutboxState        string          `json:"outbox_state"`
	Revision           int64           `json:"revision"`
	Proof              string          `json:"proof"`
	Attempt            int             `json:"attempt"`
	CreatedAt          time.Time       `json:"created_at"`
	UpdatedAt          *time.Time      `json:"updated_at"`
	AcceptedAt         *time.Time      `json:"accepted_at"`
	CancelRequestedAt  *time.Time      `json:"cancel_requested_at"`
	Error              string          `json:"error"`
	Resolution         string          `json:"resolution"`
	Items              int             `json:"items"`
	Diagnostics        []string        `json:"diagnostics"`
	Basis              string          `json:"-"`
	Payload            json.RawMessage `json:"-"`
	Message            *Message        `json:"-"`
	Content            *Content        `json:"content,omitempty"`
	ActorID            int64           `json:"-"`
	AuthVersion        int64           `json:"-"`
	Lease              string          `json:"-"`
	ConfigSignature    string          `json:"-"`
	ConfigRevision     int64           `json:"-"`
}
type Event struct {
	NextAt   *time.Time `json:"next_attempt_at"`
	Retries  *int       `json:"retry_remaining"`
	ID       int64      `json:"id"`
	NoticeID int64      `json:"notice_id"`
	Attempt  int        `json:"attempt"`
	Action   string     `json:"action"`
	State    string     `json:"state"`
	Actor    string     `json:"actor"`
	Reason   string     `json:"reason"`
	Evidence string     `json:"evidence"`
	Code     string     `json:"code"`
	Stage    string     `json:"stage"`
	At       time.Time  `json:"at"`
}
type ProviderStatus struct {
	State       string     `json:"state"`
	DeliveredAt *time.Time `json:"delivered_at"`
	OpenedAt    *time.Time `json:"opened_at"`
	LastAt      *time.Time `json:"last_event_at"`
}
type ProviderEvent struct {
	ID         int64     `json:"id"`
	Kind       string    `json:"kind"`
	At         time.Time `json:"occurred_at"`
	Received   time.Time `json:"received_at"`
	Reason     string    `json:"reason"`
	ProviderID string    `json:"provider_id"`
	Machine    bool      `json:"machine_open"`
}
type Page struct {
	Provider        ProviderStatus  `json:"provider"`
	ProviderHistory []ProviderEvent `json:"provider_history,omitempty"`
	ProviderPage    int             `json:"provider_page"`
	ProviderMore    bool            `json:"provider_more"`
	Generic         bool            `json:"-"`
	CampaignID      int64           `json:"campaign_id"`
	Campaign        string          `json:"campaign"`
	Query           Query           `json:"query"`
	Counts          []Count         `json:"counts"`
	Vendors         []Vendor        `json:"vendors"`
	Rows            []Notice        `json:"rows"`
	HasMore         bool            `json:"has_more"`
	Filtered        int64           `json:"filtered"`
	Config          Config          `json:"config"`
	Detail          *Notice         `json:"detail,omitempty"`
	History         []Event         `json:"history,omitempty"`
	HistoryMore     bool            `json:"history_more"`
	HistoryPage     int             `json:"history_page"`
	Review          *Review         `json:"review,omitempty"`
}
type Review struct {
	Token    string   `json:"token"`
	Action   string   `json:"action"`
	Rows     []Notice `json:"rows"`
	Warnings []string `json:"warnings"`
}
type Result struct {
	Count   int    `json:"count"`
	Message string `json:"message"`
}
type Response struct {
	Review *Review `json:"review,omitempty"`
	Result *Result `json:"result,omitempty"`
}
type Outcome struct {
	RetryNotBefore time.Time
	ProviderID     string
	Provider       string
	State          string
	Code           string
	Stage          string
	Message        string
}

var ErrInvalid = errors.New("Review the delivery details")

func Hash(v any) string {
	raw, _ := json.Marshal(v)
	h := sha256.Sum256(raw)
	return hex.EncodeToString(h[:])
}
func SingleAddress(value string) bool {
	a, e := mail.ParseAddress(value)
	return e == nil && a.Address == value && len(value) <= 254 && !strings.ContainsAny(value, "\r\n\x00") && strings.Contains(value, "@")
}
func Text(value string, max int) bool {
	return utf8.ValidString(value) && utf8.RuneCountInString(value) <= max && !strings.ContainsRune(value, 0)
}
func Validate(c Command) error {
	if !Text(c.Reason, 1000) || strings.TrimSpace(c.Reason) == "" || !Text(c.Evidence, 2000) || len(c.RequestKey) < 12 || len(c.RequestKey) > 100 || strings.ContainsAny(c.RequestKey, "\x00\r\n") || len(c.Targets) < 1 || len(c.Targets) > 50 {
		return ErrInvalid
	}
	switch c.Action {
	case "send", "retry", "schedule", "cancel", "resolve_accepted", "resolve_not_accepted", "close_uncertain":
	default:
		return ErrInvalid
	}
	if !c.Acknowledged {
		return errors.New("Acknowledge the delivery consequences before reviewing this action")
	}
	if strings.HasPrefix(c.Action, "resolve_") && strings.TrimSpace(c.Evidence) == "" {
		return errors.New("Record an external delivery-log reference or evidence before resolving uncertainty")
	}
	if c.RetryLimit < 0 || c.RetryLimit > 5 {
		return errors.New("Choose zero to five automatic retries")
	}
	if c.ScheduleAt != "" {
		when, e := ScheduledTime(c.ScheduleAt)
		if e != nil {
			return e
		}
		if !when.After(time.Now()) || when.After(time.Now().Add(30*24*time.Hour)) {
			return errors.New("Schedule within the next 30 days, before the response deadline")
		}
	}
	seen := map[int64]bool{}
	for _, t := range c.Targets {
		if t.ID < 1 || t.Revision < 0 || len(t.Proof) != 64 || seen[t.ID] {
			return ErrInvalid
		}
		seen[t.ID] = true
	}
	return nil
}
func Label(state string) string {
	switch state {
	case "all":
		return "All states"
	case "scheduled":
		return "Scheduled · awaiting next attempt"
	case "prepared":
		return "Prepared · needs review"
	case "queued":
		return "Approved · queued"
	case "checking":
		return "Checking current task"
	case "sending":
		return "SMTP attempt in progress"
	case "accepted":
		return "Acceptance recorded"
	case "failed":
		return "Not accepted · review retry"
	case "blocked":
		return "Blocked before sending"
	case "uncertain":
		return "Unknown outcome · recovery required"
	case "cancelled":
		return "Cancelled before dispatch"
	case "closed":
		return "Closed · outcome remains unknown"
	}
	return state
}

func Digest(raw []byte) string { sum := sha256.Sum256(raw); return hex.EncodeToString(sum[:]) }

func EventLabel(action string) string {
	switch action {
	case "send":
		return "First delivery approved"
	case "retry":
		return "Retry approved"
	case "schedule":
		return "Delivery schedule updated"
	case "retry_scheduled":
		return "Temporary failure · retry scheduled"
	case "retry_exhausted":
		return "Automatic retry budget exhausted"
	case "retry_deadline":
		return "Retry stopped at response deadline"
	case "cancel", "cancellation_requested":
		return "Cancellation requested"
	case "resolve_accepted":
		return "Staff verified server acceptance"
	case "resolve_not_accepted":
		return "Staff verified non-acceptance"
	case "close_uncertain":
		return "Unknown outcome closed without retry"
	case "claimed":
		return "Worker reserved this message"
	case "transport_intent":
		return "SMTP attempt authorized"
	case "body_started":
		return "Message body transfer authorized"
	case "transport_outcome":
		return "SMTP result recorded"
	case "lease_expired":
		return "Interrupted worker recovered"
	}
	return strings.ReplaceAll(action, "_", " ")
}
func StageLabel(stage string) string {
	switch stage {
	case "final_acknowledgment":
		return "Final SMTP acknowledgment"
	case "starttls", "tls":
		return "TLS connection"
	case "authentication":
		return "SMTP authentication"
	case "recipient":
		return "Recipient acceptance"
	case "sender":
		return "Sender acceptance"
	case "body":
		return "Message body"
	case "lease_recovery":
		return "Interrupted worker recovery"
	}
	return strings.ReplaceAll(stage, "_", " ")
}

func Terminal(state string) bool {
	return state == "accepted" || state == "cancelled" || state == "closed"
}
func Allows(state, action string) bool {
	switch state {
	case "prepared":
		return action == "send" || action == "cancel"
	case "failed", "blocked":
		return action == "retry" || action == "cancel"
	case "queued", "scheduled":
		return action == "cancel" || action == "schedule"
	case "checking", "sending":
		return action == "cancel"
	case "uncertain":
		return action == "resolve_accepted" || action == "resolve_not_accepted" || action == "close_uncertain" || action == "cancel"
	}
	return false
}
