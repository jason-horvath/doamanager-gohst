package locations

import (
	"fmt"
	"gohst/app/finance"
	"gohst/app/models"
	"math"
	"strings"
	"time"
	"unicode/utf8"
)

const MaxGeocodingPoints = 25000
const GeocodingBatchSize = 25
const GeocodingPolicy = "reviewed-forward-geocoding-v1"

type GeoAddress struct {
	Street  string `json:"street"`
	City    string `json:"city"`
	State   string `json:"state_province"`
	Postal  string `json:"postal_code"`
	Country string `json:"country"`
}

func (a GeoAddress) Key() string {
	return finance.Hash([]any{GeocodingPolicy, strings.ToLower(strings.Join(strings.Fields(a.Street), " ")), strings.ToLower(strings.Join(strings.Fields(a.City), " ")), strings.ToLower(strings.TrimSpace(a.State)), strings.ToUpper(strings.TrimSpace(a.Postal)), a.Country})
}
func (a GeoAddress) Label() string {
	return strings.Join([]string{a.Street, a.City, a.State, a.Postal, a.Country}, ", ")
}
func AddressFor(p Point, country string) (GeoAddress, string) {
	a := GeoAddress{Street: strings.TrimSpace(p.Address), City: strings.TrimSpace(p.City), State: strings.TrimSpace(p.State), Postal: strings.TrimSpace(p.Postal), Country: strings.ToUpper(strings.TrimSpace(p.Country))}
	if a.State == "0" {
		a.State = ""
	}
	if a.Country == "" {
		a.Country = country
	}
	switch a.Country {
	case "USA", "UNITED STATES":
		a.Country = "US"
	case "CAN", "CANADA":
		a.Country = "CA"
	}
	if a.Country != "US" && a.Country != "CA" {
		return a, "Provider coverage for this workflow is US and Canada"
	}
	if a.Street == "" || a.City == "" && a.Postal == "" {
		return a, "Supply a street address and a city or postal code"
	}
	return a, ""
}

type GeoConfig struct {
	Provider    string `json:"provider"`
	Version     string `json:"version"`
	Ready       bool   `json:"ready"`
	DailyLimit  int    `json:"daily_limit"`
	Fingerprint string `json:"-"`
	Key         string `json:"-"`
}
type GeoChoice struct {
	ItemID     int64  `json:"item_id"`
	Revision   int64  `json:"revision"`
	PointProof string `json:"point_proof"`
	GeocodeID  int64  `json:"geocode_id"`
	Candidate  *int   `json:"candidate"`
}
type GeoCommand struct {
	Action         string          `json:"action"`
	RequestKey     string          `json:"request_key"`
	Reason         string          `json:"reason"`
	ListID         int64           `json:"list_id"`
	Proof          string          `json:"proof"`
	JobID          int64           `json:"job_id"`
	Revision       int64           `json:"revision"`
	Mode           string          `json:"mode"`
	Country        string          `json:"country"`
	SharedAck      bool            `json:"shared_ack"`
	ReplaceAck     bool            `json:"replace_ack"`
	ApproximateAck bool            `json:"approximate_ack"`
	RetryAck       bool            `json:"retry_ack"`
	Selection      []SelectedPoint `json:"selection"`
	Choices        []GeoChoice     `json:"choices"`
}

func (c GeoCommand) Receipt() Command {
	return Command{Action: "geocoding." + c.Action, RequestKey: c.RequestKey, Reason: c.Reason, ListID: c.ListID, Proof: c.Proof, Context: JSON(c)}
}

