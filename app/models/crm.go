package models

import (
	"encoding/json"
	"time"
)

type CompanyChanges struct {
	BillingAddress    *string `json:"billing_address,omitempty"`
	BillingCity       *string `json:"billing_city,omitempty"`
	BillingStateID    *int64  `json:"billing_state_id,omitempty"`
	BillingPostalCode *string `json:"billing_postal_code,omitempty"`
	BillingEmail      *string `json:"billing_email,omitempty"`
	BillingPhone      *string `json:"billing_phone,omitempty"`
	Revision          int64   `json:"revision"`
	Name              *string `json:"name,omitempty"`
	Email             *string `json:"email,omitempty"`
	Phone             *string `json:"phone,omitempty"`
	Address           *string `json:"address,omitempty"`
	Address2          *string `json:"address2,omitempty"`
	City              *string `json:"city,omitempty"`
	StateID           *int64  `json:"state_id,omitempty"`
	PostalCode        *string `json:"postal_code,omitempty"`
	InternalNote      *string `json:"internal_note,omitempty"`
}
type ContactChanges struct {
	ResponsibilityText *string `json:"responsibility_text,omitempty"`
	Availability       *bool   `json:"availability,omitempty"`
	Production         *bool   `json:"production,omitempty"`
	Contracts          *bool   `json:"contracts,omitempty"`
	Billing            *bool   `json:"billing,omitempty"`
	POP                *bool   `json:"pop,omitempty"`
	Programmatic       *bool   `json:"programmatic,omitempty"`
	Revision           int64   `json:"revision"`
	FirstName          *string `json:"first_name,omitempty"`
	LastName           *string `json:"last_name,omitempty"`
	Title              *string `json:"title,omitempty"`
	Email              *string `json:"email,omitempty"`
	OfficePhone        *string `json:"office_phone,omitempty"`
	MobilePhone        *string `json:"mobile_phone,omitempty"`
	HomePhone          *string `json:"home_phone,omitempty"`
	FaxPhone           *string `json:"fax_phone,omitempty"`
	Address            *string `json:"address,omitempty"`
	Address2           *string `json:"address2,omitempty"`
	City               *string `json:"city,omitempty"`
	StateID            *int64  `json:"state_id,omitempty"`
	PostalCode         *string `json:"postal_code,omitempty"`
	InternalNote       *string `json:"internal_note,omitempty"`
}
type StateOption struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	Code string `json:"code"`
}
type AuditEvent struct {
	ID        int64           `json:"id"`
	Revision  int64           `json:"revision"`
	Action    string          `json:"action"`
	ActorID   int64           `json:"actor_id"`
	ActorName string          `json:"actor_name"`
	CreatedAt time.Time       `json:"created_at"`
	Before    json.RawMessage `json:"before"`
	After     json.RawMessage `json:"after"`
}
type AuditHistory struct {
	Items    []AuditEvent `json:"items"`
	Total    int64        `json:"total"`
	Page     int          `json:"page"`
	PageSize int          `json:"page_size"`
}
