package finance

import (
	"encoding/json"
	"gohst/app/models"
	"time"
)

const Version = 1
const MaxFacts = 20000
const MaxStatementRows = 5000
const MaxStatementBytes = 4 << 20

type Observation struct {
	IssuanceDocumentID int64           `json:"issuance_document_id"`
	ID                 int64           `json:"id"`
	SnapshotID         int64           `json:"snapshot_id"`
	SourceID           int64           `json:"source_id"`
	StatementID        int64           `json:"statement_id"`
	ItemKey            string          `json:"item_key"`
	CampaignID         int64           `json:"campaign_id"`
	SourceCampaignID   int64           `json:"source_campaign_id"`
	Namespace          string          `json:"namespace"`
	Kind               string          `json:"kind"`
	ExternalID         string          `json:"external_id"`
	TargetKind         string          `json:"target_kind"`
	TargetID           string          `json:"target_id"`
	Status             string          `json:"status"`
	Number             string          `json:"number"`
	Currency           string          `json:"currency"`
	Amount             *string         `json:"amount"`
	Balance            *string         `json:"balance"`
	Requested          *string         `json:"requested_amount"`
	Date               string          `json:"transaction_date"`
	Due                string          `json:"due_date"`
	Observed           string          `json:"observed_on"`
	BatchKey           string          `json:"batch_key"`
	PartyRef           string          `json:"party_ref"`
	Problem            string          `json:"problem"`
	Details            json.RawMessage `json:"details"`
}
type StatementImpact struct {
	Documents   int              `json:"documents"`
	Reconciled  int              `json:"reconciled"`
	NeedsReview int              `json:"needs_review"`
	Unapplied   int              `json:"unapplied"`
	Totals      []CurrencyTotals `json:"totals"`
}
type Statement struct {
	SourceKind   string           `json:"source_kind"`
	ScopeHash    string           `json:"scope_hash"`
	CaptureScope json.RawMessage  `json:"capture_scope,omitempty"`
	Impact       *StatementImpact `json:"impact,omitempty"`
	Stale        bool             `json:"stale"`
	Baseline     string           `json:"-"`
	ID           int64            `json:"id"`
	CampaignID   int64            `json:"campaign_id"`
	Namespace    string           `json:"namespace"`
	FileDigest   string           `json:"file_digest"`
	DocumentID   int64            `json:"document_id"`
	FileID       int64            `json:"file_id"`
	Observed     string           `json:"observed_on"`
	Complete     bool             `json:"complete_history"`
	Rows         []Observation    `json:"rows,omitempty"`
	Fingerprint  string           `json:"fingerprint"`
	RequestKey   string           `json:"request_key,omitempty"`
	State        string           `json:"state"`
	Reason       string           `json:"reason"`
	Revision     int64            `json:"revision"`
	ActorID      int64            `json:"actor_id"`
	Actor        string           `json:"actor"`
	CreatedAt    time.Time        `json:"created_at"`
	UpdatedBy    string           `json:"updated_by"`
	UpdatedAt    *time.Time       `json:"updated_at"`
	Deleted      bool             `json:"is_deleted"`
}
type Review struct {
	CampaignID  int64     `json:"campaign_id"`
	Key         string    `json:"key"`
	Fingerprint string    `json:"fingerprint"`
	State       string    `json:"state"`
	Reason      string    `json:"reason"`
	Revision    int64     `json:"revision"`
	Actor       string    `json:"actor"`
	UpdatedAt   time.Time `json:"updated_at"`
	Stale       bool      `json:"stale"`
}
type Document struct {
	Key               string      `json:"key"`
	Namespace         string      `json:"namespace"`
	Kind              string      `json:"kind"`
	ExternalID        string      `json:"external_id"`
	Number            string      `json:"number"`
	Currency          string      `json:"currency"`
	CampaignID        int64       `json:"campaign_id"`
	Amount            *string     `json:"amount"`
	Reported          *string     `json:"reported_balance"`
	Paid              string      `json:"supplied_payments"`
	Credits           string      `json:"supplied_credits"`
	Calculated        *string     `json:"calculated_balance"`
	Difference        *string     `json:"difference"`
	Requested         *string     `json:"requested_amount"`
	RequestDifference *string     `json:"request_difference"`
	Date              string      `json:"date"`
	Due               string      `json:"due"`
	Observed          string      `json:"observed_on"`
	Coverage          string      `json:"complete_through"`
	Status            string      `json:"status"`
	PastDue           bool        `json:"past_due_at_observation"`
	ObservationCount  int         `json:"observation_count"`
	PaymentCount      int         `json:"payment_count"`
	Latest            Observation `json:"latest"`
	Fingerprint       string      `json:"fingerprint"`
	Warnings          []string    `json:"warnings"`
	Review            *Review     `json:"review,omitempty"`
}
type CurrencyTotals struct {
	Namespace       string `json:"namespace"`
	Kind            string `json:"kind"`
	Currency        string `json:"currency"`
	Documents       int    `json:"documents"`
	Amount          string `json:"document_total"`
	Unknown         int    `json:"unknown_amounts"`
	Reported        string `json:"reported_balance"`
	ReportedCount   int    `json:"reported_count"`
	Calculated      string `json:"calculated_balance"`
	CalculatedCount int    `json:"calculated_count"`
	Payments        string `json:"supplied_payments"`
	Credits         string `json:"supplied_credits"`
}
type Input struct {
	Campaign          models.Campaign  `json:"campaign"`
	SnapshotID        int64            `json:"snapshot_id"`
	CapturedAt        *time.Time       `json:"captured_at"`
	Counts            map[string]int64 `json:"source_counts"`
	Facts             []Observation    `json:"-"`
	Statements        []Statement      `json:"statements"`
	Reviews           []Review         `json:"-"`
	IdentityConflicts map[string]bool  `json:"-"`
	Unassigned        int              `json:"unassigned_source_observations"`
}
type Query struct {
	Search      string
	State       string
	Kind        string
	Currency    string
	Page        int
	Fingerprint string
	Key         string
}
type Report struct {
	Matching       []Document       `json:"-"`
	Campaign       models.Campaign  `json:"campaign"`
	SnapshotID     int64            `json:"snapshot_id"`
	CapturedAt     *time.Time       `json:"captured_at"`
	Counts         map[string]int64 `json:"source_counts"`
	Fingerprint    string           `json:"fingerprint"`
	Query          Query            `json:"query"`
	Items          []Document       `json:"items"`
	Totals         []CurrencyTotals `json:"totals"`
	Attempts       []Observation    `json:"attempts"`
	Unapplied      []Observation    `json:"unapplied"`
	Statements     []Statement      `json:"statements"`
	Total          int              `json:"total"`
	DocumentCount  int              `json:"document_count"`
	AttemptCount   int              `json:"attempt_count"`
	UnappliedCount int              `json:"unapplied_count"`
	Unassigned     int              `json:"unassigned_source_observations"`
	Warnings       []string         `json:"warnings"`
	Detail         *Document        `json:"detail,omitempty"`
	Evidence       []Observation    `json:"evidence,omitempty"`
}
type Command struct {
	Reviewed    bool   `json:"reviewed"`
	Action      string `json:"action"`
	StatementID int64  `json:"statement_id"`
	Revision    int64  `json:"revision"`
	Fingerprint string `json:"fingerprint"`
	Key         string `json:"key"`
	State       string `json:"state"`
	Reason      string `json:"reason"`
}
