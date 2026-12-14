package models

import (
	"encoding/json"
	"time"
)

type MediaQuery struct {
	Query         string `json:"q"`
	State         string `json:"state"`
	Page          int    `json:"page"`
	PageSize      int    `json:"page_size"`
	MarketID      *int64 `json:"market_id,omitempty"`
	VendorID      int64  `json:"vendor_id"`
	FormatID      int64  `json:"format_id"`
	Sort          string `json:"sort"`
	Source        string `json:"source"`
	RequestedOnly bool   `json:"requested_only"`
	Target        string `json:"target"`
}
type MediaBoard struct {
	ID        int64    `json:"id"`
	Number    string   `json:"number"`
	Name      string   `json:"name"`
	VendorID  int64    `json:"vendor_id"`
	Vendor    string   `json:"vendor"`
	MarketID  int64    `json:"market_id"`
	Market    string   `json:"market"`
	Format    string   `json:"format"`
	City      string   `json:"city"`
	State     string   `json:"state"`
	ZIP       string   `json:"zip"`
	County    string   `json:"county"`
	Active    bool     `json:"active"`
	Found     bool     `json:"found"`
	PhotoFee  bool     `json:"photo_fee"`
	Latitude  *float64 `json:"latitude"`
	Longitude *float64 `json:"longitude"`
	Digital   bool     `json:"digital"`
	ImageID   int64    `json:"image_id"`
	Width     string   `json:"width"`
	Height    string   `json:"height"`
	AdWidth   string   `json:"ad_width"`
	AdHeight  string   `json:"ad_height"`
}
type MediaEntry struct {
	SelectedQuote           *MediaQuote       `json:"selected_quote,omitempty"`
	PreviousAgency          *int64            `json:"previous_agency_campaigns"`
	PreviousClient          *int64            `json:"previous_client_campaigns"`
	Quote                   *MediaQuote       `json:"quote,omitempty"`
	Reconfirmed             bool              `json:"reconfirmed"`
	ReconfirmationRequested string            `json:"reconfirmation_requested"`
	ID                      int64             `json:"id"`
	CampaignID              int64             `json:"campaign_id"`
	UnitID                  int64             `json:"unit_id"`
	Revision                int64             `json:"revision"`
	Values                  map[string]string `json:"values"`
	Data                    json.RawMessage   `json:"-"`
	SourceData              json.RawMessage   `json:"-"`
	SourceSnapshot          int64             `json:"-"`
	Native                  bool              `json:"native"`
	Board                   MediaBoard        `json:"board"`
	Warnings                []string          `json:"warnings"`
	FlightAssignments       int64             `json:"flight_assignments"`
	StoredProfit            string            `json:"stored_profit"`
	CalculatedProfit        string            `json:"calculated_profit"`
	AncillaryProfit         string            `json:"ancillary_profit"`
	LowMargin               bool              `json:"low_margin"`
	Closest                 *float64          `json:"closest_miles,omitempty"`
}

func (e MediaEntry) Value(k string) string { return e.Values[k] }

