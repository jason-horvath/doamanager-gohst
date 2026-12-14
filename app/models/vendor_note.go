package models

import (
	"encoding/json"
	"time"
)

type VendorNoteFilter struct {
	Query    string `json:"q"`
	State    string `json:"state"`
	Sort     string `json:"sort"`
	VendorID int64  `json:"vendor_id"`
	Page     int    `json:"page"`
	PageSize int    `json:"page_size"`
}
type VendorNote struct {
	ID            int64           `json:"id"`
	LegacyID      *int64          `json:"legacy_id,omitempty"`
	CampaignID    int64           `json:"campaign_id"`
	VendorID      int64           `json:"vendor_id"`
	Vendor        string          `json:"vendor"`
	VendorMissing bool            `json:"vendor_missing"`
	VendorDeleted bool            `json:"vendor_deleted"`
	Body          string          `json:"body"`
	Format        string          `json:"format"`
	Visibility    string          `json:"visibility"`
	Origin        string          `json:"origin"`
	Author        string          `json:"author"`
	SourceUserID  *int64          `json:"source_user_id,omitempty"`
	SourceDate    string          `json:"source_date"`
	CreatedAt     *time.Time      `json:"created_at,omitempty"`
	SubmissionID  *int64          `json:"submission_id,omitempty"`
	Revision      int64           `json:"revision"`
	Archived      bool            `json:"archived"`
	Corrected     bool            `json:"corrected"`
	RequestID     int64           `json:"request_id"`
	Source        json.RawMessage `json:"-"`
}
type VendorNotes struct {
	Campaign   Campaign         `json:"campaign"`
	CompanyID  int64            `json:"company_id"`
	Portal     bool             `json:"portal"`
	Items      []VendorNote     `json:"items"`
	Total      int64            `json:"total"`
	Filter     VendorNoteFilter `json:"filter"`
	Vendors    []FlightOption   `json:"vendors"`
	ImportedAt *time.Time       `json:"imported_at"`
	Detail     VendorNote       `json:"detail"`
	History    AuditHistory     `json:"history"`
}
type VendorNoteChange struct {
	Revision   int64  `json:"revision"`
	RequestKey string `json:"request_key"`
	VendorID   int64  `json:"vendor_id"`
	Body       string `json:"body"`
	Reason     string `json:"reason"`
}
