package models

import (
	"encoding/json"
	"time"
)

type ImageRepairQuery struct {
	Export bool   `json:"-"`
	Query  string `json:"q"`
	Scope  string `json:"scope"`
	Page   int    `json:"page"`
	UnitID int64  `json:"unit_id"`
}
type ImageSource struct {
	Type      string `json:"type"`
	Label     string `json:"label"`
	Key       string `json:"-"`
	Available bool   `json:"available"`
	VersionID int64  `json:"version_id,omitempty"`
}
type ImageRepairItem struct {
	ID               int64             `json:"id"`
	Revision         int64             `json:"revision"`
	Values           map[string]string `json:"values"`
	Digital          bool              `json:"digital"`
	Vendor           string            `json:"vendor"`
	Issues           []string          `json:"issues"`
	MissingImage     bool              `json:"missing_image"`
	UnavailableImage bool              `json:"unavailable_image"`
	Sources          []ImageSource     `json:"sources"`
	Data             json.RawMessage   `json:"-"`
	SourceData       json.RawMessage   `json:"-"`
	SourceSnapshot   int64             `json:"-"`
}

func (i ImageRepairItem) Value(k string) string { return i.Values[k] }

type ImageRepairPage struct {
	CurrentReview      ImageReview           `json:"current_review"`
	Previews           []ImagePreview        `json:"previews"`
	AllItems           []ImageRepairItem     `json:"-"`
	SourceHistory      []SourceImageEvidence `json:"source_history"`
	SourceHistoryTotal int64                 `json:"source_history_total"`
	SourceHistoryReady bool                  `json:"source_history_ready"`
	Capabilities       map[string]bool       `json:"capabilities"`
	PreviousID         int64                 `json:"previous_id"`
	NextID             int64                 `json:"next_id"`
	QueueIDs           []int64               `json:"queue_ids"`

	Campaign     Campaign                  `json:"campaign"`
	Query        ImageRepairQuery          `json:"query"`
	Items        []ImageRepairItem         `json:"items"`
	Current      *ImageRepairItem          `json:"current,omitempty"`
	Total        int64                     `json:"total"`
	Missing      int64                     `json:"missing"`
	Incomplete   int64                     `json:"incomplete"`
	Options      map[string][]FlightOption `json:"options"`
	Versions     []ImageVersion            `json:"versions"`
	History      []ImageRepairEvent        `json:"history"`
	HistoryTotal int64                     `json:"history_total"`
	HistoryPage  int                       `json:"history_page"`
	RequestKey   string                    `json:"request_key"`
}
type ImageRepairEvent struct {
	ID        int64           `json:"id"`
	Action    string          `json:"action"`
	Actor     string          `json:"actor"`
	CreatedAt time.Time       `json:"created_at"`
	Before    json.RawMessage `json:"before"`
	After     json.RawMessage `json:"after"`
	Metadata  json.RawMessage `json:"metadata"`
}
type ImageVersion struct {
	ID         int64           `json:"id"`
	DocumentID *int64          `json:"document_id"`
	Kind       string          `json:"kind"`
	CreatedAt  time.Time       `json:"created_at"`
	Asset      FlightAsset     `json:"asset"`
	SourceType string          `json:"source_type"`
	SourceKey  string          `json:"-"`
	Recipe     json.RawMessage `json:"recipe"`
	Review     json.RawMessage `json:"review"`
	Detections json.RawMessage `json:"detections"`
}
type ImageReview struct {
	Rating    int      `json:"rating"`
	Usable    bool     `json:"usable"`
	NeedsEdit bool     `json:"needs_edit"`
	Vehicles  string   `json:"vehicles"`
	Flags     []string `json:"flags"`
}
type ImageRepairCommand struct {
	InputOriginal     *FlightAsset      `json:"-"`
	SourceStale       bool              `json:"-"`
	PreviewID         int64             `json:"preview_id"`
	Action            string            `json:"action"`
	RequestKey        string            `json:"request_key"`
	Revision          int64             `json:"revision"`
	VersionID         int64             `json:"version_id"`
	Source            string            `json:"source"`
	SourceFingerprint string            `json:"source_fingerprint"`
	Reason            string            `json:"reason"`
	Fields            map[string]string `json:"fields"`
	Recipe            json.RawMessage   `json:"recipe"`
	Detections        json.RawMessage   `json:"detections"`
	Suggestions       json.RawMessage   `json:"suggestions"`
	Review            ImageReview       `json:"review"`
	Asset             FlightAsset       `json:"-"`
	Original          *FlightAsset      `json:"-"`
	SourceKey         string            `json:"-"`
}
type ImageRepairResult struct {
	ID        int64 `json:"id"`
	Revision  int64 `json:"revision"`
	VersionID int64 `json:"version_id"`
	Replayed  bool  `json:"replayed"`
}

type ImagePreview struct {
	ID          int64           `json:"id"`
	CampaignID  int64           `json:"campaign_id"`
	UnitID      int64           `json:"unit_id"`
	ActorID     int64           `json:"-"`
	AuthVersion int64           `json:"-"`
	Revision    int64           `json:"revision"`
	Action      string          `json:"action"`
	RequestKey  string          `json:"request_key"`
	Fingerprint string          `json:"-"`
	Options     json.RawMessage `json:"options"`
	InputKey    string          `json:"-"`
	InputDigest string          `json:"input_digest"`
	State       string          `json:"state"`
	Result      json.RawMessage `json:"result"`
	OutputKey   string          `json:"-"`
	Error       string          `json:"error"`
	Attempts    int             `json:"-"`
	CreatedAt   time.Time       `json:"created_at"`
}
type ImageProcessResult struct {
	Image    []byte
	Metadata json.RawMessage
}

type SourceImageEvidence struct {
	ID    int64           `json:"id"`
	Table string          `json:"table"`
	Data  json.RawMessage `json:"data"`
}
