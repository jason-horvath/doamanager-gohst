package models

import (
	"encoding/json"
	"time"
)

type GeographyVersion struct {
	Label      string         `json:"label"`
	Vintage    string         `json:"vintage"`
	Provenance string         `json:"provenance"`
	ID         int64          `json:"id"`
	Key        string         `json:"key"`
	Status     string         `json:"status"`
	Counts     map[string]int `json:"counts"`
	Issues     int            `json:"issues"`
}
type GeographyStatus struct {
	SnapshotID int64              `json:"snapshot_id"`
	CapturedAt time.Time          `json:"captured_at"`
	DatasetID  int64              `json:"dataset_id"`
	Versions   []GeographyVersion `json:"versions"`
}
type GeographyBounds struct{ West, South, East, North float64 }
type GeographyQuery struct {
	SnapshotID, DatasetID int64
	Mode, Kind            string
	Codes                 []string
	Bounds                *GeographyBounds
	BorderMiles           float64
	Offset                int
	Latitude, Longitude   *float64
}
type GeographyFeature struct {
	Type       string              `json:"type"`
	Geometry   json.RawMessage     `json:"geometry"`
	Properties GeographyProperties `json:"properties"`
}
type GeographyProperties struct {
	Kind          string   `json:"kind"`
	Code          string   `json:"code"`
	Name          string   `json:"name"`
	MarketKey     string   `json:"market_key,omitempty"`
	TargetCodes   []string `json:"target_zip_codes,omitempty"`
	DistanceMiles *float64 `json:"distance_miles,omitempty"`
}
type GeographyIssue struct {
	Kind    string `json:"kind"`
	Code    string `json:"code"`
	Message string `json:"message"`
}
type GeographyMembership struct {
	MarketCode string `json:"market_code"`
	AreaKind   string `json:"area_kind"`
	AreaCode   string `json:"area_code"`
}
type GeographyFact struct {
	Table string          `json:"table"`
	ZIP   string          `json:"zip"`
	Data  json.RawMessage `json:"data"`
}
type GeographyClassification struct {
	Class         string   `json:"class"`
	InsideCodes   []string `json:"inside_codes"`
	DistanceMiles float64  `json:"distance_miles"`
}
type GeographyResult struct {
	Type           string                   `json:"type"`
	SnapshotID     int64                    `json:"snapshot_id"`
	DatasetID      int64                    `json:"dataset_id"`
	Mode           string                   `json:"mode"`
	Areas          []GeographyProperties    `json:"areas"`
	Features       []GeographyFeature       `json:"features"`
	Matched        int                      `json:"matched"`
	Shown          int                      `json:"shown"`
	Limited        bool                     `json:"limited"`
	NextOffset     *int                     `json:"next_offset,omitempty"`
	Missing        []string                 `json:"missing"`
	Issues         []GeographyIssue         `json:"issues"`
	Memberships    []GeographyMembership    `json:"memberships"`
	Facts          []GeographyFact          `json:"facts"`
	Classification *GeographyClassification `json:"classification,omitempty"`
}

// Batch classification returns distance only for matches within the requested
// border. Outside points remain explicit and do not imply a zero distance.
type GeographyPoint struct {
	ID        int64   `json:"id"`
	Latitude  float64 `json:"latitude"`
	Longitude float64 `json:"longitude"`
}
type GeographyBatch struct {
	SnapshotID  int64            `json:"snapshot_id"`
	DatasetID   int64            `json:"dataset_id"`
	Codes       []string         `json:"codes"`
	BorderMiles float64          `json:"border_miles"`
	Points      []GeographyPoint `json:"points"`
}
type GeographyPointMatch struct {
	ID            int64    `json:"id"`
	Class         string   `json:"class"`
	InsideCodes   []string `json:"inside_codes"`
	BorderCodes   []string `json:"border_codes"`
	DistanceMiles *float64 `json:"distance_miles"`
}
type GeographyBatchResult struct {
	SnapshotID int64                 `json:"snapshot_id"`
	DatasetID  int64                 `json:"dataset_id"`
	Missing    []string              `json:"missing"`
	Points     []GeographyPointMatch `json:"points"`
}
