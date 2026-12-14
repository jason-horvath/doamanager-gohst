package planner

import (
	"encoding/json"
	"gohst/app/models"
	"time"
)

// QuotePolicyVersion identifies the availability and reference-inventory gates
// captured in immutable inputs. Older inputs require a fresh capture.
const QuotePolicyVersion = 2

const FeatureSchema = "doa-php-board-ranker-v1+polygon-v1+audience-v1"

type Criteria struct {
	UnitsPerAnchor     int             `json:"units_per_anchor"`
	Tiers              []ProximityTier `json:"tiers"`
	MarketTargets      []MarketTarget  `json:"market_targets"`
	VendorCapPercent   string          `json:"vendor_cap_percent"`
	RankPriority       []string        `json:"rank_priority"`
	DemographicID      int64           `json:"demographic_id"`
	RatingsBy          int             `json:"ratings_by"`
	RatingsRange       int             `json:"ratings_range"`
	RequireDemographic bool            `json:"require_demographic"`
	MinimumImpressions float64         `json:"minimum_impressions"`
	MaximumCPM         string          `json:"maximum_cpm"`
	GeminiShortlist    int             `json:"gemini_shortlist"`
	Objective          string          `json:"objective"`
	Engine             string          `json:"engine"`
	Budget             string          `json:"budget"`
	Periods            string          `json:"periods"`
	Units              int             `json:"units"`
	MarketID           int64           `json:"market_id"`
	MinimumPerMarket   int             `json:"minimum_per_market"`
	MaximumPerVendor   int             `json:"maximum_per_vendor"`
	SpacingMiles       float64         `json:"spacing_miles"`
	RadiusMiles        float64         `json:"radius_miles"`
	AnchorMode         string          `json:"anchor_mode"`
	ZIPMode            string          `json:"zip_mode"`
	ZIPs               []string        `json:"zips"`
	Counties           []string        `json:"counties"`
	BorderMiles        float64         `json:"border_miles"`
	GeographySnapshot  int64           `json:"geography_snapshot"`
	GeographyDataset   int64           `json:"geography_dataset"`
	Strategy           string          `json:"strategy"`
}
type Request struct {
	RetryOf    int64    `json:"retry_of"`
	RequestKey string   `json:"request_key"`
	Criteria   Criteria `json:"criteria"`
}
type Entry struct {
	ID       int64           `json:"id"`
	UnitID   int64           `json:"unit_id"`
	Revision int64           `json:"revision"`
	Status   int             `json:"status"`
	Data     json.RawMessage `json:"data"`
}
type Anchor struct {
	ID        int64   `json:"id"`
	Name      string  `json:"name"`
	Kind      string  `json:"kind"`
	Latitude  float64 `json:"latitude"`
	Longitude float64 `json:"longitude"`
}
type Candidate struct {
	ZIPMatchVersion     int                 `json:"zip_match_version,omitempty"`
	MatchedZIPs         []string            `json:"matched_zips,omitempty"`
	VendorRequestState  string              `json:"vendor_request_state,omitempty"`
	QuoteHidden         bool                `json:"quote_hidden,omitempty"`
	QuoteGenerated      bool                `json:"quote_generated,omitempty"`
	ReferenceBrand      string              `json:"reference_brand,omitempty"`
	GeminiAllocatedTier string              `json:"gemini_allocated_tier,omitempty"`
	Reach               *float64            `json:"reach"`
	AudienceSource      string              `json:"audience_source"`
	AudienceFingerprint string              `json:"audience_fingerprint"`
	GeminiRank          *GeminiRank         `json:"gemini_rank,omitempty"`
	GeminiRecommended   bool                `json:"gemini_recommended"`
	AllocatedTier       string              `json:"allocated_tier,omitempty"`
	PriorityRank        int                 `json:"priority_rank"`
	Board               models.MediaBoard   `json:"board"`
	Quote               models.MediaQuote   `json:"quote"`
	Fingerprint         string              `json:"fingerprint"`
	Impressions         *float64            `json:"impressions"`
	Illuminated         bool                `json:"illuminated"`
	Direction           string              `json:"direction"`
	PreviousAgency      *int64              `json:"previous_agency"`
	PreviousClient      *int64              `json:"previous_client"`
	Current             bool                `json:"current"`
	Eligible            bool                `json:"eligible"`
	Reason              string              `json:"reason"`
	TotalCost           string              `json:"total_cost"`
	CPM                 *float64            `json:"cpm"`
	Distance            *float64            `json:"distance"`
	ZIPClass            string              `json:"zip_class"`
	BoundaryDistance    *float64            `json:"boundary_distance"`
	NearestAnchor       *int                `json:"nearest_anchor"`
	Features            map[string]*float64 `json:"features"`
	Ranked              *Ranked             `json:"ranked,omitempty"`
	Recommended         bool                `json:"recommended"`
}
type Snapshot struct {
	PurchaseHistoryVersion int             `json:"purchase_history_version,omitempty"`
	QuotePolicyVersion     int             `json:"quote_policy_version,omitempty"`
	BaselineVersion        int             `json:"baseline_version,omitempty"`
	BaselineBoards         []BaselineBoard `json:"baseline_boards,omitempty"`
	AudienceSnapshot       int64           `json:"audience_snapshot"`
	AudienceID             int64           `json:"audience_id"`
	AudienceRatingsBy      int             `json:"audience_ratings_by"`
	AudienceRatingsRange   int             `json:"audience_ratings_range"`
	ExclusionsID           int64           `json:"exclusions_id"`
	Campaign               models.Campaign `json:"campaign"`
	SourceID               int64           `json:"source_id"`
	LocationsID            int64           `json:"locations_id"`
	HistoryID              int64           `json:"history_id"`
	SourceCapturedAt       time.Time       `json:"source_captured_at"`
	Criteria               Criteria        `json:"criteria"`
	CampaignInput          json.RawMessage `json:"campaign_input"`
	Candidates             []Candidate     `json:"candidates"`
	Current                []Entry         `json:"current"`
	Anchors                []Anchor        `json:"anchors"`
	ExcludedAnchors        []Anchor        `json:"excluded_anchors"`
	ZIPCentroids           []Anchor        `json:"zip_centroids"`
	RequestedMarkets       []int64         `json:"requested_markets"`
	Warnings               []string        `json:"warnings"`
	Fingerprint            string          `json:"fingerprint"`
}
type RankCandidate struct {
	BillboardID    int64               `json:"billboardId"`
	AvailabilityID *int64              `json:"availabilityId"`
	Features       map[string]*float64 `json:"features"`
	Metadata       RankMetadata        `json:"metadata"`
}
type RankMetadata struct {
	Latitude           *float64 `json:"latitude"`
	Longitude          *float64 `json:"longitude"`
	NearestAnchorIndex *int     `json:"nearestAnchorIndex"`
	NearestAnchorLabel string   `json:"nearestAnchorLabel"`
}
type RankRequest struct {
	ProposalID int64           `json:"proposalId"`
	ModelKey   string          `json:"modelKey"`
	Candidates []RankCandidate `json:"candidates"`
}
type Contribution struct {
	Feature   string          `json:"feature"`
	Label     string          `json:"label"`
	Value     json.RawMessage `json:"value"`
	Effect    float64         `json:"effect"`
	Direction string          `json:"direction"`
}
type Ranked struct {
	BillboardID        int64          `json:"billboardId"`
	AvailabilityID     *int64         `json:"availabilityId"`
	Score              float64        `json:"score"`
	DisplayScore       float64        `json:"displayScore"`
	Rank               int            `json:"rank"`
	ModelUsed          string         `json:"modelUsed"`
	Explanation        []Contribution `json:"explanation"`
	ExplanationSummary string         `json:"explanationSummary"`
}
type RankResponse struct {
	ProposalID   int64    `json:"proposalId"`
	ModelKey     string   `json:"modelKey"`
	ModelVersion string   `json:"modelVersion"`
	Ranked       []Ranked `json:"ranked"`
	Selected     []Ranked `json:"selected"`
}
type Summary struct {
	Allocation           AllocationReport `json:"allocation"`
	Gemini               *GeminiResult    `json:"gemini,omitempty"`
	AudienceID           int64            `json:"audience_id"`
	Engine               string           `json:"engine"`
	ModelKey             string           `json:"model_key"`
	ModelVersion         string           `json:"model_version"`
	FeatureSchema        string           `json:"feature_schema"`
	ProviderMilliseconds int64            `json:"provider_milliseconds"`
	Recommended          []int64          `json:"recommended"`
	TotalCost            string           `json:"total_cost"`
	Impressions          float64          `json:"impressions"`
	Warnings             []string         `json:"warnings"`
	CandidateCount       int              `json:"candidate_count"`
	EligibleCount        int              `json:"eligible_count"`
	Unfilled             int              `json:"unfilled"`
}
type Run struct {
	RetryOf     int64           `json:"retry_of"`
	ID          int64           `json:"id"`
	CampaignID  int64           `json:"campaign_id"`
	ActorID     int64           `json:"actor_id"`
	AuthVersion int64           `json:"-"`
	Actor       string          `json:"actor"`
	RequestKey  string          `json:"-"`
	State       string          `json:"state"`
	Progress    int             `json:"progress"`
	Attempts    int             `json:"attempts"`
	Error       string          `json:"error"`
	CreatedAt   time.Time       `json:"created_at"`
	FinishedAt  *time.Time      `json:"finished_at"`
	Criteria    Criteria        `json:"criteria"`
	Fingerprint string          `json:"fingerprint"`
	Summary     Summary         `json:"summary"`
	Payload     json.RawMessage `json:"-"`
	LeaseToken  string          `json:"-"`
	Archived    bool            `json:"archived"`
}
type CardQuery struct {
	Map            *MapPreferences `json:"map,omitempty"`
	FocusID        int64           `json:"focus_id,omitempty"`
	IncludeIDs     bool            `json:"-"`
	Direction      string          `json:"direction"`
	ZIP            string          `json:"zip"`
	History        string          `json:"history"`
	Tier           string          `json:"tier"`
	ReviewRevision *int64          `json:"review_revision,omitempty"`
	Variant        string          `json:"variant"`
	Page           int             `json:"page"`
	State          string          `json:"state"`
	Sort           string          `json:"sort"`
	Query          string          `json:"q"`
	MarketID       int64           `json:"market_id"`
	VendorID       int64           `json:"vendor_id"`
}
type Cards struct {
	MatchingIDs     []int64               `json:"matching_ids,omitempty"`
	RunTotal        int                   `json:"run_total"`
	ReviewRevision  int64                 `json:"review_revision"`
	ZIPMatchUnknown int                   `json:"zip_match_unknown"`
	ZIPs            []models.FlightOption `json:"zips"`
	Tiers           []models.FlightOption `json:"tiers"`
	SortNote        string                `json:"sort_note"`
	Items           []Candidate           `json:"items"`
	Total           int                   `json:"total"`
	Page            int                   `json:"page"`
	Markets         []models.FlightOption `json:"markets"`
	Vendors         []models.FlightOption `json:"vendors"`
}
type Page struct {
	GeminiConfigured bool                   `json:"gemini_configured"`
	Demographics     []models.FlightOption  `json:"demographics"`
	Campaign         models.Campaign        `json:"campaign"`
	Defaults         Criteria               `json:"defaults"`
	Runs             []Run                  `json:"runs"`
	Total            int                    `json:"total"`
	Page             int                    `json:"page"`
	SignalConfigured bool                   `json:"signal_configured"`
	SignalHealthy    bool                   `json:"signal_healthy"`
	Markets          []models.FlightOption  `json:"markets"`
	Geography        models.GeographyStatus `json:"geography"`
	RequestKey       string                 `json:"request_key"`
}
type Command struct {
	RequestKey  string  `json:"request_key"`
	Action      string  `json:"action"`
	Fingerprint string  `json:"fingerprint"`
	BoardIDs    []int64 `json:"board_ids"`
	Reason      string  `json:"reason"`
}
type Receipt struct {
	Changed  int     `json:"changed"`
	Added    int     `json:"added"`
	Restored int     `json:"restored"`
	Removed  int     `json:"removed"`
	EntryIDs []int64 `json:"entry_ids"`
	Replayed bool    `json:"replayed"`
}

type BaselineEntry struct {
	EntryID  int64  `json:"entry_id"`
	BoardID  int64  `json:"board_id"`
	Number   string `json:"number"`
	Name     string `json:"name"`
	Status   int    `json:"status"`
	Eligible bool   `json:"eligible"`
	Reason   string `json:"reason"`
}