type MediaQuote struct {
	Origin           string `json:"origin"`
	ID               int64  `json:"id"`
	Available        int    `json:"available"`
	Rate             string `json:"rate"`
	Production       string `json:"production"`
	Install          string `json:"installation"`
	Spots            int    `json:"spots"`
	Start            string `json:"start"`
	End              string `json:"end"`
	Notes            string `json:"notes"`
	Fingerprint      string `json:"fingerprint"`
	ForcedProduction bool   `json:"forced_production"`
}
type MediaCandidate struct {
	Board            MediaBoard    `json:"board"`
	Quote            MediaQuote    `json:"quote"`
	HistoricRate     string        `json:"historic_rate"`
	HistoricCampaign int64         `json:"historic_campaign"`
	HistoricEntry    int64         `json:"historic_entry"`
	HistoricScope    string        `json:"historic_scope"`
	Existing         []MediaChoice `json:"existing"`
	Excluded         bool          `json:"excluded"`
	Fingerprint      string        `json:"fingerprint"`
}
type MediaChoice struct {
	ID          int64             `json:"id"`
	Revision    int64             `json:"revision"`
	Fingerprint string            `json:"fingerprint,omitempty"`
	Fields      map[string]string `json:"fields,omitempty"`
}
type MediaPricing struct {
	MediaMargin        string `json:"media_margin"`
	ProductionMargin   string `json:"production_margin"`
	InstallMargin      string `json:"install_margin"`
	Commission         string `json:"commission"`
	CommissionOnlyZero bool   `json:"commission_only_zero"`
	IncludeInstall     bool   `json:"include_install"`
	IncludeProduction  bool   `json:"include_production"`
	IncludePhoto       bool   `json:"include_photo"`
	Rule               string `json:"rule"`
}
type MediaCommand struct {
	Action            string        `json:"action"`
	RequestKey        string        `json:"request_key"`
	Reason            string        `json:"reason"`
	Choices           []MediaChoice `json:"choices"`
	Pricing           MediaPricing  `json:"pricing"`
	Source            string        `json:"source"`
	UseHistory        bool          `json:"use_history"`
	LeaveOnMap        *bool         `json:"leave_on_map,omitempty"`
	AgencyFingerprint string        `json:"agency_fingerprint,omitempty"`
}
type MediaResult struct {
	IDs      []int64 `json:"ids"`
	Changed  int     `json:"changed"`
	Replayed bool    `json:"replayed"`
}
type MediaSettings struct {
	MinimumDiscount string `json:"minimum_discount"`
	PhotoFee        string `json:"photo_fee"`
	Fingerprint     string `json:"fingerprint"`
}
type MediaPreviewRow struct {
	Before MediaEntry `json:"before"`
	After  MediaEntry `json:"after"`
}
type MediaPreview struct {
	Campaign Campaign          `json:"campaign"`
	Command  MediaCommand      `json:"command"`
	Rows     []MediaPreviewRow `json:"rows"`
	Settings MediaSettings     `json:"settings"`
	Warnings []string          `json:"warnings"`
}
type MediaWorkspace struct {
	AuditEntries    []MediaAudit                    `json:"audit_entries,omitempty"`
	Media           *CampaignSection[CampaignMedia] `json:"media,omitempty"`
	MarketScope     *CampaignMarket                 `json:"market_scope,omitempty"`
	Campaign        Campaign                        `json:"campaign"`
	Settings        MediaSettings                   `json:"settings"`
	Query           MediaQuery                      `json:"query"`
	Entries         []MediaEntry                    `json:"entries"`
	Candidates      []MediaCandidate                `json:"candidates"`
	Total           int64                           `json:"total"`
	Selected        int64                           `json:"selected"`
	Removed         int64                           `json:"removed"`
	Deleted         int64                           `json:"deleted"`
	Exclusions      int64                           `json:"exclusions"`
	Options         map[string][]FlightOption       `json:"options"`
	CapturedAt      *time.Time                      `json:"captured_at"`
	RequestKey      string                          `json:"request_key,omitempty"`
	Detail          *MediaEntry                     `json:"detail,omitempty"`
	History         AuditHistory                    `json:"history"`
	PurchaseHistory []MediaPurchase                 `json:"purchase_history"`
	PurchaseTotal   int64                           `json:"purchase_total"`
	PurchasePage    int                             `json:"purchase_page"`
}
type MediaPurchase struct {
	EntryID     int64  `json:"entry_id"`
	CampaignID  int64  `json:"campaign_id"`
	Campaign    string `json:"campaign"`
	Agency      string `json:"agency"`
	Client      string `json:"client"`
	ClientRate  string `json:"client_rate"`
	VendorQuote string `json:"vendor_quote"`
	Submitted   string `json:"submitted"`
	Deleted     bool   `json:"is_deleted"`
}

type MediaAudit struct {
	AuditEvent
	Kind     string `json:"kind"`
	RecordID int64  `json:"record_id"`
	Reason   string `json:"reason"`
}
