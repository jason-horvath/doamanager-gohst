package locations

import (
	"encoding/json"
	"gohst/app/grid"
	"gohst/app/models"
	"time"
)

const MaxUploadBytes = 10 << 20
const MaxRows = 25000
const PageSize = 50

type List struct {
	Associations   map[string]string `json:"associations"`
	ID             int64             `json:"id"`
	Title          string            `json:"title"`
	Description    string            `json:"description"`
	Scope          string            `json:"scope"`
	ClientID       *int64            `json:"client_id"`
	Category       string            `json:"category"`
	Origin         string            `json:"origin"`
	Automation     bool              `json:"automation"`
	Deleted        bool              `json:"is_deleted"`
	Revision       int64             `json:"revision"`
	PointsVersion  int64             `json:"points_version"`
	CreatedAt      *time.Time        `json:"created_at"`
	CreatedBy      *int64            `json:"created_by"`
	UpdatedAt      *time.Time        `json:"updated_at"`
	UpdatedBy      *int64            `json:"updated_by"`
	SourceSnapshot *int64            `json:"source_snapshot"`
	Source         json.RawMessage   `json:"-"`
	Proof          string            `json:"proof"`
	Points         int               `json:"points"`
	Missing        int               `json:"missing"`
	Archived       int               `json:"archived"`
	Uses           int               `json:"uses"`
	Target         bool              `json:"target"`
	Exclude        bool              `json:"exclude"`
	Linked         bool              `json:"linked"`
	Occurrences    int               `json:"occurrences"`
	Available      bool              `json:"available"`
}
type Point struct {
	GeocodeID        *int64          `json:"geocode_id"`
	ID               int64           `json:"id"`
	ListID           int64           `json:"list_id"`
	Name             string          `json:"name"`
	Number           string          `json:"number"`
	Address          string          `json:"address"`
	City             string          `json:"city"`
	State            string          `json:"state"`
	StateID          *int64          `json:"state_id"`
	Postal           string          `json:"postal"`
	Country          string          `json:"country"`
	Kind             int             `json:"kind"`
	MarketID         int64           `json:"market_id"`
	Latitude         *float64        `json:"latitude"`
	Longitude        *float64        `json:"longitude"`
	Deleted          bool            `json:"is_deleted"`
	Revision         int64           `json:"revision"`
	CreatedAt        *time.Time      `json:"created_at"`
	CreatedBy        *int64          `json:"created_by"`
	UpdatedAt        *time.Time      `json:"updated_at"`
	UpdatedBy        *int64          `json:"updated_by"`
	SourceSnapshot   *int64          `json:"source_snapshot"`
	Source           json.RawMessage `json:"-"`
	Identity         string          `json:"identity"`
	CoordinateOrigin string          `json:"coordinate_origin"`
	Proof            string          `json:"proof"`
	Duplicates       int             `json:"duplicates"`
}
type Input struct {
	Name      string `json:"name"`
	Number    string `json:"number"`
	Address   string `json:"address"`
	City      string `json:"city"`
	State     string `json:"state"`
	Postal    string `json:"postal"`
	Country   string `json:"country"`
	Kind      int    `json:"kind"`
	MarketID  int64  `json:"market_id"`
	Latitude  string `json:"latitude"`
	Longitude string `json:"longitude"`
}
type Query struct {
	Page        int    `json:"page"`
	Search      string `json:"q"`
	State       string `json:"state"`
	Scope       string `json:"scope"`
	Category    string `json:"category"`
	Linked      bool   `json:"linked"`
	PointPage   int    `json:"point_page"`
	PointSearch string `json:"point_q"`
	PointState  string `json:"point_state"`
	ListID      int64  `json:"list_id"`
}
type Change struct {
	ActorID    int64     `json:"actor_id"`
	Actor      string    `json:"actor"`
	Action     string    `json:"action"`
	Reason     string    `json:"reason"`
	CreatedAt  time.Time `json:"created_at"`
	CampaignID *int64    `json:"campaign_id"`
}
type Workspace struct {
	Changes        []Change        `json:"changes"`
	Campaign       models.Campaign `json:"campaign"`
	Lists          []List          `json:"lists"`
	Total          int             `json:"total"`
	Linked         []List          `json:"linked"`
	Query          Query           `json:"query"`
	Selected       *List           `json:"selected,omitempty"`
	Points         []Point         `json:"points"`
	PointTotal     int             `json:"point_total"`
	Imports        []Import        `json:"imports"`
	SourceSnapshot int64           `json:"source_snapshot"`
	CapturedAt     *time.Time      `json:"captured_at"`
}
type Command struct {
	Context      json.RawMessage `json:"context,omitempty"`
	LinkProof    string          `json:"link_proof"`
	Action       string          `json:"action"`
	RequestKey   string          `json:"request_key"`
	Reason       string          `json:"reason"`
	ListID       int64           `json:"list_id"`
	PointID      int64           `json:"point_id"`
	Proof        string          `json:"proof"`
	PointProof   string          `json:"point_proof"`
	Title        string          `json:"title"`
	Description  string          `json:"description"`
	Scope        string          `json:"scope"`
	Category     string          `json:"category"`
	Role         string          `json:"role"`
	Link         bool            `json:"link"`
	ReplaceLink  bool            `json:"replace_link"`
	SharedAck    bool            `json:"shared_ack"`
	DuplicateAck bool            `json:"duplicate_ack"`
	Point        Input           `json:"point"`
	Selection    []SelectedPoint `json:"selection"`
	ImportID     int64           `json:"import_id"`
	Revision     int64           `json:"revision"`
	Worksheet    int             `json:"worksheet"`
	Mapping      map[string]int  `json:"mapping"`
	Mode         string          `json:"mode"`
	Reviewed     bool            `json:"reviewed"`
	SkipErrors   bool            `json:"skip_errors"`
	GeocodeID    int64           `json:"geocode_id"`
	Candidate    int             `json:"candidate"`
}
type SelectedPoint struct {
	ID    int64  `json:"id"`
	Proof string `json:"proof"`
}
type Result struct {
	GeocodingJobID int64  `json:"geocoding_job_id"`
	ListID         int64  `json:"list_id"`
	PointID        int64  `json:"point_id"`
	ImportID       int64  `json:"import_id"`
	Changed        int    `json:"changed"`
	Message        string `json:"message"`
}
type ImportRow struct {
	Line             int      `json:"line"`
	Input            Input    `json:"input"`
	Point            Point    `json:"point"`
	Action           string   `json:"action"`
	Issues           []string `json:"issues"`
	Duplicate        bool     `json:"duplicate"`
	ExistingID       int64    `json:"existing_id"`
	ExistingRevision int64    `json:"existing_revision"`
	ExistingProof    string   `json:"existing_proof"`
}
type Import struct {
	ID         int64              `json:"id"`
	CampaignID int64              `json:"campaign_id"`
	ListID     int64              `json:"list_id"`
	State      string             `json:"state"`
	RequestKey string             `json:"request_key"`
	Digest     string             `json:"digest"`
	File       models.FlightAsset `json:"-"`
	Name       string             `json:"name"`
	Book       grid.Book          `json:"-"`
	Sheets     []Sheet            `json:"sheets"`
	Worksheet  int                `json:"worksheet"`
	Mapping    map[string]int     `json:"mapping"`
	Mode       string             `json:"mode"`
	Basis      string             `json:"basis"`
	Revision   int64              `json:"revision"`
	Rows       []ImportRow        `json:"rows"`
	All        []ImportRow        `json:"-"`
	Total      int                `json:"total"`
	Add        int                `json:"add"`
	Update     int                `json:"update"`
	Skip       int                `json:"skip"`
	Invalid    int                `json:"invalid"`
	Duplicates int                `json:"duplicates"`
	CreatedAt  time.Time          `json:"created_at"`
	CreatedBy  int64              `json:"created_by"`
	List       List               `json:"list"`
}
type Sheet struct {
	Name    string   `json:"name"`
	Headers []string `json:"headers"`
	Rows    int      `json:"rows"`
}
type Candidate struct {
	Accuracy     float64 `json:"accuracy"`
	AccuracyType string  `json:"accuracy_type"`
	Source       string  `json:"source"`
	Country      string  `json:"country"`
	Name         string  `json:"name"`
	Latitude     float64 `json:"latitude"`
	Longitude    float64 `json:"longitude"`
	Partial      bool    `json:"partial"`
}
type Geocode struct {
	ID         int64           `json:"id"`
	PointID    int64           `json:"point_id"`
	Basis      string          `json:"basis"`
	Candidates []Candidate     `json:"candidates"`
	Provider   string          `json:"provider"`
	Payload    json.RawMessage `json:"-"`
	Message    string          `json:"message"`
}
