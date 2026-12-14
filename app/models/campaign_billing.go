package models

import (
	"gohst/app/billing"
	"time"
)

type BillingInput struct {
	Campaign           Campaign       `json:"campaign"`
	Source             billing.Input  `json:"source"`
	FlightImportedAt   *time.Time     `json:"flight_imported_at"`
	ContractImportedAt *time.Time     `json:"contract_imported_at"`
	FlightOptions      []FlightOption `json:"flight_options"`
	VendorOptions      []FlightOption `json:"vendor_options"`
	MarketOptions      []FlightOption `json:"market_options"`
}
type BillingFilter struct {
	Query      string `json:"q"`
	From       string `json:"from"`
	Until      string `json:"until"`
	RowKey     string `json:"row_key"`
	FlightID   int64  `json:"flight_id"`
	VendorID   int64  `json:"vendor_id"`
	MarketID   int64  `json:"market_id"`
	Page       int    `json:"page"`
	ColumnPage int    `json:"column_page"`
	ChargePage int    `json:"charge_page"`
	IssuePage  int    `json:"issue_page"`
}
type BillingCell struct {
	Date    string `json:"date"`
	Amount  string `json:"amount"`
	Unknown int    `json:"unknown"`
	Count   int    `json:"count"`
}
type BillingRow struct {
	Key     string        `json:"key"`
	Unit    string        `json:"unit"`
	Market  string        `json:"market"`
	Vendor  string        `json:"vendor"`
	URL     string        `json:"url"`
	BoardID int64         `json:"board_id"`
	Cells   []BillingCell `json:"cells"`
	Total   string        `json:"total"`
	Unknown int           `json:"unknown"`
}
type BillingDate struct {
	Date    string `json:"date"`
	Total   string `json:"total"`
	Unknown int    `json:"unknown"`
	Count   int    `json:"count"`
	Bar     int    `json:"bar"`
}
type CampaignBilling struct {
	Campaign           Campaign         `json:"campaign"`
	Filter             BillingFilter    `json:"filter"`
	Ready              bool             `json:"ready"`
	Fingerprint        string           `json:"fingerprint"`
	Basis              string           `json:"basis"`
	BillingTime        int              `json:"billing_time"`
	CalculatedAt       time.Time        `json:"calculated_at"`
	FlightImportedAt   *time.Time       `json:"flight_imported_at"`
	ContractImportedAt *time.Time       `json:"contract_imported_at"`
	Rows               []BillingRow     `json:"rows"`
	Dates              []BillingDate    `json:"dates"`
	Charges            []billing.Charge `json:"charges"`
	Issues             []billing.Issue  `json:"issues"`
	Total              string           `json:"total"`
	VisibleTotal       string           `json:"visible_total"`
	Unallocated        string           `json:"unallocated"`
	Unknown            int              `json:"unknown"`
	Excluded           int              `json:"excluded"`
	RowTotal           int              `json:"row_total"`
	DateTotal          int              `json:"date_total"`
	ChargeTotal        int              `json:"charge_total"`
	IssueTotal         int              `json:"issue_total"`
	FlightOptions      []FlightOption   `json:"flight_options"`
	VendorOptions      []FlightOption   `json:"vendor_options"`
	MarketOptions      []FlightOption   `json:"market_options"`
}