type GeoItem struct {
	Attempts       int         `json:"attempts"`
	ID             int64       `json:"id"`
	PointID        int64       `json:"point_id"`
	Revision       int64       `json:"revision"`
	State          string      `json:"state"`
	Status         string      `json:"status"`
	Message        string      `json:"message"`
	Point          Point       `json:"point"`
	CurrentProof   string      `json:"current_proof"`
	Stale          bool        `json:"stale"`
	QueryKey       string      `json:"-"`
	GeocodeID      int64       `json:"geocode_id"`
	Candidates     []Candidate `json:"candidates"`
	Chosen         *int        `json:"chosen"`
	Input          GeoAddress  `json:"input"`
	OriginalProof  string      `json:"-"`
	SourceRevision int64       `json:"-"`
	SourceSnapshot int64       `json:"-"`
}
type GeoJob struct {
	ID                int64           `json:"id"`
	CampaignID        int64           `json:"campaign_id"`
	ListID            int64           `json:"list_id"`
	State             string          `json:"state"`
	Revision          int64           `json:"revision"`
	Provider          string          `json:"provider"`
	Version           string          `json:"version"`
	Mode              string          `json:"mode"`
	Country           string          `json:"country"`
	Message           string          `json:"message"`
	Total             int             `json:"total"`
	Eligible          int             `json:"eligible"`
	Skipped           int             `json:"skipped"`
	Queries           int             `json:"queries"`
	Processed         int             `json:"processed"`
	Matched           int             `json:"matched"`
	Uncertain         int             `json:"uncertain"`
	Failed            int             `json:"failed"`
	NoMatch           int             `json:"no_match"`
	Applied           int             `json:"applied"`
	CreatedAt         time.Time       `json:"created_at"`
	CreatedBy         int64           `json:"created_by"`
	Actor             string          `json:"actor"`
	UpdatedAt         *time.Time      `json:"updated_at"`
	Items             []GeoItem       `json:"items,omitempty"`
	ItemTotal         int             `json:"item_total"`
	Page              int             `json:"page"`
	Filter            string          `json:"filter"`
	List              List            `json:"list"`
	Campaign          models.Campaign `json:"campaign"`
	Config            GeoConfig       `json:"config"`
	UsedToday         int             `json:"used_today"`
	RunAs             int64           `json:"-"`
	AuthVersion       int64           `json:"-"`
	Token             string          `json:"-"`
	Basis             string          `json:"-"`
	Scope             string          `json:"-"`
	SourceSnapshot    int64           `json:"-"`
	ConfigFingerprint string          `json:"-"`
}
type GeoPage struct {
	SelectedMode bool      `json:"selected_mode"`
	Workspace    Workspace `json:"workspace"`
	Jobs         []GeoJob  `json:"jobs"`
	Config       GeoConfig `json:"config"`
	UsedToday    int       `json:"used_today"`
	PointID      int64     `json:"point_id"`
}
type GeoQuery struct {
	ID        int64      `json:"id"`
	Key       string     `json:"key"`
	Address   GeoAddress `json:"address"`
	AttemptID int64      `json:"attempt_id"`
}
type GeoWork struct {
	Job     GeoJob
	Queries []GeoQuery
}
type GeoAnswer struct {
	Key        string      `json:"key"`
	Status     string      `json:"status"`
	Message    string      `json:"message"`
	Candidates []Candidate `json:"candidates"`
	Digest     string      `json:"digest"`
	RetryAfter *time.Time  `json:"retry_after"`
}

func GeoScope(l List, snapshot int64) string {
	return finance.Hash([]any{GeocodingPolicy, snapshot, l.ID, l.Scope, l.ClientID, l.Deleted})
}
func GeoResultIssue(c Candidate, country string) string {
	if strings.TrimSpace(c.Name) == "" || strings.ContainsRune(c.AccuracyType, 0) || !utf8.ValidString(c.AccuracyType) || len(c.Country) > 2 || !utf8.ValidString(c.Name) || !utf8.ValidString(c.Source) || strings.ContainsRune(c.Name, 0) || strings.ContainsRune(c.Source, 0) || len(c.Name) > 1200 || len(c.Source) > 500 || len(c.AccuracyType) > 100 {
		return "Invalid provider display metadata"
	}
	p, issues := NormalizePoint(Input{Name: "Provider match", Latitude: fmt.Sprint(c.Latitude), Longitude: fmt.Sprint(c.Longitude)})
	_ = p
	if len(issues) > 0 {
		return "Invalid provider coordinates"
	}
	if c.Country != "" && c.Country != country {
		return "Provider result is in a different country"
	}
	if math.IsNaN(c.Accuracy) || math.IsInf(c.Accuracy, 0) || c.Accuracy < 0 || c.Accuracy > 1 {
		return "Invalid provider accuracy"
	}
	return ""
}

func CandidateNeedsReview(c Candidate) bool {
	return c.Accuracy < .9 || (c.AccuracyType != "rooftop" && c.AccuracyType != "point") || c.Country == ""
}

// SameCoordinateBasis ignores descriptive identifiers, retaining geocoding
// provenance when a name/number/type edit leaves its address and point intact.
func SameCoordinateBasis(a, b Point) bool {
	return finance.Hash([]any{a.Address, a.City, a.State, a.Postal, a.Country, a.Latitude, a.Longitude}) == finance.Hash([]any{b.Address, b.City, b.State, b.Postal, b.Country, b.Latitude, b.Longitude})
}
func MergeMappedPoint(old, in Point, mapping map[string]int) Point {
	has := func(key string) bool { _, ok := mapping[key]; return ok }
	if !has("name") {
		in.Name = old.Name
	}
	if !has("number") {
		in.Number = old.Number
	}
	if !has("address") {
		in.Address = old.Address
	}
	if !has("city") {
		in.City = old.City
	}
	if !has("state") {
		in.State = old.State
		in.StateID = old.StateID
	}
	if !has("postal") {
		in.Postal = old.Postal
	}
	if !has("country") {
		in.Country = old.Country
	}
	if !has("kind") {
		in.Kind = old.Kind
	}
	if !has("market_id") {
		in.MarketID = old.MarketID
	}
	if !has("latitude") && !has("longitude") {
		in.Latitude = old.Latitude
		in.Longitude = old.Longitude
	}
	in.CoordinateOrigin = "imported"
	in.GeocodeID = nil
	if SameCoordinateBasis(old, in) {
		in.CoordinateOrigin = old.CoordinateOrigin
		in.GeocodeID = old.GeocodeID
	}
	return in
}
