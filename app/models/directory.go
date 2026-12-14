package models

import "time"

type DirectoryFilter struct {
	RecordState string `json:"record_state"`
	Query       string `json:"q"`
	Status      string `json:"status"`
	State       string `json:"state"`
	CompanyID   int64  `json:"company_id"`
	TypeID      int    `json:"type_id"`
	Page        int    `json:"page"`
	PageSize    int    `json:"page_size"`
}
type DirectoryList[T any] struct {
	Items  []T             `json:"items"`
	Total  int64           `json:"total"`
	Filter DirectoryFilter `json:"filter"`
}
type Company struct {
	BillingAddress    string     `json:"billing_address"`
	BillingCity       string     `json:"billing_city"`
	BillingStateID    int64      `json:"billing_state_id"`
	BillingState      string     `json:"billing_state"`
	BillingPostalCode string     `json:"billing_postal_code"`
	BillingEmail      string     `json:"billing_email"`
	BillingPhone      string     `json:"billing_phone"`
	Address2          string     `json:"address2"`
	StateID           int64      `json:"state_id"`
	InternalNote      string     `json:"internal_note"`
	Revision          int64      `json:"revision"`
	IsDeleted         bool       `json:"is_deleted"`
	DeletedAt         *time.Time `json:"deleted_at"`
	UpdatedAt         *time.Time `json:"updated_at"`
	ID                int64      `json:"id"`
	Name              string     `json:"name"`
	TypeID            int        `json:"type_id"`
	Email             string     `json:"email"`
	Phone             string     `json:"phone"`
	Address           string     `json:"address"`
	City              string     `json:"city"`
	State             string     `json:"state"`
	PostalCode        string     `json:"postal_code"`
	Status            int        `json:"status"`
	RowStatus         int        `json:"row_status"`
}

func (c Company) Active() bool { return c.Status == 1 && c.RowStatus == 1 }
func CompanyType(id int) string {
	switch id {
	case 1:
		return "Advertiser"
	case 2:
		return "Agency"
	case 3:
		return "Vendor"
	default:
		return "Other"
	}
}

type Contact struct {
	ResponsibilityText string            `json:"responsibility_text"`
	Responsibilities   ResponsibilitySet `json:"responsibilities"`
	OfficePhone        string            `json:"office_phone"`
	MobilePhone        string            `json:"mobile_phone"`
	HomePhone          string            `json:"home_phone"`
	FaxPhone           string            `json:"fax_phone"`
	Address            string            `json:"address"`
	Address2           string            `json:"address2"`
	City               string            `json:"city"`
	State              string            `json:"state"`
	StateID            int64             `json:"state_id"`
	PostalCode         string            `json:"postal_code"`
	InternalNote       string            `json:"internal_note"`
	Revision           int64             `json:"revision"`
	IsDeleted          bool              `json:"is_deleted"`
	DeletedAt          *time.Time        `json:"deleted_at"`
	UpdatedAt          *time.Time        `json:"updated_at"`
	ID                 int64             `json:"id"`
	CompanyID          int64             `json:"company_id"`
	CompanyName        string            `json:"company_name"`
	FirstName          string            `json:"first_name"`
	LastName           string            `json:"last_name"`
	Title              string            `json:"title"`
	Email              string            `json:"email"`
	Phone              string            `json:"phone"`
	Status             int               `json:"status"`
	RowStatus          int               `json:"row_status"`
}

func (c Contact) Name() string {
	if c.FirstName == "" && c.LastName == "" {
		return "Unnamed contact"
	}
	return c.FirstName + " " + c.LastName
}
func (c Contact) Active() bool { return c.Status == 1 && c.RowStatus == 1 }

type InventoryUnit struct {
	ID          int64   `json:"id"`
	CompanyID   int64   `json:"company_id"`
	CompanyName string  `json:"company_name"`
	UnitNumber  string  `json:"unit_number"`
	Name        string  `json:"name"`
	Address     string  `json:"address"`
	City        string  `json:"city"`
	State       string  `json:"state"`
	PostalCode  string  `json:"postal_code"`
	MediaType   string  `json:"media_type"`
	Market      string  `json:"market"`
	CBSA        string  `json:"cbsa"`
	Latitude    *string `json:"latitude"`
	Longitude   *string `json:"longitude"`
	Height      *string `json:"height"`
	Width       *string `json:"width"`
	Description string  `json:"description"`
	Status      int     `json:"status"`
	RowStatus   int     `json:"row_status"`
}

func (u InventoryUnit) Active() bool { return u.Status == 1 && u.RowStatus == 1 }

type DirectoryStats struct {
	Companies  int64      `json:"companies"`
	Vendors    int64      `json:"vendors"`
	Contacts   int64      `json:"contacts"`
	Inventory  int64      `json:"inventory"`
	CapturedAt *time.Time `json:"captured_at"`
}

// Responsibilities are business recipient defaults, never authentication roles.
type ResponsibilitySet struct {
	Availability   bool `json:"availability"`
	Production     bool `json:"production"`
	Contracts      bool `json:"contracts"`
	Billing        bool `json:"billing"`
	POP            bool `json:"pop"`
	Programmatic   bool `json:"programmatic"`
	LegacyPOPValue int  `json:"legacy_pop_value"`
}
