// Package proposalmail is the proposal-specific overview of existing native email sources.
package proposalmail

import "time"

type Query struct {
	TypeID  int64  `json:"type_id"`
	Source  string `json:"source"`
	Purpose string `json:"purpose"`
	State   string `json:"state"`
	View    string `json:"view"`
	Search  string `json:"q"`
	Vendor  int64  `json:"vendor"`
	From    string `json:"from"`
	To      string `json:"to"`
	Sort    string `json:"sort"`
	Page    int    `json:"page"`
}
type Row struct {
	ProviderState       string     `json:"provider_state"`
	ProviderDeliveredAt *time.Time `json:"provider_delivered_at"`
	DeliveryID          *int64     `json:"delivery_id"`
	TypeLabel           string     `json:"type_label"`
	Source              string     `json:"source"`
	ID                  int64      `json:"id"`
	CompanyID           int64      `json:"company_id"`
	Vendor              string     `json:"vendor"`
	Recipient           string     `json:"recipient"`
	Email               string     `json:"email"`
	Subject             string     `json:"subject"`
	Purpose             string     `json:"purpose"`
	State               string     `json:"state"`
	PreparedAt          *time.Time `json:"prepared_at"`
	UpdatedAt           *time.Time `json:"updated_at"`
	AcceptedAt          *time.Time `json:"accepted_at"`
	EarlierSentAt       *time.Time `json:"earlier_sent_at"`
	OpenedAt            *time.Time `json:"opened_at"`
	NextAt              *time.Time `json:"next_attempt_at"`
	Attempts            int        `json:"attempts"`
	Retries             int        `json:"retry_remaining"`
	Error               string     `json:"error"`
	Code                string     `json:"code"`
	Stage               string     `json:"stage"`
	PreparedBy          string     `json:"prepared_by"`
	ApprovedBy          string     `json:"approved_by"`
	Supported           bool       `json:"transport_supported"`
	Attention           bool       `json:"needs_attention"`
	DetailURL           string     `json:"detail_url"`
	Action              string     `json:"suggested_action"`
	Revision            int64      `json:"revision"`
}
type Count struct {
	Key   string `json:"key"`
	Count int64  `json:"count"`
}
type Vendor struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}
type Metrics struct {
	Total     int64      `json:"total"`
	Attention int64      `json:"attention"`
	Active    int64      `json:"active"`
	Accepted  int64      `json:"accepted"`
	Held      int64      `json:"held"`
	Scheduled int64      `json:"scheduled"`
	Oldest    *time.Time `json:"oldest_active_prepared_at"`
	Next      *time.Time `json:"next_attempt_at"`
}
type TypeOption struct {
	ID    int64  `json:"id"`
	Label string `json:"label"`
}
type Page struct {
	Types              []TypeOption `json:"types"`
	Token              string       `json:"token"`
	CampaignID         int64        `json:"campaign_id"`
	Campaign           string       `json:"campaign"`
	Query              Query        `json:"query"`
	Rows               []Row        `json:"rows"`
	Metrics            Metrics      `json:"metrics"`
	Sources            []Count      `json:"sources"`
	Vendors            []Vendor     `json:"vendors"`
	Filtered           int64        `json:"filtered"`
	More               bool         `json:"has_more"`
	HistoricalImported bool         `json:"historical_imported"`
	ReadAt             time.Time    `json:"read_at"`
}

func Purpose(v string) string {
	switch v {
	case "hold":
		return "Hold confirmation"
	case "reconfirm":
		return "Availability reconfirmation"
	case "rfp":
		return "RFP request"
	case "staff_copy":
		return "Staff coordination"
	case "historical":
		return "Historical PHP email"
	}
	return v
}
func State(v string) string {
	switch v {
	case "legacy_sent":
		return "Source marked sent"
	case "legacy_pending":
		return "Historical pending · never replayed"
	case "legacy_failed":
		return "Source permanent failure"
	case "legacy_deleted":
		return "Source deleted · retained history"
	case "scheduled":
		return "Scheduled retry / send"
	case "held":
		return "Held · transport integration required"
	case "source_sent":
		return "Earlier outbox marked sent"
	case "pending":
		return "Earlier outbox pending"
	}
	return v
}
