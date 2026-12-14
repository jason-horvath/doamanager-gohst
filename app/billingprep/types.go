package billingprep

import (
	"encoding/json"
	"gohst/app/models"
)

const Version = "billing-preparation-v1"
const MaxRows = 20000
const MaxCells = 100000

type Profile struct {
	Mode           string  `json:"mode"`
	Template       string  `json:"template"`
	Columns        []int64 `json:"columns"`
	ParentID       int64   `json:"parent_id"`
	UnitPreference string  `json:"unit_preference"`
	Revision       int64   `json:"revision"`
}
type Agency struct {
	ID                int64           `json:"id"`
	Name              string          `json:"name"`
	Template          string          `json:"template"`
	Columns           json.RawMessage `json:"columns"`
	BillingPreference string          `json:"billing_preference"`
	Blocked           bool            `json:"blocked"`
}
type CodeType struct {
	ID     int64  `json:"id"`
	Label  string `json:"label"`
	Active bool   `json:"active"`
}
type SourceCode struct {
	ID         int64  `json:"id"`
	Assignment string `json:"assignment"`
	Date       string `json:"date"`
	Kind       string `json:"kind"`
	Type       int64  `json:"type"`
	Value      string `json:"value"`
	Active     bool   `json:"active"`
}
type NativeCell struct {
	RowKey   string `json:"row_key"`
	Type     int64  `json:"type"`
	Value    string `json:"value"`
	Source   bool   `json:"use_source"`
	Deleted  bool   `json:"is_deleted"`
	Revision int64  `json:"revision"`
}
type Input struct {
	Billing           models.BillingInput `json:"billing"`
	SnapshotID        int64               `json:"financial_snapshot"`
	Profile           Profile             `json:"profile"`
	Agency            Agency              `json:"agency"`
	Parents           []Agency            `json:"parents"`
	Catalog           []CodeType          `json:"catalog"`
	Codes             []SourceCode        `json:"codes"`
	Cells             []NativeCell        `json:"cells"`
	LegacyAssignments map[int64]string    `json:"legacy_assignments"`
	SourcePreference  string              `json:"source_preference"`
}
type Query struct {
	Search string `json:"q"`
	From   string `json:"from"`
	Until  string `json:"until"`
	Kind   string `json:"kind"`
	State  string `json:"state"`
	Sort   string `json:"sort"`
	Page   int    `json:"page"`
}
type Cell struct {
	CanRestore bool    `json:"can_restore"`
	Type       int64   `json:"type"`
	Value      string  `json:"value"`
	Origin     string  `json:"origin"`
	Conflict   bool    `json:"conflict"`
	SourceIDs  []int64 `json:"source_ids"`
	Retained   int     `json:"retained"`
	Revision   int64   `json:"revision"`
}
type Row struct {
	Key              string   `json:"key"`
	Kind             string   `json:"kind"`
	AssignmentID     int64    `json:"assignment_id"`
	RecordKind       string   `json:"record_kind"`
	LegacyAssignment string   `json:"legacy_assignment"`
	BoardID          int64    `json:"board_id"`
	Date             string   `json:"date"`
	End              string   `json:"end"`
	Unit             string   `json:"unit"`
	Identifier       string   `json:"identifier"`
	Vendor           string   `json:"vendor"`
	Market           string   `json:"market"`
	Amount           *string  `json:"amount"`
	Memo             string   `json:"memo"`
	Missing          int      `json:"missing"`
	Issues           []string `json:"issues"`
	Cells            []Cell   `json:"cells"`
	Below            int      `json:"matching_rows_below"`
}
type Report struct {
	Campaign          models.Campaign `json:"campaign"`
	Query             Query           `json:"query"`
	Profile           Profile         `json:"profile"`
	Agency            Agency          `json:"agency"`
	Parents           []Agency        `json:"parents"`
	TemplateSource    string          `json:"template_source"`
	Catalog           []CodeType      `json:"catalog"`
	Columns           []CodeType      `json:"columns"`
	Fingerprint       string          `json:"fingerprint"`
	Rows              []Row           `json:"rows"`
	All               []Row           `json:"-"`
	Total             int             `json:"total"`
	RowCount          int             `json:"row_count"`
	Required          int             `json:"required_cells"`
	Missing           int             `json:"missing_cells"`
	Conflicts         int             `json:"conflicts"`
	Unready           int             `json:"rows_needing_review"`
	Ready             bool            `json:"ready"`
	Issues            []string        `json:"issues"`
	DateRange         string          `json:"date_range"`
	BillingPreference string          `json:"billing_preference"`
	SnapshotID        int64           `json:"financial_snapshot"`
}
type Edit struct {
	RowKey string `json:"row_key"`
	Type   int64  `json:"type"`
	Value  string `json:"value"`
	Action string `json:"action"`
}
type Command struct {
	Action      string   `json:"action"`
	Fingerprint string   `json:"fingerprint"`
	Reason      string   `json:"reason"`
	Profile     *Profile `json:"profile,omitempty"`
	Edits       []Edit   `json:"edits"`
	Query       Query    `json:"query"`
	Anchor      string   `json:"anchor"`
	Type        int64    `json:"type"`
	Value       string   `json:"value"`
	Overwrite   bool     `json:"overwrite"`
}
