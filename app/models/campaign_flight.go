package models

import (
	"encoding/json"
	"fmt"
	"strconv"
	"time"
)

// FlightRecord keeps the complete assignment/creative payload. The public edit
// contract is FlightFields; protected document/processing fields are read-only.
type FlightRecord struct {
	Kind       string            `json:"kind"`
	ID         int64             `json:"id"`
	LegacyID   *int64            `json:"legacy_id"`
	CampaignID int64             `json:"campaign_id"`
	FlightID   int64             `json:"flight_id"`
	CreativeID int64             `json:"creative_id"`
	Data       json.RawMessage   `json:"-"`
	Deleted    bool              `json:"is_deleted"`
	DeletedAt  *time.Time        `json:"deleted_at"`
	Revision   int64             `json:"revision"`
	Values     map[string]string `json:"values"`
}

func (r FlightRecord) Value(k string) string { return r.Values[k] }
func (r FlightRecord) Int(k string) int64    { v, _ := strconv.ParseInt(r.Value(k), 10, 64); return v }
func (r FlightRecord) Name() string {
	switch r.Kind {
	case "flight":
		return r.Value("startDate") + " — " + r.Value("endDate")
	case "creative":
		if r.Value("creativeName") != "" {
			return r.Value("creativeName")
		}
	case "group":
		return r.Value("contentGroupName")
	case "assignment":
		return fmt.Sprintf("Board #%d · assignment #%d", r.Int("billboardId"), r.ID)
	case "variant":
		return r.Value("height") + " × " + r.Value("width")
	case "dynamic":
		return fmt.Sprintf("Content area #%d", r.ID)
	}
	return fmt.Sprintf("%s #%d", r.Kind, r.ID)
}

type FlightField struct {
	Key, Label, Type, Group string
	Max                     int
	Options                 []FlightOption
}
type FlightOption struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

func ff(key, label, typ, group string, max int) FlightField {
	return FlightField{Key: key, Label: label, Type: typ, Group: group, Max: max}
}
func choice(key, label, group string, options ...string) FlightField {
	f := ff(key, label, "select", group, 0)
	for i := 0; i < len(options); i += 2 {
		f.Options = append(f.Options, FlightOption{options[i], options[i+1]})
	}
	return f
}
func toggle(key, label, group string) FlightField {
	return choice(key, label, group, "0", "No", "1", "Yes")
}
func FlightFields(kind string) []FlightField {
	switch kind {
	case "flight":
		return []FlightField{ff("startDate", "Starts", "date", "Dates", 0), ff("endDate", "Ends", "date", "Dates", 0), toggle("isBillable", "Billable", "Dates"), ff("imagesPerPage", "Images per page", "integer", "Document layout", 100), ff("billboardsPerPage", "Boards per page", "integer", "Document layout", 100)}
	case "creative":
		return []FlightField{ff("creativeName", "Creative name", "text", "Creative", 64), ff("tagLine", "Tagline", "text", "Creative", 64), ff("contentGroupId", "Content group", "group", "Creative", 0), toggle("isDynamic", "Dynamic content", "Creative"), ff("contractStartDate", "Contract start", "date", "Milestones", 0), ff("materialsReceivedDate", "Materials received", "date", "Milestones", 0), ff("installationDate", "Installed", "date", "Milestones", 0), ff("postingCompletionDate", "Posting completed", "date", "Milestones", 0), ff("notes", "Notes", "textarea", "Milestones", 256)}
	case "group":
		return []FlightField{ff("contentGroupName", "Content group name", "text", "Group", 32)}
	case "variant":
		return []FlightField{ff("height", "Height", "decimal", "Size", 0), ff("width", "Width", "decimal", "Size", 0)}
	case "assignment":
		f := []FlightField{ff("quantity", "Quantity", "integer", "Placement", 1000000), ff("spots", "Spots", "integer", "Placement", 1000000), ff("clientSpots", "Client spots", "decimal", "Placement", 0), ff("vendorSpots", "Vendor spots", "decimal", "Placement", 0), choice("periodTypeId", "Period type", "Prices", "1", "Weekly", "2", "Four weeks", "3", "Daily", "4", "One time")}
		for _, x := range []struct{ k, l string }{{"periodCost", "Client period cost"}, {"vendorPeriodCost", "Vendor period cost"}, {"productionCost", "Client production"}, {"vendorProductionCost", "Vendor production"}, {"installCost", "Client installation"}, {"vendorInstallCost", "Vendor installation"}, {"maintenance", "Maintenance"}, {"tax", "Tax"}} {
			f = append(f, ff(x.k, x.l, "decimal", "Prices", 0))
		}
		f = append(f, ff("agencyBillingId", "Agency billing reference", "text", "Prices", 128), toggle("thirdPartyPrinter", "Third-party printing", "Prices"), toggle("displayZeroMediaCost", "Display $0 media cost on contract", "Prices"), ff("startDate", "Schedule starts", "date", "Schedule", 0), ff("endDate", "Schedule ends", "date", "Schedule", 0), toggle("allDays", "Every day", "Schedule"))
		for _, d := range []string{"monday", "tuesday", "wednesday", "thursday", "friday", "saturday", "sunday"} {
			f = append(f, toggle(d, d, "Schedule"))
		}
		f = append(f, toggle("allDay", "All day", "Schedule"), ff("startTime1", "Start hour (0–23)", "integer", "Schedule", 23), ff("startTime2", "Start minute (0–59)", "integer", "Schedule", 59), ff("endTime1", "End hour (0–23)", "integer", "Schedule", 23), ff("endTime2", "End minute (0–59)", "integer", "Schedule", 59), ff("position", "Position", "integer", "Schedule", 1000000), choice("percentage", "Frequency", "Schedule", "1", "Full spot", "2", "Half spot", "4", "Quarter spot"), choice("chartingColor", "Charting color", "Schedule", "", "Automatic", "fed7aa", "Tribal ad"))
		return f
	case "dynamic":
		return []FlightField{choice("contentTypeId", "Content type", "Content", "1", "Countdown", "2", "URL", "3", "Data connection"), ff("countdownDate", "Countdown date and time", "datetime-local", "Content", 0), ff("dateFormat", "Countdown format (DD HH MM SS)", "text", "Content", 64), ff("url", "Content URL", "url", "Content", 255), ff("connectionId", "Data connection", "connection", "Content", 0), ff("fontId", "Font", "font", "Appearance", 0), ff("fontSize", "Font size in pixels", "integer", "Appearance", 300), ff("fontColor", "Font color (hex)", "colorhex", "Appearance", 6), toggle("bold", "Bold", "Appearance"), toggle("italic", "Italic", "Appearance"), ff("alignmentId", "Alignment", "alignment", "Appearance", 0), ff("overflowId", "Overflow", "overflow", "Appearance", 0), ff("xCoord", "X coordinate", "integer", "Position", 100000), ff("yCoord", "Y coordinate", "integer", "Position", 100000), ff("height", "Height in pixels", "integer", "Position", 100000), ff("width", "Width in pixels", "integer", "Position", 100000)}
	}
	return nil
}

