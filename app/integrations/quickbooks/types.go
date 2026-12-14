package quickbooks

import (
	"encoding/json"
	"gohst/app/finance"
	"time"
)

type Config struct {
	ClientID     string
	ClientSecret string
	Redirect     string
	Environment  string
	Fingerprint  string
}
type Tokens struct {
	Access         string `json:"access_token"`
	Refresh        string `json:"refresh_token"`
	Expires        int    `json:"expires_in"`
	RefreshExpires int    `json:"x_refresh_token_expires_in"`
}
type Connection struct {
	Realm             string    `json:"realm_id"`
	Environment       string    `json:"environment"`
	Company           string    `json:"company"`
	Cipher            []byte    `json:"-"`
	KeyID             string    `json:"-"`
	ConfigFingerprint string    `json:"-"`
	Expires           time.Time `json:"access_expires"`
	RefreshExpires    time.Time `json:"refresh_expires"`
	Alias             bool      `json:"legacy_alias"`
	Reason            string    `json:"reason"`
	Revision          int64     `json:"revision"`
	Deleted           bool      `json:"is_deleted"`
}

func (c Connection) Namespace() string { return "qbo:" + c.Environment + ":" + c.Realm }

type Ticket struct {
	StateHash   string
	CookieHash  string
	ActorID     int64
	AuthVersion int64
	Fingerprint string
	Redirect    string
	Environment string
	Expires     time.Time
}
type Criteria struct {
	Invoices []string `json:"invoice_ids"`
	Bills    []string `json:"bill_ids"`
	From     string   `json:"from"`
	Until    string   `json:"until"`
	Complete bool     `json:"complete_history"`
}
type Job struct {
	ID          int64     `json:"id"`
	CampaignID  int64     `json:"campaign_id"`
	ActorID     int64     `json:"actor_id"`
	AuthVersion int64     `json:"-"`
	RequestKey  string    `json:"-"`
	Criteria    Criteria  `json:"criteria"`
	Realm       string    `json:"realm_id"`
	Environment string    `json:"environment"`
	Fingerprint string    `json:"-"`
	State       string    `json:"state"`
	Error       string    `json:"error"`
	StatementID int64     `json:"statement_id"`
	Lease       string    `json:"-"`
	CreatedAt   time.Time `json:"created_at"`
}
type Page struct {
	Connection      Connection `json:"connection"`
	Configured      bool       `json:"configured"`
	EncryptionReady bool       `json:"encryption_ready"`
	NeedsReconnect  bool       `json:"needs_reconnect"`
	Redirect        string     `json:"redirect_uri"`
	CanManage       bool       `json:"can_manage"`
	Jobs            []Job      `json:"jobs"`
	CampaignID      int64      `json:"campaign_id"`
}
type Capture struct {
	Rows     []finance.Observation
	Body     json.RawMessage
	Observed string
}
