package proximity

import "time"

const Policy = "great-circle-wgs84-v1"
const MetersPerMile = 1609.344

type InputPoint struct {
	ID        int64   `json:"id"`
	Latitude  float64 `json:"latitude"`
	Longitude float64 `json:"longitude"`
}
type Match struct {
	ID       int64    `json:"id"`
	TargetID int64    `json:"target_id"`
	ListID   int64    `json:"list_id"`
	Name     string   `json:"name"`
	Address  string   `json:"address"`
	Number   string   `json:"number"`
	Miles    *float64 `json:"miles"`
	InRange  int      `json:"in_range"`
}
type List struct {
	Revision      int64  `json:"revision"`
	PointsVersion int64  `json:"points_version"`
	ID            int64  `json:"id"`
	Title         string `json:"title"`
	Links         int    `json:"links"`
	Active        int    `json:"active"`
	Invalid       int    `json:"invalid"`
	Excluded      string `json:"excluded"`
}
type Scope struct {
	Snapshot   int64      `json:"snapshot"`
	CapturedAt *time.Time `json:"captured_at"`
	Lists      []List     `json:"lists"`
	IDs        []int64    `json:"-"`
	Targets    int        `json:"targets"`
	Invalid    int        `json:"invalid"`
}
type Query struct {
	Page        int     `json:"page"`
	Search      string  `json:"q"`
	State       string  `json:"state"`
	Status      string  `json:"status"`
	Sort        string  `json:"sort"`
	Radius      float64 `json:"radius"`
	ListID      int64   `json:"list_id"`
	BoardID     int64   `json:"board_id"`
	Fingerprint string  `json:"fingerprint"`
}
type Board struct {
	EntryID   int64    `json:"entry_id"`
	ID        int64    `json:"id"`
	Unit      string   `json:"unit"`
	Vendor    string   `json:"vendor"`
	Market    string   `json:"market"`
	Entries   int      `json:"entries"`
	Latitude  *float64 `json:"latitude"`
	Longitude *float64 `json:"longitude"`
	Match     Match    `json:"match"`
	Status    string   `json:"status"`
}
type Report struct {
	CampaignID  int64   `json:"campaign_id"`
	Campaign    string  `json:"campaign"`
	Policy      string  `json:"policy"`
	Scope       Scope   `json:"scope"`
	Query       Query   `json:"query"`
	Fingerprint string  `json:"fingerprint"`
	Boards      int     `json:"boards"`
	Invalid     int     `json:"invalid"`
	Within      int     `json:"within"`
	Outside     int     `json:"outside"`
	Unknown     int     `json:"unknown"`
	Total       int     `json:"total"`
	Rows        []Board `json:"rows"`
	All         []Board `json:"-"`
}
type Detail struct {
	BoardID     int64   `json:"board_id"`
	Total       int     `json:"total"`
	Page        int     `json:"page"`
	Radius      float64 `json:"radius"`
	Rows        []Match `json:"rows"`
	Fingerprint string  `json:"fingerprint"`
}
