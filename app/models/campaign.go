package models

import (
	"fmt"
	"strings"
	"time"
)

type CampaignFilter struct {
	Query       string `json:"q"`
	StageID     int    `json:"stage_id"`
	CompanyID   int64  `json:"company_id"`
	RecordState string `json:"record_state"`
	Page        int    `json:"page"`
	PageSize    int    `json:"page_size"`
}
type CampaignSectionQuery struct {
	MarketID *int64 `json:"market_id,omitempty"`
	Section  string `json:"section"`
	State    string `json:"state"`
	Query    string `json:"q"`
	Page     int    `json:"page"`
	PageSize int    `json:"page_size"`
}
type CampaignStage struct {
	ID    int64  `json:"id"`
	Label string `json:"label"`
}
type Campaign struct {
	ID              int64   `json:"id"`
	Name            string  `json:"name"`
	Title           string  `json:"title"`
	AgencyID        int64   `json:"agency_id"`
	AgencyName      string  `json:"agency_name"`
	ClientID        int64   `json:"client_id"`
	ClientName      string  `json:"client_name"`
	ProductID       int64   `json:"product_id"`
	ProductName     string  `json:"product_name"`
	OwnerID         int64   `json:"owner_id"`
	OwnerName       string  `json:"owner_name"`
	CSRID           int64   `json:"csr_id"`
	CSRName         string  `json:"csr_name"`
	ContactID       int64   `json:"contact_id"`
	TeamID          int64   `json:"team_id"`
	PlantID         int64   `json:"plant_id"`
	StageID         int     `json:"stage_id"`
	StageName       string  `json:"stage_name"`
	JobStageID      int     `json:"job_stage_id"`
	JobStageName    string  `json:"job_stage_name"`
	RowStatus       int     `json:"row_status"`
	Version         int     `json:"version"`
	StartRaw        string  `json:"start_raw"`
	EndRaw          string  `json:"end_raw"`
	StartDate       *string `json:"start_date"`
	EndDate         *string `json:"end_date"`
	DueRaw          string  `json:"due_raw"`
	ClientDueRaw    string  `json:"client_due_raw"`
	CreatedRaw      string  `json:"created_raw"`
	Budget          string  `json:"budget"`
	AgencyApproval  int     `json:"agency_approval"`
	HideFromVendors int     `json:"hide_from_vendors"`
}

func (c Campaign) DisplayName() string {
	if strings.TrimSpace(c.Name) != "" {
		return c.Name
	}
	if strings.TrimSpace(c.Title) != "" {
		return c.Title
	}
	return fmt.Sprintf("Campaign #%d", c.ID)
}
func (c Campaign) DateIssue() bool {
	return c.StartDate == nil || c.EndDate == nil || *c.EndDate < *c.StartDate
}

type CampaignIndex struct {
	Items  []Campaign      `json:"items"`
	Total  int64           `json:"total"`
	Filter CampaignFilter  `json:"filter"`
	Stages []CampaignStage `json:"stages"`
}
type CampaignCounts struct {
	MissingImages int64 `json:"missing_images"`
	Selected      int64 `json:"selected"`
	Removed       int64 `json:"removed"`
	Deleted       int64 `json:"deleted"`
	Flights       int64 `json:"flights"`
	Exclusions    int64 `json:"exclusions"`
}
type CampaignFlight struct {
	ID         int64   `json:"id"`
	CampaignID int64   `json:"campaign_id"`
	StartRaw   string  `json:"start_raw"`
	EndRaw     string  `json:"end_raw"`
	StartDate  *string `json:"start_date"`
	EndDate    *string `json:"end_date"`
	Periods    *string `json:"periods"`
	IsBillable int     `json:"is_billable"`
	RowStatus  int     `json:"row_status"`
}

func (f CampaignFlight) DateIssue() bool {
	return f.StartDate == nil || f.EndDate == nil || *f.EndDate < *f.StartDate
}

type CampaignMedia struct {
	ID                   int64   `json:"id"`
	CampaignID           int64   `json:"campaign_id"`
	UnitID               int64   `json:"unit_id"`
	UnitFound            bool    `json:"unit_found"`
	UnitNumber           string  `json:"unit_number"`
	UnitName             string  `json:"unit_name"`
	CompanyID            int64   `json:"company_id"`
	CompanyName          string  `json:"company_name"`
	MediaType            string  `json:"media_type"`
	City                 string  `json:"city"`
	State                string  `json:"state"`
	Market               string  `json:"market"`
	Spots                int     `json:"spots"`
	Status               int     `json:"status"`
	RowStatus            int     `json:"row_status"`
	LineNumber           int     `json:"line_number"`
	InsertionOrderID     int64   `json:"insertion_order_id"`
	VendorQuote          *string `json:"vendor_quote"`
	ClientRate           *string `json:"client_rate"`
	AgencyCommission     *string `json:"agency_commission"`
	AgencyPay            *string `json:"agency_pay"`
	DOAProfit            *string `json:"doa_profit"`
	Install              *string `json:"install"`
	Production           *string `json:"production"`
	ClientInstallCost    *string `json:"client_install_cost"`
	ClientProductionCost *string `json:"client_production_cost"`
}
type CampaignExclusion struct {
	ID          int64  `json:"id"`
	UnitID      int64  `json:"unit_id"`
	UnitFound   bool   `json:"unit_found"`
	UnitNumber  string `json:"unit_number"`
	UnitName    string `json:"unit_name"`
	CompanyName string `json:"company_name"`
}
type CampaignSection[T any] struct {
	Items []T   `json:"items"`
	Total int64 `json:"total"`
}
type CampaignWorkspace struct {
	MarketRequestsAvailable bool                                `json:"market_requests_available"`
	Context                 CampaignContext                     `json:"context"`
	MarketCounts            CampaignMarketCounts                `json:"market_counts"`
	MarketPreview           []CampaignMarket                    `json:"market_preview"`
	Markets                 *CampaignSection[CampaignMarket]    `json:"markets,omitempty"`
	MarketScope             *CampaignMarket                     `json:"market_scope,omitempty"`
	BriefRevision           int64                               `json:"brief_revision"`
	BriefUpdatedAt          *time.Time                          `json:"brief_updated_at"`
	Campaign                Campaign                            `json:"campaign"`
	Counts                  CampaignCounts                      `json:"counts"`
	Brief                   map[string]string                   `json:"brief"`
	CapturedAt              *time.Time                          `json:"captured_at"`
	Query                   CampaignSectionQuery                `json:"query"`
	Flights                 *CampaignSection[CampaignFlight]    `json:"flights,omitempty"`
	Media                   *CampaignSection[CampaignMedia]     `json:"media,omitempty"`
	Exclusions              *CampaignSection[CampaignExclusion] `json:"exclusions,omitempty"`
}

type CampaignBriefChanges struct {
	Revision int64             `json:"revision"`
	Fields   map[string]string `json:"fields"`
}
