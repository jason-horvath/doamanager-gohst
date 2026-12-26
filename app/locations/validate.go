package locations

import (
	"encoding/json"
	"fmt"
	"gohst/app/finance"
	"gohst/app/grid"
	"math"
	"strconv"
	"strings"
	"unicode/utf8"
)

var Fields = []string{"name", "number", "address", "city", "state", "postal", "country", "latitude", "longitude", "kind", "market_id"}

func NormalizePoint(in Input) (Point, []string) {
	p := Point{Name: strings.TrimSpace(in.Name), Number: strings.TrimSpace(in.Number), Address: strings.TrimSpace(in.Address), City: strings.TrimSpace(in.City), State: strings.TrimSpace(in.State), Postal: strings.TrimSpace(in.Postal), Country: strings.ToUpper(strings.TrimSpace(in.Country)), Kind: in.Kind, MarketID: in.MarketID}
	issues := []string{}
	for key, v := range map[string]string{"name": p.Name, "number": p.Number, "address": p.Address, "city": p.City, "state": p.State, "postal": p.Postal, "country": p.Country} {
		limit := 300
		if key == "address" {
			limit = 600
		}
		if key == "country" {
			limit = 2
		}
		if !utf8.ValidString(v) || strings.ContainsRune(v, 0) || utf8.RuneCountInString(v) > limit {
			issues = append(issues, "Invalid or oversized "+key)
		}
	}
	if p.Name == "" && p.Address == "" {
		issues = append(issues, "Supply a location name or address")
	}
	if p.Kind < 0 || p.Kind > 3 {
		issues = append(issues, "Choose a supported location type")
	}
	if p.MarketID < 0 {
		issues = append(issues, "Invalid market")
	}
	lat, lon := strings.TrimSpace(in.Latitude), strings.TrimSpace(in.Longitude)
	if lat != "" || lon != "" {
		a, e1 := strconv.ParseFloat(lat, 64)
		b, e2 := strconv.ParseFloat(lon, 64)
		if e1 != nil || e2 != nil || math.IsNaN(a) || math.IsInf(a, 0) || math.IsNaN(b) || math.IsInf(b, 0) || a < -90 || a > 90 || b < -180 || b > 180 || (a == 0 && b == 0) {
			issues = append(issues, "Supply both valid coordinates or leave both blank; (0,0) is a missing-coordinate marker")
		} else {
			p.Latitude = &a
			p.Longitude = &b
		}
	}
	return p, issues
}
func PointInput(p Point) Input {
	v := Input{Name: p.Name, Number: p.Number, Address: p.Address, City: p.City, State: p.State, Postal: p.Postal, Country: p.Country, Kind: p.Kind, MarketID: p.MarketID}
	if p.Latitude != nil {
		v.Latitude = strconv.FormatFloat(*p.Latitude, 'f', -1, 64)
	}
	if p.Longitude != nil {
		v.Longitude = strconv.FormatFloat(*p.Longitude, 'f', -1, 64)
	}
	return v
}
func ListProof(l List, snapshot int64) string {
	return finance.Hash([]any{"locations-list-v1", snapshot, l.ID, l.Title, l.Description, l.Scope, l.ClientID, l.Category, l.Deleted, l.Revision, l.PointsVersion})
}
func PointProof(p Point, snapshot int64) string {
	return finance.Hash([]any{"locations-point-v1", snapshot, p.ID, p.ListID, p.Revision, p.Deleted, PointInput(p)})
}
func PointData(p Point) map[string]any {
	return map[string]any{"locationListId": p.ListID, "locationName": p.Name, "locationNumber": p.Number, "address": p.Address, "city": p.City, "state": p.StateID, "stateCode": p.State, "zip": p.Postal, "country": p.Country, "locationTypeId": p.Kind, "marketId": p.MarketID, "latitude": p.Latitude, "longitude": p.Longitude}
}
func GuessMapping(headers []string) map[string]int {
	m := map[string]int{}
	aliases := map[string]string{"locationname": "name", "name": "name", "storename": "name", "locationnumber": "number", "storenumber": "number", "number": "number", "storeid": "number", "address": "address", "streetaddress": "address", "street": "address", "city": "city", "state": "state", "province": "state", "zip": "postal", "zipcode": "postal", "postal": "postal", "postalcode": "postal", "country": "country", "latitude": "latitude", "lat": "latitude", "longitude": "longitude", "lng": "longitude", "lon": "longitude", "market": "market_id", "marketid": "market_id", "type": "kind", "locationtypeid": "kind"}
	for i, h := range headers {
		h = strings.ToLower(strings.TrimSpace(h))
		h = strings.NewReplacer(" ", "", "_", "", "-", "", "\uFEFF", "").Replace(h)
		if f := aliases[h]; f != "" {
			if _, ok := m[f]; !ok {
				m[f] = i
			}
		}
	}
	return m
}
func InspectBook(b grid.Book) (grid.Book, error) {
	if len(b.Sheets) == 0 || len(b.Sheets) > 20 {
		return b, fmt.Errorf("Use a workbook with 1–20 worksheets")
	}
	total := 0
	for i := range b.Sheets {
		s := &b.Sheets[i]
		for len(s.Rows) > 0 && empty(s.Rows[0]) {
			s.Rows = s.Rows[1:]
		}
		if len(s.Rows) == 0 {
			continue
		}
		s.Headers = append([]string{}, s.Rows[0]...)
		s.Rows = s.Rows[1:]
		s.Count = len(s.Rows)
		s.HeaderRow = 0
		if len(s.Headers) > 32 {
			return b, fmt.Errorf("Use at most 32 columns")
		}
		if len(s.Rows) > MaxRows {
			return b, fmt.Errorf("A worksheet exceeds 25,000 rows; no rows were truncated")
		}
		total += len(s.Rows)
	}
	if total > MaxRows {
		return b, fmt.Errorf("A workbook exceeds 25,000 total data rows")
	}
	return b, nil
}
func empty(v []string) bool {
	for _, s := range v {
		if strings.TrimSpace(s) != "" {
			return false
		}
	}
	return true
}
func ParseRows(b grid.Book, sheet int, mapping map[string]int) ([]ImportRow, error) {
	if sheet < 0 || sheet >= len(b.Sheets) {
		return nil, fmt.Errorf("Select a worksheet")
	}
	s := b.Sheets[sheet]
	if len(mapping) == 0 {
		return nil, fmt.Errorf("Map location columns before reviewing")
	}
	seen := map[int]bool{}
	valid := map[string]bool{}
	for _, f := range Fields {
		valid[f] = true
	}
	for k, v := range mapping {
		if !valid[k] || v < 0 || v >= len(s.Headers) || seen[v] {
			return nil, fmt.Errorf("Column mappings must be valid and distinct")
		}
		seen[v] = true
	}
	if _, a := mapping["name"]; !a {
		if _, b := mapping["address"]; !b {
			return nil, fmt.Errorf("Map a name or address column")
		}
	}
	rows := []ImportRow{}
	for i, r := range s.Rows {
		if empty(r) {
			continue
		}
		values := map[string]string{}
		for k, col := range mapping {
			if col < len(r) {
				values[k] = strings.TrimSpace(r[col])
			}
		}
		in := Input{Name: values["name"], Number: values["number"], Address: values["address"], City: values["city"], State: values["state"], Postal: values["postal"], Country: values["country"], Latitude: values["latitude"], Longitude: values["longitude"], Kind: 2}
		if in.Country == "" {
			in.Country = "US"
		}
		extra := []string{}
		if v := values["kind"]; v != "" {
			n, e := strconv.Atoi(v)
			if e != nil {
				extra = append(extra, "Location type must be 1, 2 or 3")
			} else {
				in.Kind = n
			}
		}
		if v := values["market_id"]; v != "" {
			n, e := strconv.ParseInt(v, 10, 64)
			if e != nil {
				extra = append(extra, "Market must be an ID")
			} else {
				in.MarketID = n
			}
		}
		p, issues := NormalizePoint(in)
		issues = append(issues, extra...)
		rows = append(rows, ImportRow{Line: i + 2, Input: in, Point: p, Issues: issues, Action: "add"})
	}
	if len(rows) == 0 {
		return nil, fmt.Errorf("The worksheet has no data rows")
	}
	return rows, nil
}
func JSON(v any) json.RawMessage { b, _ := json.Marshal(v); return b }
