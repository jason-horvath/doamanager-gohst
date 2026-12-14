package models

import (
	"encoding/json"
	"gohst/app/grid"
	"time"
)

type GridRun struct {
	ID                int64         `json:"id"`
	CampaignID        int64         `json:"campaign_id"`
	ActorID           int64         `json:"actor_id"`
	Revision          int64         `json:"revision"`
	SourceKind        string        `json:"source_kind"`
	VendorID          int64         `json:"vendor_id"`
	SourceName        string        `json:"source_name"`
	DestinationName   string        `json:"destination_name"`
	SourceKey         string        `json:"-"`
	DestinationKey    string        `json:"-"`
	SourceDigest      string        `json:"source_digest"`
	DestinationDigest string        `json:"destination_digest"`
	Source            grid.Book     `json:"source"`
	Destination       grid.Book     `json:"destination"`
	Settings          grid.Settings `json:"settings"`
	CreatedAt         time.Time     `json:"created_at"`
}
type GridTemplate struct {
	ID                     int64         `json:"id"`
	Name                   string        `json:"name"`
	VendorID               int64         `json:"vendor_id"`
	SourceFingerprint      string        `json:"source_fingerprint"`
	DestinationFingerprint string        `json:"destination_fingerprint"`
	Settings               grid.Settings `json:"settings"`
	Deleted                bool          `json:"deleted"`
	Revision               int64         `json:"revision"`
}
type GridJob struct {
	ID          int64         `json:"id"`
	RunID       int64         `json:"run_id"`
	ActorID     int64         `json:"-"`
	AuthVersion int64         `json:"-"`
	Revision    int64         `json:"revision"`
	Settings    grid.Settings `json:"settings"`
	State       string        `json:"state"`
	Processed   int64         `json:"processed"`
	Total       int64         `json:"total"`
	Format      string        `json:"format"`
	Asset       FlightAsset   `json:"asset"`
	Key         string        `json:"-"`
	Error       string        `json:"error"`
	Attempts    int           `json:"-"`
	CreatedAt   time.Time     `json:"created_at"`
}
type GridPage struct {
	LegacyDestinationsReady bool                 `json:"legacy_destinations_ready"`
	AdvisorReady            bool                 `json:"advisor_ready"`
	RunsTotal               int64                `json:"runs_total"`
	JobsTotal               int64                `json:"jobs_total"`
	LayoutHistoryTotal      int64                `json:"layout_history_total"`
	LegacyTemplates         []GridLegacyTemplate `json:"legacy_templates"`
	LegacyRuns              []GridLegacyRun      `json:"legacy_runs"`
	Layout                  []grid.LayoutField   `json:"layout"`
	LayoutCatalog           []grid.LayoutField   `json:"layout_catalog"`
	LayoutRevision          int64                `json:"layout_revision"`
	LayoutHistory           []GridEvent          `json:"layout_history"`
	Campaign                Campaign             `json:"campaign"`
	Run                     *GridRun             `json:"run,omitempty"`
	Runs                    []GridRun            `json:"runs"`
	Templates               []GridTemplate       `json:"templates"`
	Jobs                    []GridJob            `json:"jobs"`
	Job                     *GridJob             `json:"job,omitempty"`
	Vendors                 []FlightOption       `json:"vendors"`
	Before                  [][]string           `json:"before,omitempty"`
	After                   [][]string           `json:"after,omitempty"`
	Warnings                []string             `json:"warnings"`
	RequestKey              string               `json:"request_key"`
	History                 []GridEvent          `json:"history"`
	HistoryPage             int                  `json:"history_page"`
	HistoryTotal            int64                `json:"history_total"`
}
type GridEvent struct {
	Action    string          `json:"action"`
	Actor     string          `json:"actor"`
	CreatedAt time.Time       `json:"created_at"`
	Before    json.RawMessage `json:"before"`
	After     json.RawMessage `json:"after"`
}
type GridCommand struct {
	Action           string        `json:"action"`
	RequestKey       string        `json:"request_key"`
	Revision         int64         `json:"revision"`
	Settings         grid.Settings `json:"settings"`
	Name             string        `json:"name"`
	TemplateID       int64         `json:"template_id"`
	TemplateRevision int64         `json:"template_revision"`
}

type GridLegacyTemplate struct {
	OriginalAliases        []grid.Alias   `json:"original_aliases"`
	Notes                  string         `json:"notes"`
	Updated                string         `json:"updated_at"`
	SourceFormat           string         `json:"source_format"`
	DestinationFormat      string         `json:"destination_format"`
	ID                     int64          `json:"id"`
	Name                   string         `json:"name"`
	Vendor                 string         `json:"vendor"`
	CompanyID              int64          `json:"source_company_id"`
	SourceFingerprint      string         `json:"source_fingerprint"`
	DestinationFingerprint string         `json:"destination_fingerprint"`
	Mappings               []grid.Mapping `json:"mappings"`
	Aliases                []grid.Alias   `json:"aliases"`
}
type GridLegacyRun struct {
	ID              int64  `json:"id"`
	SourceName      string `json:"source_name"`
	DestinationName string `json:"destination_name"`
	State           string `json:"state"`
	OutputName      string `json:"output_name"`
	SourceRows      int64  `json:"source_rows"`
	OutputRows      int64  `json:"output_rows"`
	Created         string `json:"created_at"`
}
