package models

import (
	"encoding/json"
	"time"
)

type ActivityFilter struct {
	BeforeID   int64  `json:"before_id"`
	Limit      int    `json:"limit"`
	Category   string `json:"category"`
	EventType  string `json:"event_type"`
	EntityKind string `json:"entity_kind"`
	EntityID   *int64 `json:"entity_id,omitempty"`
	CampaignID int64  `json:"campaign_id"`
	Actor      string `json:"actor"`
	ActorType  string `json:"actor_type"`
	Query      string `json:"q"`
	Date       string `json:"date"`
	Context    string `json:"context"`
}
type ActivityOption struct {
	Code         string `json:"code"`
	Label        string `json:"label"`
	Category     string `json:"category"`
	Count        int64  `json:"count"`
	Configurable bool   `json:"configurable"`
}
type ActivityCatalog struct {
	Events   []ActivityOption `json:"events"`
	Entities []ActivityOption `json:"entities"`
	Actors   []ActivityOption `json:"actors"`
}
type ActivityField struct {
	Label string `json:"label"`
	Value string `json:"value"`
	URL   string `json:"url,omitempty"`
}
type ActivityBlock struct {
	Title  string          `json:"title"`
	Fields []ActivityField `json:"fields"`
}
type ActivityImage struct {
	URL string `json:"url"`
	Alt string `json:"alt"`
}
type ActivityMapPoint struct {
	Latitude  float64 `json:"latitude"`
	Longitude float64 `json:"longitude"`
	Label     string  `json:"label"`
}
type ActivityEvent struct {
	OpenURL       string             `json:"open_url"`
	PrimaryText   string             `json:"primary_text"`
	SecondaryText string             `json:"secondary_text"`
	Indicators    []ActivityField    `json:"indicators"`
	MapPoints     []ActivityMapPoint `json:"map_points"`

	ID              int64           `json:"id"`
	LegacyID        *int64          `json:"legacy_id,omitempty"`
	EventType       string          `json:"event_type"`
	EventLabel      string          `json:"event_label"`
	Category        string          `json:"category"`
	Severity        string          `json:"severity"`
	OccurredAt      *time.Time      `json:"occurred_at"`
	OccurredRaw     string          `json:"occurred_raw"`
	ActorType       string          `json:"actor_type"`
	ActorLabel      string          `json:"actor_label"`
	ActorLegacyID   *int64          `json:"actor_legacy_id,omitempty"`
	ActorAccountID  *int64          `json:"actor_account_id,omitempty"`
	SubjectType     string          `json:"subject_type"`
	SubjectID       *int64          `json:"subject_id,omitempty"`
	CampaignID      *int64          `json:"campaign_id,omitempty"`
	VendorID        *int64          `json:"vendor_id,omitempty"`
	AgencyID        *int64          `json:"agency_id,omitempty"`
	BoardID         *int64          `json:"board_id,omitempty"`
	DocumentID      *int64          `json:"document_id,omitempty"`
	Title           string          `json:"title"`
	Summary         string          `json:"summary"`
	BatchCount      int             `json:"batch_count"`
	MetadataValid   bool            `json:"metadata_valid"`
	Blocks          []ActivityBlock `json:"blocks"`
	Images          []ActivityImage `json:"images"`
	PDFPreviewURL   string          `json:"pdf_preview_url,omitempty"`
	DocumentURL     string          `json:"document_url,omitempty"`
	NotificationID  int64           `json:"notification_id,omitempty"`
	IsRead          bool            `json:"is_read"`
	SourceMetadata  json.RawMessage `json:"-"`
	Enrichment      json.RawMessage `json:"-"`
	ThumbnailSource string          `json:"-"`
	ActorContactID  *int64          `json:"-"`
	ActorCompanyID  *int64          `json:"-"`
}
type ActivityPage struct {
	Items   []ActivityEvent `json:"items"`
	Filter  ActivityFilter  `json:"filter"`
	HasMore bool            `json:"has_more"`
	NextID  int64           `json:"next_id"`
	Catalog ActivityCatalog `json:"catalog"`
}
type NotificationInbox struct {
	Items     []ActivityEvent `json:"items"`
	Unread    int64           `json:"unread"`
	ThroughID int64           `json:"through_id"`
	HasMore   bool            `json:"has_more"`
	NextID    int64           `json:"next_id"`
}
type NotificationSettings struct {
	Revision     int64             `json:"revision"`
	DefaultScope string            `json:"default_scope"`
	Overrides    map[string]string `json:"overrides"`
	Catalog      []ActivityOption  `json:"catalog"`
	LegacyLinked bool              `json:"legacy_linked"`
}
type NotificationChanges struct {
	Revision     int64              `json:"revision"`
	DefaultScope string             `json:"default_scope"`
	Overrides    map[string]*string `json:"overrides"`
}

// Draft has provider-independent data. The repository publisher commits it in
// the caller's business transaction, including dedupe and recipient selection.
type ActivityDraft struct {
	OperationKey, EventType, Category, SubjectType, Title, Summary string
	SubjectID, ActorID                                             int64
	CampaignID                                                     int64
	Metadata                                                       map[string]any
	RelatedLegacyUsers                                             []int64
	DirectAccounts                                                 []int64
}
type ShareActivity struct {
	UserIDs []int64 `json:"user_ids"`
}
type ActivityUser struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}
