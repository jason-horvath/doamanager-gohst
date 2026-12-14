package models

// StaffAccount is a private persistence projection. Never serialize credentials.
type StaffAccount struct {
	AuthVersion  int64
	ID           int64
	FirstName    string
	LastName     string
	Email        string
	PasswordHash string
	Role         string
	Active       bool
}

type StaffProfile struct {
	AuthVersion int64  `json:"-"`
	ID          int64  `json:"id"`
	FirstName   string `json:"first_name"`
	LastName    string `json:"last_name"`
	Email       string `json:"email"`
	Role        string `json:"role"`
}
