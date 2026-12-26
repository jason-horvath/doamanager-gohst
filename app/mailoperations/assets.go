package mailoperations

import (
	"encoding/json"
	"gohst/app/models"
	"time"
)

type AssetJob struct {
	ID          int64      `json:"id"`
	Snapshot    int64      `json:"snapshot"`
	State       string     `json:"state"`
	ActorID     int64      `json:"actor_id"`
	AuthVersion int64      `json:"-"`
	Signature   string     `json:"-"`
	Lease       string     `json:"-"`
	Revision    int64      `json:"revision"`
	LastID      int64      `json:"last_id"`
	Processed   int64      `json:"processed"`
	Copied      int64      `json:"copied"`
	Missing     int64      `json:"missing"`
	Errors      int64      `json:"errors"`
	Skipped     int64      `json:"skipped"`
	Total       int64      `json:"total"`
	Reason      string     `json:"reason"`
	At          *time.Time `json:"created_at"`
}
type AssetPage struct {
	Snapshot  int64      `json:"snapshot"`
	Documents int64      `json:"documents"`
	Verified  int64      `json:"retained_files"`
	Missing   int64      `json:"missing"`
	Errors    int64      `json:"errors"`
	Jobs      []AssetJob `json:"jobs"`
}
type AssetTarget struct {
	Snapshot int64
	ID       int64
	Path     string
	Name     string
	Expected int64
	Data     json.RawMessage
	Version  int64
	File     *models.FlightAsset
}
type AssetCommand struct {
	Action       string `json:"action"`
	ID           int64  `json:"id"`
	Revision     int64  `json:"revision"`
	RequestKey   string `json:"request_key"`
	Reason       string `json:"reason"`
	Acknowledged bool   `json:"acknowledged"`
}
