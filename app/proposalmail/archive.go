package proposalmail

import (
	"encoding/json"
	"time"
)

type SourceField struct {
	Label string `json:"label"`
	Value string `json:"value"`
}
type AttachmentVersion struct {
	ID     int64     `json:"id"`
	Name   string    `json:"name"`
	Method string    `json:"method"`
	Actor  string    `json:"actor"`
	Reason string    `json:"reason"`
	At     time.Time `json:"at"`
}
type Attachment struct {
	History        []AttachmentVersion `json:"recent_versions"`
	Version        int64               `json:"retained_version"`
	FileName       string              `json:"retained_name"`
	Digest         string              `json:"retained_sha256"`
	Size           int64               `json:"retained_size"`
	Method         string              `json:"retained_method"`
	State          string              `json:"transfer_state"`
	Detail         string              `json:"transfer_detail"`
	LinkID         int64               `json:"link_id"`
	DocumentID     int64               `json:"document_id"`
	Name           string              `json:"name"`
	SourcePath     string              `json:"source_path"`
	LinkStatus     string              `json:"link_status"`
	DocumentStatus string              `json:"document_status"`
}
type Archive struct {
	CanManage   bool            `json:"can_manage_files"`
	RequestKey  string          `json:"-"`
	CampaignID  int64           `json:"campaign_id"`
	Campaign    string          `json:"campaign"`
	ID          int64           `json:"id"`
	Snapshot    int64           `json:"snapshot"`
	CapturedAt  time.Time       `json:"captured_at"`
	ImportedAt  *time.Time      `json:"imported_at"`
	SHA         string          `json:"sha256"`
	Subject     string          `json:"subject"`
	Body        string          `json:"-"`
	Original    json.RawMessage `json:"original"`
	Fields      []SourceField   `json:"fields"`
	Attachments []Attachment    `json:"attachments"`
}