type FlightChange struct {
	Revision   int64             `json:"revision"`
	RequestKey string            `json:"request_key,omitempty"`
	Fields     map[string]string `json:"fields"`
	MediaID    int64             `json:"media_id,omitempty"`
	CreativeID int64             `json:"creative_id,omitempty"`
	FlightID   int64             `json:"flight_id,omitempty"`
	AssetID    int64             `json:"asset_id,omitempty"`
}
type FlightRateChoice struct {
	ID       int64 `json:"id"`
	Revision int64 `json:"revision"`
}
type FlightRateChange struct {
	Assignments []FlightRateChoice `json:"assignments"`
}
type FlightAsset struct {
	CreatedAt  *time.Time `json:"created_at,omitempty"`
	Width      int        `json:"width"`
	Height     int        `json:"height"`
	ID         int64      `json:"id"`
	CampaignID int64      `json:"campaign_id"`
	StorageKey string     `json:"-"`
	Name       string     `json:"name"`
	MIME       string     `json:"mime"`
	Size       int64      `json:"size"`
	Digest     string     `json:"digest"`
}
type CampaignFlights struct {
	FileVersions []FlightAsset             `json:"file_versions"`
	Conflicts    []FlightConflict          `json:"conflicts"`
	Boards       map[int64]FlightBoard     `json:"boards"`
	DetailID     int64                     `json:"flight_id"`
	Campaign     Campaign                  `json:"campaign"`
	BillingType  int                       `json:"billing_type"`
	Items        []FlightRecord            `json:"items"`
	Records      []FlightRecord            `json:"records"`
	Media        []CampaignMedia           `json:"media"`
	Options      map[string][]FlightOption `json:"options"`
	History      AuditHistory              `json:"history"`
	State        string                    `json:"state"`
	Total        int64                     `json:"total"`
	Page         int                       `json:"page"`
	Query        string                    `json:"q"`
	ImportedAt   *time.Time                `json:"imported_at"`
}

func (d CampaignFlights) Children(kind string, flight, creative int64) []FlightRecord {
	out := []FlightRecord{}
	for _, r := range d.Records {
		if r.Kind == kind && r.FlightID == flight && (creative == 0 || r.CreativeID == creative) && (d.State == "all" || r.Deleted == (d.State == "deleted")) {
			out = append(out, r)
		}
	}
	return out
}

func (r FlightRecord) MarshalJSON() ([]byte, error) {
	type plain FlightRecord
	v := plain(r)
	v.Values = map[string]string{}
	for k, s := range r.Values {
		if k != "privateKey" && k != "filename" {
			v.Values[k] = s
		}
	}
	return json.Marshal(v)
}

type FlightBoard struct {
	ID           int64                `json:"id"`
	Number       string               `json:"number"`
	Name         string               `json:"name"`
	Vendor       string               `json:"vendor"`
	Market       string               `json:"market"`
	Height       string               `json:"height"`
	Width        string               `json:"width"`
	PhotoFee     bool                 `json:"photo_fee"`
	Digital      bool                 `json:"digital"`
	Availability []FlightAvailability `json:"availability"`
}
type FlightAvailability struct {
	ID        int64  `json:"id"`
	Start     string `json:"start"`
	End       string `json:"end"`
	Available int    `json:"available"`
}

type FlightConflict struct {
	BoardID    int64  `json:"board_id"`
	CampaignID int64  `json:"campaign_id"`
	Name       string `json:"name"`
	Flagged    bool   `json:"flagged"`
	Revision   int64  `json:"revision"`
}
type FlightConflictChange struct {
	BoardID    int64 `json:"board_id"`
	CampaignID int64 `json:"campaign_id"`
	Flagged    bool  `json:"flagged"`
	Revision   int64 `json:"revision"`
}

type FlightFieldGroup struct {
	Name   string
	Fields []FlightField
}

func FlightFieldGroups(kind string) []FlightFieldGroup {
	out := []FlightFieldGroup{}
	for _, f := range FlightFields(kind) {
		if len(out) == 0 || out[len(out)-1].Name != f.Group {
			out = append(out, FlightFieldGroup{Name: f.Group})
		}
		i := len(out) - 1
		out[i].Fields = append(out[i].Fields, f)
	}
	return out
}

type FlightHistory struct {
	Campaign Campaign     `json:"campaign"`
	History  AuditHistory `json:"history"`
}
