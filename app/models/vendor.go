package models

import "time"

type VendorMembership struct {
	ID           int64      `json:"id"`
	CompanyID    int64      `json:"company_id"`
	CompanyName  string     `json:"company_name"`
	Email        string     `json:"email"`
	State        string     `json:"state"`
	Revision     int64      `json:"revision"`
	AccountID    *int64     `json:"account_id,omitempty"`
	ContactNames string     `json:"contact_names"`
	ExpiresAt    *time.Time `json:"expires_at,omitempty"`
}
type VendorContactChoice struct {
	ID    int64  `json:"id"`
	Name  string `json:"name"`
	Email string `json:"email"`
}
type VendorAccess struct {
	CanInvite   bool                  `json:"can_invite"`
	CompanyID   int64                 `json:"company_id"`
	CompanyName string                `json:"company_name"`
	Contacts    []VendorContactChoice `json:"contacts"`
	Memberships []VendorMembership    `json:"memberships"`
}
type VendorInviteChanges struct {
	ContactID int64 `json:"contact_id"`
	Revision  int64 `json:"revision"`
}
type VendorInvitation struct {
	Token           string    `json:"-"`
	ID              int64     `json:"id"`
	MembershipID    int64     `json:"membership_id"`
	CompanyID       int64     `json:"company_id"`
	CompanyName     string    `json:"company_name"`
	Email           string    `json:"email"`
	FirstName       string    `json:"first_name"`
	LastName        string    `json:"last_name"`
	ExpiresAt       time.Time `json:"expires_at"`
	ExistingAccount bool      `json:"existing_account"`
}
type VendorIssuedInvitation struct {
	Invitation VendorInvitation `json:"invitation"`
	Link       string           `json:"link"`
	EmailSent  bool             `json:"email_sent"`
}
type VendorAcceptChanges struct {
	Token                string `json:"token"`
	FirstName            string `json:"first_name"`
	LastName             string `json:"last_name"`
	Password             string `json:"password"`
	PasswordConfirmation string `json:"password_confirmation"`
}
type VendorHome struct {
	BillingContactReady bool             `json:"billing_contact_ready"`
	Membership          VendorMembership `json:"membership"`
	InventoryCount      int64            `json:"inventory_count"`
}
type VendorProfile struct {
	Account  StaffProfile `json:"account"`
	Revision int64        `json:"revision"`
}
type VendorProfileChanges struct {
	Revision  int64  `json:"revision"`
	FirstName string `json:"first_name"`
	LastName  string `json:"last_name"`
}
type VendorPasswordChanges struct {
	CurrentPassword      string `json:"current_password"`
	Password             string `json:"password"`
	PasswordConfirmation string `json:"password_confirmation"`
}
