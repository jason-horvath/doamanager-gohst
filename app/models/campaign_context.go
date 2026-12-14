package models

import "fmt"

type CampaignMarket struct {
	Formats          string `json:"formats"`
	ID               int64  `json:"id"`
	Name             string `json:"name"`
	Requested        bool   `json:"requested"`
	RequestEntries   int64  `json:"request_entries"`
	Selected         int64  `json:"selected"`
	Boards           int64  `json:"boards"`
	Vendors          int64  `json:"vendors"`
	Removed          int64  `json:"removed"`
	Deleted          int64  `json:"deleted"`
	Other            int64  `json:"other"`
	MissingInventory int64  `json:"missing_inventory"`
	DeletedInventory int64  `json:"deleted_inventory"`
	Total            int64  `json:"total"`
}

func (m CampaignMarket) DisplayName() string {
	if m.Name != "" {
		return m.Name
	}
	if m.ID > 0 {
		return fmt.Sprintf("Unknown market #%d", m.ID)
	}
	return "Unassigned market"
}

type CampaignMarketCounts struct {
	Requested          int64 `json:"requested"`
	WithSelected       int64 `json:"with_selected"`
	UnassignedSelected int64 `json:"unassigned_selected"`
}
type CampaignContext struct {
	BuyerFound          bool               `json:"buyer_found"`
	CancellationID      int64              `json:"cancellation_id"`
	CancellationTitle   string             `json:"cancellation_title"`
	CancellationContent string             `json:"cancellation_content"`
	CoverageID          int64              `json:"coverage_id"`
	Coverage            string             `json:"coverage"`
	BillingTypeID       int64              `json:"billing_type_id"`
	BillingType         string             `json:"billing_type"`
	BillingTimeID       int64              `json:"billing_time_id"`
	BillingTime         string             `json:"billing_time"`
	Strength            string             `json:"strength"`
	ClientRatePercent   *string            `json:"client_rate_percent"`
	PhotoFee            *string            `json:"photo_fee"`
	HoldUntilRaw        string             `json:"hold_until_raw"`
	SubmittedRaw        string             `json:"submitted_raw"`
	SpecsRequested      *int               `json:"specs_requested"`
	POPsRequested       *int               `json:"pops_requested"`
	MediaIDFormat       string             `json:"media_id_format"`
	Radius1             *string            `json:"radius1"`
	Radius2             *string            `json:"radius2"`
	Radius3             *string            `json:"radius3"`
	ExternalID          string             `json:"external_id"`
	CreatedByAPI        *int               `json:"created_by_api"`
	BuyerName           string             `json:"buyer_name"`
	BuyerEmail          string             `json:"buyer_email"`
	Locations           []CampaignLocation `json:"locations"`
}
type CampaignLocation struct {
	ID        int64  `json:"id"`
	ListID    int64  `json:"list_id"`
	Title     string `json:"title"`
	RowStatus *int   `json:"row_status"`
}
