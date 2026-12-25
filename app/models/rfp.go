package models

import "time"

// RFP DTOs deliberately exclude client prices, internal notes, credentials and
// unrelated company contacts. The same DTOs back server pages and the API.
type RFPRequest struct {
	ResponseDue    string     `json:"response_due"`
	Native         bool       `json:"native"`
	ID             int64      `json:"id"`
	CampaignID     int64      `json:"campaign_id"`
	CompanyID      int64      `json:"company_id"`
	CampaignName   string     `json:"campaign_name"`
	CompanyName    string     `json:"company_name"`
	State          string     `json:"state"`
	Revision       int64      `json:"revision"`
	Message        string     `json:"message"`
	Note           string     `json:"note"`
	DeclineReason  string     `json:"decline_reason"`
	UpdatedAt      time.Time  `json:"updated_at"`
	SubmittedAt    *time.Time `json:"submitted_at"`
	HeldDeliveries int64      `json:"held_deliveries"`
}
type RFPRecipient struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	Email    string `json:"email"`
	Selected bool   `json:"selected"`
	Default  bool   `json:"default"`
}
type RFPVendor struct {
	Revision         int64  `json:"revision"`
	State            string `json:"state"`
	SelectedContacts int64  `json:"selected_contacts"`
	ID               int64  `json:"id"`
	Name             string `json:"name"`
	Eligible         int64  `json:"eligible"`
}
type RFPStaffPage struct {
	Deadlines    RFPDeadlines   `json:"deadlines"`
	CampaignID   int64          `json:"campaign_id"`
	CampaignName string         `json:"campaign_name"`
	CanRequest   bool           `json:"can_request"`
	BlockReason  string         `json:"block_reason"`
	Vendors      []RFPVendor    `json:"vendors"`
	Requests     []RFPRequest   `json:"requests"`
	CompanyID    int64          `json:"company_id"`
	CompanyName  string         `json:"company_name"`
	Recipients   []RFPRecipient `json:"recipients"`
	Request      *RFPRequest    `json:"request,omitempty"`
	Query        string         `json:"q"`
	Page         int            `json:"page"`
	HasMore      bool           `json:"has_more"`
}
type RFPBrief struct {
	Budget       string           `json:"budget"`
	HardTakeDown string           `json:"hard_take_down"`
	Coverage     string           `json:"coverage"`
	Fields       []RFPBriefField  `json:"fields"`
	Flights      []RFPBriefFlight `json:"flights"`
	Name         string           `json:"name"`
	Client       string           `json:"client"`
	Start        string           `json:"start"`
	End          string           `json:"end"`
	Due          string           `json:"due"`
	ClientDue    string           `json:"client_due"`
	Markets      string           `json:"markets"`
	Formats      string           `json:"formats"`
	Specifics    string           `json:"specifics"`
	Audience     string           `json:"audience"`
}
type RFPLine struct {
	UnitID           int64  `json:"unit_id"`
	Available        int    `json:"available"`
	RateType         int    `json:"rate_type"`
	Rate             string `json:"rate"`
	FourWeekRate     string `json:"four_week_rate"`
	Production       string `json:"production"`
	Installation     string `json:"installation"`
	MarketRate       string `json:"market_rate"`
	Discount         string `json:"discount"`
	Spots            int    `json:"spots"`
	FirstInstall     bool   `json:"first_install"`
	ForcedProduction bool   `json:"forced_production"`
	Start            string `json:"start"`
	End              string `json:"end"`
	Notes            string `json:"notes"`
}
type RFPUnit struct {
	ID         int64   `json:"id"`
	Number     string  `json:"number"`
	Market     string  `json:"market"`
	Format     string  `json:"format"`
	Address    string  `json:"address"`
	Digital    bool    `json:"digital"`
	Eligible   bool    `json:"eligible"`
	Historical bool    `json:"historical"`
	Line       RFPLine `json:"line"`
}
type RFPWorkspace struct {
	Submissions []RFPSubmission `json:"submissions"`
	Request     RFPRequest      `json:"request"`
	Brief       RFPBrief        `json:"brief"`
	CanEdit     bool            `json:"can_edit"`
	BlockReason string          `json:"block_reason"`
	Units       []RFPUnit       `json:"units"`
	Total       int64           `json:"total"`
	Page        int             `json:"page"`
	Query       string          `json:"q"`
	LegacyDraft bool            `json:"legacy_draft"`
}
type RFPCreate struct {
	Subject    string  `json:"subject"`
	Revision   int64   `json:"revision"`
	ContactIDs []int64 `json:"contact_ids"`
	Message    string  `json:"message"`
}
type RFPEdit struct {
	Revision int64     `json:"revision"`
	Lines    []RFPLine `json:"lines"`
	Note     string    `json:"note"`
}
type RFPSubmit struct {
	Revision  int64  `json:"revision"`
	Decline   bool   `json:"decline"`
	Reason    string `json:"reason"`
	Confirmed bool   `json:"confirmed"`
}
type RFPTransition struct {
	Revision int64  `json:"revision"`
	Action   string `json:"action"`
	Reason   string `json:"reason"`
}

type RFPDeadlines struct {
	Revision  int64  `json:"revision"`
	VendorDue string `json:"vendor_due"`
	ClientDue string `json:"client_due"`
}

type RFPSubmission struct {
	ID            int64     `json:"id"`
	Revision      int64     `json:"revision"`
	Actor         string    `json:"actor"`
	Outcome       string    `json:"outcome"`
	CreatedAt     time.Time `json:"created_at"`
	Note          string    `json:"note"`
	DeclineReason string    `json:"decline_reason"`
	Lines         []RFPLine `json:"lines"`
}

type RFPBatchTarget struct {
	CompanyID int64 `json:"company_id"`
	Revision  int64 `json:"revision"`
}
type RFPPublishBatch struct {
	Subject string           `json:"subject"`
	Vendors []RFPBatchTarget `json:"vendors"`
	Message string           `json:"message"`
}

type RFPBriefField struct {
	Label   string `json:"label"`
	Content string `json:"content"`
}
type RFPBriefFlight struct {
	Start string `json:"start"`
	End   string `json:"end"`
}
