// Package confirmation owns reviewed hold and availability response rounds.
package confirmation

import (
	"encoding/json"
	"time"
)

type Query struct {
	Kind         string `json:"kind"`
	State        string `json:"state"`
	Search       string `json:"q"`
	CompanyID    int64  `json:"company_id"`
	RespondentID int64  `json:"respondent_id"`
	Page         int    `json:"page"`
	HistoryPage  int    `json:"history_page"`
}
type Counts struct {
	Total     int64 `json:"total"`
	Pending   int64 `json:"pending"`
	Accepted  int64 `json:"accepted"`
	Declined  int64 `json:"declined"`
	Backup    int64 `json:"backup"`
	Expired   int64 `json:"expired"`
	Withdrawn int64 `json:"withdrawn"`
}
type Vendor struct {
	ID     int64  `json:"id"`
	Name   string `json:"name"`
	Counts Counts `json:"counts"`
}
type Option struct {
	ID    int64  `json:"id"`
	Label string `json:"label"`
}
type Window struct {
	Start string `json:"start"`
	End   string `json:"end"`
}
type Question struct {
	TargetID             int64    `json:"target_id"`
	UnitID               int64    `json:"unit_id"`
	CompanyID            int64    `json:"company_id"`
	Kind                 string   `json:"kind"`
	Number               string   `json:"number"`
	Vendor               string   `json:"vendor"`
	Market               string   `json:"market"`
	Format               string   `json:"format"`
	Digital              bool     `json:"digital"`
	Start                string   `json:"start"`
	End                  string   `json:"end"`
	Windows              []Window `json:"windows"`
	VendorCost           string   `json:"vendor_cost"`
	QuotedCost           string   `json:"quoted_cost"`
	Spots                string   `json:"spots"`
	Width                int64    `json:"pixel_width"`
	Height               int64    `json:"pixel_height"`
	BleedWidth           int64    `json:"bleed_width"`
	BleedHeight          int64    `json:"bleed_height"`
	ShipToID             int64    `json:"ship_to_id"`
	NeedsDimensionReview bool     `json:"dimensions_need_review"`
	CustomSpecID         int64    `json:"custom_spec_id"`
	OfficialSpecID       int64    `json:"official_spec_id"`
	Available            bool     `json:"available"`
	SourceState          string   `json:"source_state"`
	SourceReason         string   `json:"source_reason"`
	SourceBackup         string   `json:"source_backup"`
	SourceRequested      string   `json:"source_requested"`
	Basis                string   `json:"basis"`
}
type Answer struct {
	ShipTo         *Address `json:"ship_to,omitempty"`
	TargetID       int64    `json:"target_id"`
	Revision       int64    `json:"revision"`
	Generation     int      `json:"generation"`
	State          string   `json:"state"`
	Reason         string   `json:"reason"`
	BackupUntil    string   `json:"backup_until"`
	PixelWidth     int64    `json:"pixel_width"`
	PixelHeight    int64    `json:"pixel_height"`
	BleedWidth     int64    `json:"bleed_width"`
	BleedHeight    int64    `json:"bleed_height"`
	ShipToID       int64    `json:"ship_to_id"`
	SpecDocumentID int64    `json:"spec_document_id"`
	SpecFileID     int64    `json:"spec_file_id"`
}
type Row struct {
	Message          string    `json:"message"`
	CapturedQuestion *Question `json:"captured_question,omitempty"`
	Question         Question  `json:"question"`
	Revision         int64     `json:"revision"`
	Generation       int       `json:"generation"`
	RequestID        int64     `json:"request_id"`
	State            string    `json:"state"`
	Expired          bool      `json:"expired"`
	Stale            bool      `json:"stale"`
	CanRespond       bool      `json:"can_respond"`
	HoldUntil        string    `json:"hold_until"`
	ResponseDue      string    `json:"response_due"`
	RequestedAt      string    `json:"requested_at"`
	AnsweredAt       string    `json:"answered_at"`
	AnsweredBy       int64     `json:"answered_by"`
	AnsweredContact  int64     `json:"answered_contact"`
	Actor            string    `json:"actor"`
	Answer           Answer    `json:"answer"`
	Proof            string    `json:"proof"`
}
type Event struct {
	ID                          int64
	Action, Kind, Actor, Reason string
	TargetID                    int64
	At                          time.Time
	Before, After               json.RawMessage
}
type Workspace struct {
	CampaignID     int64    `json:"campaign_id"`
	CampaignName   string   `json:"campaign_name"`
	CompanyID      int64    `json:"company_id"`
	CompanyName    string   `json:"company_name"`
	Stage          int      `json:"stage"`
	Archived       bool     `json:"archived"`
	Hidden         bool     `json:"hidden"`
	Vendor         bool     `json:"vendor"`
	Query          Query    `json:"query"`
	Rows           []Row    `json:"rows"`
	Vendors        []Vendor `json:"vendors"`
	Counts         Counts   `json:"counts"`
	Filtered       int64    `json:"filtered"`
	HasMore        bool     `json:"has_more"`
	HistoryHasMore bool     `json:"history_has_more"`
	Recipients     []Option `json:"recipients"`
	Addresses      []Option `json:"addresses"`
	Documents      []Option `json:"documents"`
	Respondents    []Option `json:"respondents"`
	History        []Event  `json:"history"`
	Prepared       int64    `json:"prepared_notifications"`
	Review         *Review  `json:"review,omitempty"`
	Proof          string   `json:"proof"`
	SourceReady    bool     `json:"source_ready"`
}
type Target struct {
	ID         int64  `json:"id"`
	Revision   int64  `json:"revision"`
	Generation int    `json:"generation"`
	Proof      string `json:"proof"`
}
type Address struct {
	Name    string `json:"name"`
	Address string `json:"address"`
	City    string `json:"city"`
	State   string `json:"state"`
	ZIP     string `json:"zip"`
}
type Command struct {
	Action       string   `json:"action"`
	Kind         string   `json:"kind"`
	Preview      bool     `json:"preview"`
	Proof        string   `json:"proof"`
	ReviewToken  string   `json:"review_token"`
	RequestKey   string   `json:"request_key"`
	Reason       string   `json:"reason"`
	Subject      string   `json:"subject"`
	Message      string   `json:"message"`
	ResponseDue  string   `json:"response_due"`
	HoldUntil    string   `json:"hold_until"`
	Acknowledged bool     `json:"acknowledged"`
	Certified    bool     `json:"certified"`
	Targets      []Target `json:"targets"`
	Answers      []Answer `json:"answers"`
	Contacts     []int64  `json:"contacts"`
	Address      *Address `json:"address,omitempty"`
}
type Review struct {
	Token             string
	Action, Company   string
	Rows              []Row
	Count             int
	PreparedCancelled int64
	Warnings          []string
}
type Result struct {
	RequestID int64  `json:"request_id"`
	Count     int    `json:"count"`
	Message   string `json:"message"`
	AddressID int64  `json:"address_id"`
}
type Response struct {
	Review *Review `json:"review,omitempty"`
	Result *Result `json:"result,omitempty"`
}
type Invalid struct{ Fields map[string]string }

func (e *Invalid) Error() string { return "Review the confirmation details." }
func Problem(s string) error     { return &Invalid{Fields: map[string]string{"_form": s}} }

type Task struct {
	CampaignID int64  `json:"campaign_id"`
	Name       string `json:"name"`
	Pending    int64  `json:"pending"`
}

func NoticeSubject(kind, subject string) string {
	if subject != "" {
		return subject
	}
	if kind == "hold" {
		return "Please confirm holds"
	}
	return "Please reconfirm availability"
}
