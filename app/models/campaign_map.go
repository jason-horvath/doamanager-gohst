package models

import "time"

type CampaignMapFilter struct {
	Query      string `json:"q"`
	MarketID   int64  `json:"market_id"`
	State      string `json:"state"`
	Type       string `json:"type"`
	Format     string `json:"format"`
	Vendors    string `json:"vendors"`
	Page       int    `json:"page"`
	TargetPage int    `json:"target_page"`
}
type MapPurchases struct {
	Agency int64 `json:"agency"`
	Client int64 `json:"client"`
}
type CampaignMapInput struct {
	Snapshot          CampaignPDFSnapshot
	Purchases         map[int64]MapPurchases
	HistoryCapturedAt *time.Time
	TargetCapturedAt  *time.Time
	Markets           []FlightOption
}
type CampaignMapBoard struct {
	Found          bool     `json:"inventory_found"`
	Archived       bool     `json:"inventory_archived"`
	EntryID        int64    `json:"entry_id"`
	ID             int64    `json:"id"`
	MarketID       int64    `json:"market_id"`
	Market         string   `json:"market"`
	Pin            string   `json:"pin"`
	Identifier     string   `json:"identifier"`
	Name           string   `json:"name"`
	Address        string   `json:"address"`
	Vendor         string   `json:"vendor,omitempty"`
	Format         string   `json:"format"`
	Facing         string   `json:"facing"`
	Width          string   `json:"width_inches"`
	Height         string   `json:"height_inches"`
	Selected       bool     `json:"selected"`
	Digital        bool     `json:"digital"`
	Latitude       *float64 `json:"latitude"`
	Longitude      *float64 `json:"longitude"`
	Closest        string   `json:"closest"`
	InRange        int      `json:"in_range"`
	PreviousAgency *int64   `json:"previous_agency_completed_campaigns"`
	PreviousClient *int64   `json:"previous_client_completed_campaigns"`
	Excluded       string   `json:"excluded"`
}
type CampaignMapTarget struct {
	CampaignPDFTarget
	Market string `json:"market"`
}
type CampaignMapPoint struct {
	Planning  bool    `json:"planning,omitempty"`
	Kind      string  `json:"kind"`
	ID        int64   `json:"id"`
	EntryID   int64   `json:"entry_id,omitempty"`
	Pin       string  `json:"pin"`
	Label     string  `json:"label"`
	Address   string  `json:"address"`
	Market    string  `json:"market"`
	Vendor    string  `json:"vendor,omitempty"`
	Digital   bool    `json:"digital"`
	Selected  bool    `json:"selected"`
	Latitude  float64 `json:"latitude"`
	Longitude float64 `json:"longitude"`
}
type CampaignMapData struct {
	ProximityRadii []float64          `json:"proximity_radii,omitempty"`
	Fingerprint    string             `json:"fingerprint"`
	Points         []CampaignMapPoint `json:"points"`
	Radius         float64            `json:"radius_miles"`
}
type CampaignMapPage struct {
	Campaign          Campaign            `json:"campaign"`
	Filter            CampaignMapFilter   `json:"filter"`
	Fingerprint       string              `json:"fingerprint"`
	Format            string              `json:"format"`
	VendorNames       bool                `json:"vendor_names"`
	MaxProximity      float64             `json:"max_proximity_miles"`
	Radius            float64             `json:"radius_miles"`
	SourceCapturedAt  *time.Time          `json:"source_captured_at"`
	HistoryCapturedAt *time.Time          `json:"history_captured_at"`
	TargetCapturedAt  *time.Time          `json:"target_captured_at"`
	TargetIncomplete  bool                `json:"target_incomplete"`
	CalculatedAt      time.Time           `json:"calculated_at"`
	Boards            []CampaignMapBoard  `json:"boards"`
	Targets           []CampaignMapTarget `json:"targets"`
	Markets           []FlightOption      `json:"markets"`
	BoardTotal        int                 `json:"board_total"`
	UniqueBoards      int                 `json:"unique_boards"`
	Selected          int                 `json:"selected"`
	MapOnly           int                 `json:"map_only"`
	Unmapped          int                 `json:"unmapped"`
	PinTotal          int                 `json:"pin_total"`
	TargetTotal       int                 `json:"target_total"`
	Warnings          []string            `json:"warnings"`
}
