package models

import "time"

type CampaignContactRoles struct {
	Availability bool `json:"availability"`
	Production   bool `json:"production"`
	Contracts    bool `json:"contracts"`
	POP          bool `json:"pop"`
}

func (r CampaignContactRoles) Any() bool {
	return r.Availability || r.Production || r.Contracts || r.POP
}

type CampaignContactRoleField struct{ Key, Label string }

func CampaignContactRoleFields() []CampaignContactRoleField {
	return []CampaignContactRoleField{{"availability", "Availability"}, {"production", "Production"}, {"contracts", "Contracts"}, {"pop", "POP"}}
}
func (r CampaignContactRoles) Value(key string) bool {
	switch key {
	case "availability":
		return r.Availability
	case "production":
		return r.Production
	case "contracts":
		return r.Contracts
	case "pop":
		return r.POP
	}
	return false
}

type CampaignContact struct {
	ID              int64                `json:"id"`
	CompanyID       int64                `json:"company_id"`
	Name            string               `json:"name"`
	Email           string               `json:"email"`
	OfficePhone     string               `json:"office_phone"`
	MobilePhone     string               `json:"mobile_phone"`
	InternalNote    string               `json:"internal_note"`
	Active          bool                 `json:"active"`
	Responded       bool                 `json:"responded"`
	Revision        int64                `json:"revision"`
	Roles           CampaignContactRoles `json:"roles"`
	Defaults        CampaignContactRoles `json:"defaults"`
	ContactDefaults CampaignContactRoles `json:"contact_defaults"`
}
type CampaignContactVendor struct {
	ID             int64             `json:"id"`
	Name           string            `json:"name"`
	Note           string            `json:"note"`
	Active         bool              `json:"active"`
	EligibleUnits  int64             `json:"eligible_units"`
	SelectedBoards int64             `json:"selected_boards"`
	RequestID      int64             `json:"request_id"`
	RequestState   string            `json:"request_state"`
	Contacts       []CampaignContact `json:"contacts"`
}
type CampaignContactFilter struct {
	Query    string `json:"q"`
	Scope    string `json:"scope"`
	Page     int    `json:"page"`
	PageSize int    `json:"page_size"`
}
type CampaignContactsPage struct {
	Campaign Campaign                `json:"campaign"`
	Vendors  []CampaignContactVendor `json:"vendors"`
	Total    int64                   `json:"total"`
	Filter   CampaignContactFilter   `json:"filter"`
}
type CampaignContactChange struct {
	ContactID int64                `json:"contact_id"`
	Revision  int64                `json:"revision"`
	Roles     CampaignContactRoles `json:"roles"`
}
type CampaignContactChanges struct {
	Items []CampaignContactChange `json:"items"`
}
type CampaignContactCreate struct {
	CompanyID      int64                `json:"company_id"`
	NewCompanyName string               `json:"new_company_name"`
	FirstName      string               `json:"first_name"`
	LastName       string               `json:"last_name"`
	Email          string               `json:"email"`
	OfficePhone    string               `json:"office_phone"`
	MobilePhone    string               `json:"mobile_phone"`
	Roles          CampaignContactRoles `json:"roles"`
	AllowDuplicate bool                 `json:"allow_duplicate"`
	RequestKey     string               `json:"request_key"`
}
type CampaignContactAuditChange struct {
	ContactID int64                `json:"contact_id"`
	CompanyID int64                `json:"company_id"`
	Name      string               `json:"name"`
	Before    CampaignContactRoles `json:"before"`
	After     CampaignContactRoles `json:"after"`
}
type CampaignContactAudit struct {
	ID        int64                        `json:"id"`
	ActorName string                       `json:"actor_name"`
	Action    string                       `json:"action"`
	CreatedAt time.Time                    `json:"created_at"`
	Changes   []CampaignContactAuditChange `json:"changes"`
}
type CampaignContactHistory struct {
	Campaign Campaign               `json:"campaign"`
	Items    []CampaignContactAudit `json:"items"`
	Page     int                    `json:"page"`
	Total    int64                  `json:"total"`
}
type CampaignVendorOption struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}
