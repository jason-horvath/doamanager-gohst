package issuance

import (
	"encoding/json"
	"gohst/app/billing"
	"gohst/app/billingprep"
	"time"
)

const Version = "issuance-v1"
const MaxDocuments = 100
const MaxLines = 500

type Connection struct {
	Realm       string `json:"realm_id"`
	Environment string `json:"environment"`
	Company     string `json:"company"`
	Signature   string `json:"-"`
	Ready       bool   `json:"ready"`
}

func (c Connection) Namespace() string { return "qbo:" + c.Environment + ":" + c.Realm }

type Mapping struct {
	CustomerCompanyID int64            `json:"customer_company_id"`
	AdvertiserField   string           `json:"advertiser_field"`
	AdvertiserValue   string           `json:"advertiser_value"`
	FlightField       string           `json:"flight_field"`
	BillInvoicesField string           `json:"bill_invoices_field"`
	Revision          int64            `json:"revision"`
	Namespace         string           `json:"namespace"`
	Customer          string           `json:"customer"`
	Vendors           map[int64]string `json:"vendors"`
	StaticItem        string           `json:"static_item"`
	DigitalItem       string           `json:"digital_item"`
	GenericItem       string           `json:"generic_item"`
	InstallItem       string           `json:"install_item"`
	ProductionItem    string           `json:"production_item"`
	MediaAccount      string           `json:"media_account"`
	ProductionAccount string           `json:"production_account"`
	Term              string           `json:"term"`
	Email             string           `json:"email"`
	ACH               bool             `json:"ach"`
	InvoicePrefix     string           `json:"invoice_prefix"`
	BillPrefix        string           `json:"bill_prefix"`
	InvoiceStart      int64            `json:"invoice_start"`
	BillStart         int64            `json:"bill_start"`
}
type Party struct {
	Customer        bool   `json:"customer"`
	Vendor          bool   `json:"vendor"`
	ID              int64  `json:"id"`
	Name            string `json:"name"`
	LegacyReference string `json:"legacy_reference"`
}
type Input struct {
	Preparation   billingprep.Input   `json:"preparation"`
	Connection    Connection          `json:"connection"`
	Mapping       Mapping             `json:"mapping"`
	Parties       []Party             `json:"parties"`
	Claims        map[string]int64    `json:"claims"`
	PriorInvoices map[string][]string `json:"prior_invoices"`
	LegacyBlocked bool                `json:"legacy_blocked"`
}
type Line struct {
	PriceInputs billing.Line       `json:"price_inputs"`
	Periods     string             `json:"periods"`
	Key         string             `json:"key"`
	Event       string             `json:"event"`
	RecordKind  string             `json:"record_kind"`
	RecordID    int64              `json:"record_id"`
	Ordinal     int                `json:"ordinal"`
	Date        string             `json:"date"`
	End         string             `json:"end"`
	ChargeType  string             `json:"charge_type"`
	Unit        string             `json:"unit"`
	BoardID     int64              `json:"board_id"`
	VendorID    int64              `json:"vendor_id"`
	Vendor      string             `json:"vendor"`
	Description string             `json:"description"`
	Amount      string             `json:"amount"`
	Reference   string             `json:"reference"`
	Memo        string             `json:"memo"`
	Codes       []billingprep.Cell `json:"codes"`
}
type Group struct {
	Advertiser     string   `json:"advertiser"`
	FlightRange    string   `json:"flight_range"`
	LineCount      int      `json:"line_count"`
	Key            string   `json:"key"`
	Kind           string   `json:"kind"`
	Date           string   `json:"date"`
	Party          string   `json:"party"`
	PartyName      string   `json:"party_name"`
	Memo           string   `json:"memo"`
	Total          string   `json:"total"`
	Lines          []Line   `json:"lines"`
	Issues         []string `json:"issues"`
	Claims         []string `json:"claims"`
	Events         []string `json:"events"`
	InvoiceNumbers []string `json:"invoice_numbers"`
}
type Query struct {
	Search string `json:"q"`
	From   string `json:"from"`
	Until  string `json:"until"`
	Kind   string `json:"kind"`
	Page   int    `json:"page"`
}
type Preview struct {
	CampaignID     int64      `json:"campaign_id"`
	Campaign       string     `json:"campaign"`
	Connection     Connection `json:"connection"`
	Mapping        Mapping    `json:"mapping"`
	Parties        []Party    `json:"parties"`
	Fingerprint    string     `json:"fingerprint"`
	InputHash      string     `json:"input_hash"`
	Query          Query      `json:"query"`
	Groups         []Group    `json:"groups"`
	All            []Group    `json:"-"`
	Total          int        `json:"total"`
	GroupCount     int        `json:"group_count"`
	AlreadyClaimed int        `json:"already_claimed"`
	ZeroLines      int        `json:"zero_lines"`
	Issues         []string   `json:"issues"`
	Batches        []Batch    `json:"batches"`
}
type Document struct {
	BatchRevision       int64           `json:"batch_revision"`
	ID                  int64           `json:"id"`
	BatchID             int64           `json:"batch_id"`
	CampaignID          int64           `json:"campaign_id"`
	Kind                string          `json:"kind"`
	Number              string          `json:"number"`
	Group               Group           `json:"group"`
	Payload             json.RawMessage `json:"payload"`
	Digest              string          `json:"digest"`
	RequestID           string          `json:"request_id"`
	State               string          `json:"state"`
	ProviderID          string          `json:"provider_id"`
	Error               string          `json:"error"`
	Revision            int64           `json:"revision"`
	ActorID             int64           `json:"actor_id"`
	AuthVersion         int64           `json:"-"`
	FirstIntent         *time.Time      `json:"first_intent_at"`
	Lease               string          `json:"-"`
	ReplayCount         int             `json:"replay_count"`
	DependencyCount     int             `json:"dependency_count"`
	DependenciesWaiting int             `json:"dependencies_waiting"`
	BatchState          string          `json:"batch_state"`
	Connection          Connection      `json:"connection"`
	Attempts            []Attempt       `json:"attempts,omitempty"`
}
type Batch struct {
	ID             int64      `json:"id"`
	CampaignID     int64      `json:"campaign_id"`
	RequestKey     string     `json:"-"`
	InputHash      string     `json:"input_hash"`
	SelectionHash  string     `json:"selection_hash"`
	Connection     Connection `json:"connection"`
	Mapping        Mapping    `json:"mapping"`
	State          string     `json:"state"`
	Revision       int64      `json:"revision"`
	Reason         string     `json:"reason"`
	CreatedAt      time.Time  `json:"created_at"`
	Actor          string     `json:"actor"`
	Documents      []Document `json:"documents,omitempty"`
	TotalDocuments int        `json:"total_documents"`
	Accepted       int        `json:"accepted"`
	Uncertain      int        `json:"uncertain"`
	Check          *Check     `json:"check,omitempty"`
	CurrentChanged bool       `json:"current_changed"`
}
type Attempt struct {
	ID         int64     `json:"id"`
	Action     string    `json:"action"`
	Outcome    string    `json:"outcome"`
	Message    string    `json:"message"`
	HTTPStatus int       `json:"http_status"`
	BodyBytes  int       `json:"body_bytes"`
	CreatedAt  time.Time `json:"created_at"`
	Actor      string    `json:"actor"`
}
type Check struct {
	ID        int64           `json:"id"`
	Passed    bool            `json:"passed"`
	Digest    string          `json:"digest"`
	CreatedAt time.Time       `json:"created_at"`
	Issues    []string        `json:"issues"`
	Evidence  json.RawMessage `json:"evidence,omitempty"`
}
type Command struct {
	DocumentRevision int64    `json:"document_revision"`
	Action           string   `json:"action"`
	Fingerprint      string   `json:"fingerprint"`
	RequestKey       string   `json:"request_key"`
	Selection        []string `json:"selection"`
	AllMatching      bool     `json:"all_matching"`
	Query            Query    `json:"query"`
	Mapping          *Mapping `json:"mapping,omitempty"`
	Revision         int64    `json:"revision"`
	Reason           string   `json:"reason"`
	Reviewed         bool     `json:"reviewed"`
	DocumentID       int64    `json:"document_id"`
	ProviderID       string   `json:"provider_id"`
}
type Result struct {
	State       string
	ProviderID  string
	HTTPStatus  int
	Message     string
	Body        json.RawMessage
	Entity      json.RawMessage
	Balance     *string
	LookupEmpty bool
}
