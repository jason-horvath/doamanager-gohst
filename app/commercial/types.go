// Package commercial defines proposal editing, review, lifecycle and copy contracts.
// Source-name translation is confined to the declarative field catalog; callers
// never post arbitrary legacy columns or mutate issued accounting records.
package commercial

import (
	"encoding/json"
	"gohst/app/models"
	"time"
)

type Field struct {
	Key, Label, Kind, Group, Lookup, Help string
	Max                                   int
	Brief                                 bool
}
type Option struct {
	ID      int64  `json:"id"`
	Label   string `json:"label"`
	Active  bool   `json:"active"`
	OwnerID int64  `json:"owner_id"`
}
type Audience struct {
	ID      int64    `json:"id"`
	Metrics []string `json:"metrics"`
	Sex     int      `json:"sex"`
}
type NewProduct struct {
	Name string `json:"name"`
	Code string `json:"code"`
}
type NewBuyer struct {
	CompanyID int64  `json:"company_id"`
	First     string `json:"first_name"`
	Last      string `json:"last_name"`
	Email     string `json:"email"`
	Phone     string `json:"phone"`
}
type CopyGroups struct {
	SkipOrphanDetails bool `json:"skip_orphan_details"`
	Media             bool `json:"media"`
	Prices            bool `json:"prices"`
	Removed           bool `json:"removed"`
	Formats           bool `json:"formats"`
	Markets           bool `json:"markets"`
	Locations         bool `json:"locations"`
	Exclusions        bool `json:"exclusions"`
	Contacts          bool `json:"contacts"`
	Audiences         bool `json:"audiences"`
	Layout            bool `json:"layout"`
}

func DefaultCopy() *CopyGroups {
	return &CopyGroups{Media: true, Prices: true, Removed: true, Formats: true, Markets: true, Locations: true, Exclusions: true, Contacts: true, Audiences: true, Layout: true}
}

type Command struct {
	Action            string            `json:"action"` // edit, stage, duplicate, version, archive, restore
	Preview           bool              `json:"preview"`
	Revision          int64             `json:"revision"`
	Proof             string            `json:"proof"`
	PreviewToken      string            `json:"preview_token"`
	RequestKey        string            `json:"request_key"`
	Reason            string            `json:"reason"`
	Fields            map[string]string `json:"fields"`
	Markets           *[]int64          `json:"markets,omitempty"`
	Audiences         *[]Audience       `json:"audiences,omitempty"`
	NewProduct        *NewProduct       `json:"new_product,omitempty"`
	NewBuyer          *NewBuyer         `json:"new_buyer,omitempty"`
	Copy              *CopyGroups       `json:"copy"`
	PeriodPolicy      string            `json:"period_policy"` // recalculate or preserve
	DetachClientLists bool              `json:"detach_client_lists"`
	AcknowledgeIssued bool              `json:"acknowledge_issued"`
}
type Change struct {
	Key    string `json:"key"`
	Label  string `json:"label"`
	Before string `json:"before"`
	After  string `json:"after"`
}
type Counts struct {
	Media      int64 `json:"media"`
	Removed    int64 `json:"removed"`
	Details    int64 `json:"details"`
	Formats    int64 `json:"formats"`
	Markets    int64 `json:"markets"`
	Locations  int64 `json:"locations"`
	Exclusions int64 `json:"exclusions"`
	Contacts   int64 `json:"contacts"`
	Audiences  int64 `json:"audiences"`
	Layout     int64 `json:"layout"`
}
type Impact struct {
	Changes             []Change `json:"changes"`
	Counts              Counts   `json:"counts"`
	Warnings            []string `json:"warnings"`
	RecalculatedFlights int64    `json:"recalculated_flights"`
	DetachedLists       int64    `json:"detached_lists"`
	IssuedContracts     int64    `json:"issued_contracts"`
	AccountingDocuments int64    `json:"accounting_documents"`
	PublishedRequests   int64    `json:"published_requests"`
	InvalidDetails      int64    `json:"invalid_details"`
	Fingerprint         string   `json:"-"`
}
type Version struct {
	ID      int64             `json:"id"`
	Number  int               `json:"number"`
	ActorID int64             `json:"actor_id"`
	Actor   string            `json:"actor"`
	At      time.Time         `json:"at"`
	Reason  string            `json:"reason"`
	Digest  string            `json:"digest"`
	Summary Counts            `json:"summary"`
	Fields  map[string]string `json:"fields"`
	Payload json.RawMessage   `json:"payload,omitempty"`
}
type Workspace struct {
	Campaign         models.Campaign     `json:"campaign"`
	Revision         int64               `json:"revision"`
	Proof            string              `json:"proof"`
	Fields           map[string]string   `json:"fields"`
	Labels           map[string]string   `json:"labels"`
	Options          map[string][]Option `json:"options"`
	Markets          []int64             `json:"markets"`
	Audiences        []Audience          `json:"audiences"`
	Versions         []Version           `json:"versions"`
	VersionTotal     int64               `json:"version_total"`
	Impact           Impact              `json:"impact"`
	PreviewToken     string              `json:"preview_token,omitempty"`
	CatalogAvailable bool                `json:"catalog_available"`
}
type Result struct {
	CampaignID int64  `json:"campaign_id"`
	Version    int    `json:"version"`
	Revision   int64  `json:"revision"`
	Changed    bool   `json:"changed"`
	Message    string `json:"message"`
}
type Response struct {
	Workspace *Workspace `json:"workspace,omitempty"`
	Result    *Result    `json:"result,omitempty"`
}
