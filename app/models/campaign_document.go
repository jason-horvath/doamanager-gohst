package models

import (
	"encoding/json"
	"fmt"
	"time"
)

type DocumentFilter struct {
	Query     string `json:"q"`
	State     string `json:"state"`
	Sort      string `json:"sort"`
	Scope     string `json:"scope"`
	TypeID    int64  `json:"type_id"`
	CompanyID int64  `json:"company_id"`
	Included  string `json:"included"`
	Page      int    `json:"page"`
	PageSize  int    `json:"page_size"`
}

// DocumentRecord is the shared master catalog projection. Campaigns use the same record and retained versions.
type DocumentRecord struct {
	HasCampaignLink     bool              `json:"has_campaign_link"`
	CampaignLinkDeleted bool              `json:"campaign_link_deleted"`
	ID                  int64             `json:"id"`
	LegacyID            *int64            `json:"legacy_id"`
	CampaignID          int64             `json:"campaign_id"`
	Revision            int64             `json:"revision"`
	Data                json.RawMessage   `json:"-"`
	Values              map[string]string `json:"values"`
	File                FlightAsset       `json:"file"`
	Company             string            `json:"company"`
	TypeName            string            `json:"type_name"`
	Author              string            `json:"author"`
	Contact             string            `json:"contact"`
	Deleted             bool              `json:"is_deleted"`
	LinkDeleted         bool              `json:"link_deleted"`
	Shared              bool              `json:"shared"`
	Supporting          bool              `json:"supporting"`
	Available           bool              `json:"available"`
}

func (d DocumentRecord) Value(k string) string { return d.Values[k] }
func (d DocumentRecord) Name() string {
	if d.Value("title") != "" {
		return d.Value("title")
	}
	if d.File.Name != "" {
		return d.File.Name
	}
	return fmt.Sprintf("Document #%d", d.ID)
}

// CampaignDocument remains a source-compatible name for scoped campaign consumers.
type CampaignDocument = DocumentRecord

type DocumentLink struct {
	ID       int64  `json:"id"`
	Type     int    `json:"owner_type"`
	OwnerID  int64  `json:"owner_id"`
	VendorID int64  `json:"vendor_id"`
	Deleted  bool   `json:"is_deleted"`
	Label    string `json:"label"`
}
type CampaignDocuments struct {
	LinkTotal  int64              `json:"link_total"`
	Campaign   Campaign           `json:"campaign"`
	CompanyID  int64              `json:"company_id"`
	Portal     bool               `json:"portal"`
	CanUpload  bool               `json:"can_upload"`
	Items      []CampaignDocument `json:"items"`
	Total      int64              `json:"total"`
	Filter     DocumentFilter     `json:"filter"`
	ImportedAt *time.Time         `json:"imported_at"`
	Detail     CampaignDocument   `json:"detail"`
	Links      []DocumentLink     `json:"links,omitempty"`
	Versions   []FlightAsset      `json:"versions,omitempty"`
	FileTotal  int64              `json:"file_total"`
	History    AuditHistory       `json:"history"`
	Types      []FlightOption     `json:"types"`
	Companies  []FlightOption     `json:"companies"`
	ContractID int64              `json:"contract_attachment_id,omitempty"`
}
type DocumentChange struct {
	Revision      int64        `json:"revision"`
	RequestKey    string       `json:"request_key"`
	Title         string       `json:"title"`
	TypeID        int64        `json:"type_id"`
	CompanyID     int64        `json:"company_id"`
	Include       bool         `json:"include_in_proposal"`
	Position      int64        `json:"position"`
	SharedConsent bool         `json:"shared_consent"`
	PartyID       int64        `json:"party_id"`
	File          *FlightAsset `json:"-"`
}
