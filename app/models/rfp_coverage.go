package models

import "time"

type RFPCoverageFilter struct {
	Query     string `json:"q"`
	State     string `json:"state"`
	CompanyID int64  `json:"company_id"`
	MarketID  int64  `json:"market_id"`
	Page      int    `json:"page"`
}
type RFPCoverageCounts struct {
	Vendors    int64 `json:"vendors"`
	Responded  int64 `json:"responded"`
	Waiting    int64 `json:"waiting"`
	Boards     int64 `json:"boards"`
	Yes        int64 `json:"yes"`
	No         int64 `json:"no"`
	Unanswered int64 `json:"unanswered"`
	Unknown    int64 `json:"unknown"`
}
type RFPCoverageVendor struct {
	RequestID      int64             `json:"request_id"`
	ID             int64             `json:"id"`
	Name           string            `json:"name"`
	QueueRows      int64             `json:"queue_rows"`
	Native         bool              `json:"published"`
	RequestState   string            `json:"request_state"`
	Declined       bool              `json:"declined"`
	ResponseBoards int64             `json:"response_boards"`
	Counts         RFPCoverageCounts `json:"counts"`
}

func (v RFPCoverageVendor) Status() string {
	if v.Declined {
		return "Declined"
	}
	if v.Counts.Responded == 0 {
		return "Awaiting response"
	}
	if v.Counts.Unanswered > 0 {
		return "Partial coverage"
	}
	if v.Counts.Boards == 0 {
		return "Responded outside current scope"
	}
	return "Complete coverage"
}

type RFPCoverageBoard struct {
	ID          int64    `json:"id"`
	CompanyID   int64    `json:"company_id"`
	Vendor      string   `json:"vendor"`
	Number      string   `json:"number"`
	MarketID    int64    `json:"market_id"`
	Market      string   `json:"market"`
	Format      string   `json:"format"`
	Address     string   `json:"address"`
	Available   int      `json:"available"`
	Provenance  string   `json:"provenance"`
	EvidenceID  int64    `json:"evidence_id"`
	Latitude    *float64 `json:"latitude"`
	Longitude   *float64 `json:"longitude"`
	HistoryRows int64    `json:"history_rows"`
}

func (b RFPCoverageBoard) Status() string {
	if b.Available == 1 {
		return "Available"
	}
	if b.Available == 2 {
		return "Unavailable"
	}
	if b.Provenance != "" {
		return "Unknown answer"
	}
	return "Awaiting response"
}

type RFPCoverage struct {
	Campaign       Campaign            `json:"campaign"`
	Filter         RFPCoverageFilter   `json:"filter"`
	Totals         RFPCoverageCounts   `json:"totals"`
	Vendors        []RFPCoverageVendor `json:"vendors"`
	Boards         []RFPCoverageBoard  `json:"boards,omitempty"`
	Total          int64               `json:"total"`
	Markets        []FlightOption      `json:"markets"`
	ImportedAt     *time.Time          `json:"index_captured_at"`
	BaseCapturedAt *time.Time          `json:"base_captured_at"`
}
type RFPCoveragePoint struct {
	ListTitle string   `json:"list_title"`
	ID        int64    `json:"id"`
	Type      string   `json:"type"`
	Label     string   `json:"label"`
	Market    string   `json:"market"`
	Address   string   `json:"address"`
	Latitude  *float64 `json:"latitude"`
	Longitude *float64 `json:"longitude"`
	Available int      `json:"available"`
}
type RFPCoverageMap struct {
	Points  []RFPCoveragePoint `json:"points"`
	Total   int64              `json:"total"`
	Mapped  int64              `json:"mapped"`
	Page    int                `json:"page"`
	HasMore bool               `json:"has_more"`
	Targets bool               `json:"targets"`
}
type RFPCoverageHistory struct {
	Filter     RFPCoverageFilter     `json:"filter"`
	CampaignID int64                 `json:"campaign_id"`
	BoardID    int64                 `json:"board_id"`
	Items      []RFPCoverageEvidence `json:"items"`
	Page       int                   `json:"page"`
	Total      int64                 `json:"total"`
}
type RFPCoverageEvidence struct {
	Line    RFPLine `json:"answer"`
	ID      int64   `json:"id"`
	Origin  string  `json:"origin"`
	Date    string  `json:"date"`
	Deleted bool    `json:"deleted"`
	Body    string  `json:"body"`
}
