package models

import (
	"encoding/json"
	"fmt"
	"strconv"
	"time"
)

type ContractRecord struct {
	Kind                    string              `json:"kind"`
	ID                      int64               `json:"id"`
	LegacyID                *int64              `json:"legacy_id"`
	CampaignID              int64               `json:"campaign_id"`
	PartyID                 int64               `json:"party_id"`
	Revision                int64               `json:"revision"`
	Deleted                 bool                `json:"is_deleted"`
	Phase                   string              `json:"phase"`
	Values                  map[string]string   `json:"values"`
	OriginalSourceBytes     json.RawMessage     `json:"-"`
	OriginalSourceEncodings json.RawMessage     `json:"-"`
	BytesSnapshotID         *int64              `json:"-"`
	EncodingRecovered       bool                `json:"source_encoding_recovered,omitempty"`
	Data                    json.RawMessage     `json:"-"`
	Lines                   []map[string]string `json:"lines,omitempty"`
	Notes                   []map[string]string `json:"notes,omitempty"`
	Attachments             []ContractRecord    `json:"attachments,omitempty"`
	Warnings                []string            `json:"warnings,omitempty"`
}

func (r ContractRecord) Value(k string) string { return r.Values[k] }
func (r ContractRecord) Int(k string) int64    { n, _ := strconv.ParseInt(r.Value(k), 10, 64); return n }
func (r ContractRecord) Name() string {
	for _, k := range []string{"contractNumber", "label", "title", "docName", "description"} {
		if r.Value(k) != "" {
			return r.Value(k)
		}
	}
	return fmt.Sprintf("%s #%d", r.Kind, r.ID)
}
func (r ContractRecord) State() string {
	if r.Deleted {
		return "Deleted"
	}
	if r.Phase != "legacy" && r.Phase != "" {
		return r.Phase
	}
	if r.Value("status") == "3" {
		return "Legacy revised / cancelled"
	}
	if r.Value("isCancelation") == "1" {
		return "Cancellation"
	}
	if r.Value("vendorInitials") != "" && r.Value("miInitials") != "" {
		return "Signed by both parties"
	}
	if r.Value("vendorInitials") != "" {
		return "Vendor signed"
	}
	if r.Value("miInitials") != "" {
		return "Internally signed"
	}
	return "Legacy unsigned"
}

type CampaignContracts struct {
	UnitFormat string                    `json:"unit_format"`
	Options    map[string][]FlightOption `json:"options,omitempty"`
	Campaign   Campaign                  `json:"campaign"`
	Records    []ContractRecord          `json:"records"`
	Vendors    []FlightOption            `json:"vendors"`
	ImportedAt *time.Time                `json:"imported_at"`
	PartyID    int64                     `json:"party_id"`
	State      string                    `json:"state"`
	Query      string                    `json:"query"`
	Page       int                       `json:"page"`
	Total      int64                     `json:"total"`
	Detail     ContractRecord            `json:"detail"`
	Preview    ContractRecord            `json:"preview"`
	History    []ContractEvent           `json:"history"`
}
type ContractEvent struct {
	Revision int64           `json:"revision"`
	ID       int64           `json:"id"`
	Action   string          `json:"action"`
	Actor    string          `json:"actor"`
	Date     time.Time       `json:"date"`
	Evidence json.RawMessage `json:"evidence"`
}
type ContractChange struct {
	ExpectedSelectionID int64             `json:"expected_selection_id"`
	Revision            int64             `json:"revision"`
	RequestKey          string            `json:"request_key"`
	PartyID             int64             `json:"party_id"`
	Fields              map[string]string `json:"fields"`
	Fingerprint         string            `json:"fingerprint"`
	Consent             bool              `json:"consent"`
	TermsConsent        bool              `json:"terms_consent"`
	Initials            string            `json:"initials"`
	Reason              string            `json:"reason"`
	IP                  string            `json:"-"`
}

func ContractFields(kind string) []FlightField {
	switch kind {
	case "profile":
		return []FlightField{ff("label", "Profile label", "text", "", 128), ff("billingCompanyName", "Billing company", "text", "", 128), ff("address1", "Address", "text", "", 128), ff("address2", "Address line 2", "text", "", 128), ff("city", "City", "text", "", 64), ff("state", "State", "text", "", 64), ff("zip", "ZIP / postal code", "text", "", 32), ff("email", "Billing email", "email", "", 128), ff("phone", "Billing phone", "text", "", 32)}
	case "line":
		return []FlightField{ff("marketId", "Market", "select", "", 0), ff("typeId", "Media type", "select", "", 0), ff("unitNumber", "Unit number", "text", "", 32), ff("description", "Description", "textarea", "", 4096), ff("size", "Size", "text", "", 32), ff("quantity", "Quantity (display only)", "decimal", "", 0), ff("startDate", "Starts", "date", "", 0), ff("endDate", "Ends", "date", "", 0), ff("periods", "Periods", "decimal", "", 0), ff("periodCost", "Vendor cost per period", "decimal", "", 0), ff("clientPeriodCost", "Client cost per period", "decimal", "", 0)}
	case "note":
		return []FlightField{ff("title", "Title", "text", "", 64), ff("note", "Note", "textarea", "", 32000), choice("noteType", "Include in", "", "1", "Vendor order", "2", "Agency contract", "3", "Both")}
	case "clearance":
		return []FlightField{ff("reason", "Status review and decision", "textarea", "", 4000)}
	case "review":
		return []FlightField{ff("reference", "Line reference (assignment:ID or line:ID)", "text", "", 100), ff("vendorAmount", "Reviewed vendor total", "decimal", "", 0), ff("clientAmount", "Reviewed client total", "decimal", "", 0), ff("reason", "Review explanation", "textarea", "", 4000)}
	case "attachment":
		return []FlightField{ff("docName", "Document name", "text", "", 64), ff("assetId", "File", "text", "", 32)}
	}
	return nil
}
