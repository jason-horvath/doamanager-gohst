package models

import "time"

type CampaignFormat struct {
	ID       int64  `json:"id"`
	Label    string `json:"label"`
	Active   bool   `json:"active"`
	Digital  bool   `json:"digital"`
	Selected bool   `json:"selected"`
}
type CampaignFormatImpact struct {
	Fingerprint      string `json:"-"`
	Boards           int64  `json:"boards"`
	Vendors          int64  `json:"vendors"`
	Added            int64  `json:"added"`
	Removed          int64  `json:"removed"`
	AffectedRequests int64  `json:"affected_requests"`
	DraftAnswers     int64  `json:"draft_answers"`
	OutsideSelected  int64  `json:"outside_selected"`
}
type CampaignFormatEvent struct {
	Revision int64     `json:"revision"`
	Actor    string    `json:"actor"`
	ActorID  int64     `json:"actor_id"`
	At       time.Time `json:"at"`
	Reason   string    `json:"reason"`
	Before   []int64   `json:"before"`
	After    []int64   `json:"after"`
}
type CampaignFormats struct {
	Campaign     Campaign              `json:"campaign"`
	Revision     int64                 `json:"revision"`
	Proof        string                `json:"proof"`
	Editable     bool                  `json:"editable"`
	IDs          []int64               `json:"ids"`
	Options      []CampaignFormat      `json:"options"`
	Impact       CampaignFormatImpact  `json:"impact"`
	History      []CampaignFormatEvent `json:"history"`
	HistoryTotal int64                 `json:"history_total"`
	PreviewToken string                `json:"preview_token,omitempty"`
	Saved        bool                  `json:"saved"`
	Changed      bool                  `json:"changed"`
}
type CampaignFormatCommand struct {
	Action       string  `json:"action"`
	Revision     int64   `json:"revision"`
	Proof        string  `json:"proof"`
	IDs          []int64 `json:"ids"`
	Reason       string  `json:"reason"`
	PreviewToken string  `json:"preview_token"`
}
