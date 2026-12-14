package models

import (
	"encoding/json"
	"time"
)

type ProductionAddress struct {
	Name    string `json:"name"`
	Address string `json:"address"`
	City    string `json:"city"`
	State   string `json:"state"`
	ZIP     string `json:"zip"`
	Email   string `json:"email"`
	Phone   string `json:"phone"`
}
type ProductionPlan struct {
	PrinterID  int64             `json:"printer_id"`
	MaterialID int64             `json:"material_id"`
	ShippingID int64             `json:"shipping_id"`
	Quantity   string            `json:"quantity"`
	Height     string            `json:"height"`
	Width      string            `json:"width"`
	PostDate   string            `json:"post_date"`
	Design     string            `json:"design"`
	ShipTo     ProductionAddress `json:"ship_to"`
	Notes      string            `json:"notes"`
}
type ProductionLine struct {
	MaterialName     string         `json:"material_name"`
	MaterialCode     string         `json:"material_code"`
	ShippingName     string         `json:"shipping_name"`
	ShippingCode     string         `json:"shipping_code"`
	OrderID          int64          `json:"order_id,omitempty"`
	OrderState       string         `json:"order_state,omitempty"`
	ContextValid     bool           `json:"context_valid"`
	DefaultMaterial  string         `json:"default_material"`
	SourceStatus     string         `json:"source_status"`
	Found            bool           `json:"found"`
	Key              string         `json:"key"`
	ID               int64          `json:"id"`
	Kind             string         `json:"kind"`
	BoardID          int64          `json:"board_id"`
	EntryID          int64          `json:"entry_id"`
	FlightID         int64          `json:"flight_id"`
	CreativeID       int64          `json:"creative_id"`
	Number           string         `json:"number"`
	Vendor           string         `json:"vendor"`
	Type             string         `json:"type"`
	Digital          bool           `json:"digital"`
	Deleted          bool           `json:"deleted"`
	OriginalMaterial int64          `json:"original_material"`
	OriginalShipping int64          `json:"original_shipping"`
	SourceHash       string         `json:"source_hash"`
	PlanSourceHash   string         `json:"plan_source_hash"`
	Revision         int64          `json:"revision"`
	Plan             ProductionPlan `json:"plan"`
	Issues           []string       `json:"issues"`
}
type ProductionChoice struct {
	ID     int64  `json:"id"`
	Name   string `json:"name"`
	Code   string `json:"code"`
	Active bool   `json:"active"`
}
type ProductionRef struct {
	Key        string `json:"key"`
	Revision   int64  `json:"revision"`
	SourceHash string `json:"source_hash"`
}
type ProductionSnapshot struct {
	SalesContactName  string           `json:"sales_contact_name"`
	SalesContactEmail string           `json:"sales_contact_email"`
	CampaignID        int64            `json:"campaign_id"`
	Campaign          string           `json:"campaign"`
	Advertiser        string           `json:"advertiser"`
	PrinterID         int64            `json:"printer_id"`
	Printer           string           `json:"printer"`
	Lines             []ProductionLine `json:"lines"`
	CapturedAt        time.Time        `json:"captured_at"`
}
type ProductionOrder struct {
	SnapshotRaw json.RawMessage    `json:"-"`
	ID          int64              `json:"id"`
	CampaignID  int64              `json:"campaign_id"`
	ActorID     int64              `json:"-"`
	AuthVersion int64              `json:"-"`
	Snapshot    ProductionSnapshot `json:"snapshot"`
	Digest      string             `json:"digest"`
	State       string             `json:"state"`
	ProviderID  string             `json:"provider_id"`
	Revision    int64              `json:"revision"`
	CreatedAt   time.Time          `json:"created_at"`
	UpdatedAt   time.Time          `json:"updated_at"`
	Reports     []ProductionReport `json:"reports"`
}
type ProductionStatusLine struct {
	LineKey          string `json:"line_key"`
	VendorLine       string `json:"vendor_line"`
	Material         string `json:"material"`
	Status           string `json:"status"`
	Shipping         string `json:"shipping"`
	Quantity         string `json:"quantity"`
	AddressValidated string `json:"address_validated"`
	TargetShip       string `json:"target_ship"`
	RequiredReceipt  string `json:"required_receipt"`
	Tracking         string `json:"tracking"`
}
type ProductionReport struct {
	OrderID    string                 `json:"order_id"`
	ObservedAt time.Time              `json:"observed_at"`
	Lines      []ProductionStatusLine `json:"lines"`
}
type ProductionCommand struct {
	AllCurrent bool              `json:"all_current"`
	ScopeHash  string            `json:"scope_hash"`
	Action     string            `json:"action"`
	RequestKey string            `json:"request_key"`
	Lines      []ProductionRef   `json:"lines"`
	Plan       ProductionPlan    `json:"plan"`
	ShippingID int64             `json:"shipping_id"`
	OrderID    int64             `json:"order_id"`
	Revision   int64             `json:"revision"`
	ProviderID string            `json:"provider_id"`
	Reason     string            `json:"reason"`
	Confirm    bool              `json:"confirm"`
	Report     *ProductionReport `json:"report,omitempty"`
}
type ProductionEvent struct {
	ID        int64           `json:"id"`
	OrderID   int64           `json:"order_id"`
	Action    string          `json:"action"`
	Actor     string          `json:"actor"`
	Data      json.RawMessage `json:"data"`
	CreatedAt time.Time       `json:"created_at"`
}
type ProductionPage struct {
	LegacyOrderRef string                        `json:"legacy_order_ref"`
	ScopeHash      string                        `json:"scope_hash"`
	ActiveCount    int                           `json:"active_count"`
	Campaign       Campaign                      `json:"campaign"`
	Lines          []ProductionLine              `json:"lines"`
	Options        map[string][]ProductionChoice `json:"options"`
	Orders         []ProductionOrder             `json:"orders"`
	Order          *ProductionOrder              `json:"order,omitempty"`
	History        []ProductionEvent             `json:"history"`
	SourceHistory  []json.RawMessage             `json:"source_history"`
	SourceImported bool                          `json:"source_imported"`
	GatewayReady   bool                          `json:"gateway_ready"`
	RequestKey     string                        `json:"request_key"`
	Query          string                        `json:"q"`
	State          string                        `json:"state"`
	Page           int                           `json:"page"`
	Total          int                           `json:"total"`
	HistoryPage    int                           `json:"history_page"`
	HistoryTotal   int                           `json:"history_total"`
	OrdersPage     int                           `json:"orders_page"`
	OrdersTotal    int                           `json:"orders_total"`
}

type ProductionResult struct {
	ID       int64 `json:"id"`
	Replayed bool  `json:"replayed"`
}

func (o ProductionOrder) CapturedJSON() json.RawMessage {
	if len(o.SnapshotRaw) > 0 {
		return o.SnapshotRaw
	}
	b, _ := json.Marshal(o.Snapshot)
	return b
}
