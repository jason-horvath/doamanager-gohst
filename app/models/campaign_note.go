package models

import "time"

type NoteFilter struct {
	Query    string `json:"q"`
	State    string `json:"state"`
	Sort     string `json:"sort"`
	Page     int    `json:"page"`
	PageSize int    `json:"page_size"`
}
type CampaignNote struct {
	ID              int64      `json:"id"`
	LegacyID        *int64     `json:"legacy_id"`
	CampaignID      int64      `json:"campaign_id"`
	Body            string     `json:"body"`
	Author          string     `json:"author"`
	SourceAuthorID  *int64     `json:"source_author_id"`
	SourceCompanyID *int64     `json:"source_company_id"`
	SourceDate      string     `json:"source_date"`
	CreatedAt       *time.Time `json:"created_at"`
	UpdatedAt       *time.Time `json:"updated_at"`
	UpdatedBy       string     `json:"updated_by"`
	DeletedAt       *time.Time `json:"deleted_at"`
	IsDeleted       bool       `json:"is_deleted"`
	NoteDeleted     bool       `json:"note_deleted"`
	LinkDeleted     bool       `json:"link_deleted"`
	Shared          bool       `json:"shared"`
	Revision        int64      `json:"revision"`
}
type CampaignNotes struct {
	Campaign   Campaign       `json:"campaign"`
	Items      []CampaignNote `json:"items"`
	Total      int64          `json:"total"`
	Filter     NoteFilter     `json:"filter"`
	ImportedAt *time.Time     `json:"imported_at"`
}
type NoteChange struct {
	Revision   int64  `json:"revision"`
	Body       string `json:"body"`
	RequestKey string `json:"request_key,omitempty"`
}
