package models

import (
	"encoding/json"
	"time"
)

type LibraryFilter struct {
	Query     string `json:"q"`
	State     string `json:"state"`
	Sort      string `json:"sort"`
	Direction string `json:"direction"`
	Included  string `json:"included"`
	Owner     string `json:"owner"`
	OwnerID   int64  `json:"owner_id"`
	TypeID    int64  `json:"type_id"`
	CompanyID int64  `json:"company_id"`
	Page      int    `json:"page"`
	PageSize  int    `json:"page_size"`
}
type LibraryLink struct {
	DocumentLink
	URL     string `json:"url"`
	Missing bool   `json:"owner_missing"`
}
type LibraryChange struct {
	ID        int64     `json:"id"`
	ActorID   int64     `json:"actor_id"`
	Actor     string    `json:"actor"`
	Action    string    `json:"action"`
	Reason    string    `json:"reason"`
	Revision  int64     `json:"revision"`
	CreatedAt time.Time `json:"created_at"`
}
type DocumentLibrary struct {
	Metadata    json.RawMessage  `json:"metadata"`
	Filter      LibraryFilter    `json:"filter"`
	Items       []DocumentRecord `json:"items"`
	Total       int64            `json:"total"`
	Detail      DocumentRecord   `json:"detail"`
	Links       []LibraryLink    `json:"links"`
	LinkTotal   int64            `json:"link_total"`
	Versions    []FlightAsset    `json:"versions"`
	FileTotal   int64            `json:"file_total"`
	Changes     []LibraryChange  `json:"changes"`
	ChangeTotal int64            `json:"change_total"`
	Types       []FlightOption   `json:"types"`
	ImportedAt  *time.Time       `json:"imported_at"`
	OwnerLabel  string           `json:"owner_label"`
	OwnerURL    string           `json:"owner_url"`
}
type LibraryCommand struct {
	DocumentChange
	Owner   string `json:"owner"`
	OwnerID int64  `json:"owner_id"`
	LinkID  int64  `json:"link_id"`
	Reason  string `json:"reason"`
	Confirm bool   `json:"confirm"`
}
