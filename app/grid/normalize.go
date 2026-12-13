package grid

import (
	"gohst/app/contracts"
	"math"
	"regexp"
	"strconv"
	"strings"
)

var cleanNumber = regexp.MustCompile(`[^0-9.\-]`)
var degreesPattern = regexp.MustCompile(`(?i)\b(bearing|degree|degrees|deg)\b|°`)
var numberPattern = regexp.MustCompile(`-?\d+(?:\.\d+)?`)
var zipPattern = regexp.MustCompile(`^\d{5}(?:-\d{4})?$`)
var digitsOnly = regexp.MustCompile(`\D+`)

func Normalize(field, raw string, aliases []Alias) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	for _, a := range aliases {
		if a.Approved && a.Field == field && strings.EqualFold(strings.TrimSpace(a.Raw), raw) {
			return a.Value
		}
	}
	// Distinct flight costs are displayed as a list. Never concatenate those
	// independent amounts into a new numeric price.
	if strings.ContainsAny(raw, "\r\n") && contains([]string{"currency", "number", "integer"}, FieldType(field)) {
		values := []string{}
		for _, line := range strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n") {
			values = append(values, Normalize(field, line, aliases))
		}
		return strings.Join(values, "\n")
	}
	switch field {
	case "read":
		h := Header(raw)
		for _, s := range []string{"r", "rh", "rhr", "right", "righthand", "righthandread", "rightread", "rightlead", "righthandleadread"} {
			if h == s {
				return "RHR"
			}
		}
		for _, s := range []string{"l", "lh", "lhr", "left", "lefthand", "lefthandread", "leftread", "leftlead", "lefthandleadread"} {
			if h == s {
				return "LHR"
			}
		}
		if contains([]string{"ho", "headon", "headonread", "straighton", "straight"}, h) {
			return "Head On"
		}
		return raw
	case "direction_facing":
		n, e := strconv.ParseFloat(raw, 64)
		if e != nil && degreesPattern.MatchString(raw) {
			n, e = strconv.ParseFloat(numberPattern.FindString(raw), 64)
		}
		if e == nil && !math.IsNaN(n) && !math.IsInf(n, 0) {
			n = math.Mod(n, 360)
			if n < 0 {
				n += 360
			}
			return []string{"N", "NE", "E", "SE", "S", "SW", "W", "NW"}[int(math.Floor((n+22.5)/45))%8]
		}
		v := map[string]string{"n": "N", "north": "N", "s": "S", "south": "S", "e": "E", "east": "E", "w": "W", "west": "W", "ne": "NE", "northeast": "NE", "nw": "NW", "northwest": "NW", "se": "SE", "southeast": "SE", "sw": "SW", "southwest": "SW"}[Header(raw)]
		if v != "" {
			return v
		}
		return raw
	case "zip", "ship_to_zip":
		if zipPattern.MatchString(raw) {
			return raw
		}
		v := digitsOnly.ReplaceAllString(raw, "")
		if len(v) == 4 {
			return "0" + v
		}
		if len(v) >= 5 {
			return v[:5]
		}
		return raw
	case "illumination", "orion_eligible":
		h := strings.ToLower(raw)
		if contains([]string{"1", "y", "yes", "true", "lit", "illuminated", "lighted"}, h) {
			return "1"
		}
		if contains([]string{"0", "n", "no", "false", "unlit", "not illuminated", "none"}, h) {
			return "0"
		}
		return raw
	case "dimensions":
		return strings.ToUpper(strings.Join(strings.Fields(strings.NewReplacer("×", "x", "*", "x").Replace(strings.ToLower(raw))), " "))
	}
	typ := "text"
	if contains([]string{"rate", "client_rate", "client_rate_card", "client_period_cost", "rate_card", "four_week_rate", "vendor_rate", "vendor_period_cost", "production_cost", "install_cost", "client_production_cost", "client_install_cost", "vendor_production_cost", "vendor_install_cost", "availability_asking_price", "availability_market_rate", "flight_production_cost", "flight_install_cost", "total_net_media_cost", "agency_fee", "tax", "total_program_cost", "cpm"}, field) {
		typ = "currency"
	}
	if contains([]string{"spot_length", "loop_length", "flight_spots", "impressions", "four_week_impressions", "dec", "tab_impressions", "geopath_18_weekly_impressions", "geopath_18_four_week_impressions", "selected_demo_impressions", "selected_demo_four_week_impressions"}, field) {
		typ = "integer"
	}
	if contains([]string{"latitude", "longitude", "client_rate_card_percent", "share_of_voice", "periods", "distance_to_closest_location"}, field) {
		typ = "number"
	}
	if typ == "currency" || typ == "integer" || typ == "number" {
		clean := cleanNumber.ReplaceAllString(raw, "")
		n, e := contracts.Decimal(clean)
		if e != nil {
			return ""
		}
		if typ == "currency" {
			if strings.Contains(raw, "(") && strings.Contains(raw, ")") && n.Sign() > 0 {
				n.Neg(n)
			}
			return n.FloatString(2)
		}
		if typ == "integer" {
			return n.FloatString(0)
		}
		return contracts.Exact(n)
	}
	return raw
}
func AliasesFor(mappings []Mapping, source Sheet) []Alias {
	out := []Alias{}
	seen := map[string]bool{}
	for _, m := range mappings {
		if !contains([]string{"read", "direction_facing", "illumination"}, m.Canonical) {
			continue
		}
		idx := -1
		for i, h := range source.Headers {
			if h == m.Source {
				idx = i
			}
		}
		if idx < 0 {
			continue
		}
		for _, r := range source.Rows {
			if idx >= len(r) {
				continue
			}
			raw := strings.TrimSpace(r[idx])
			normalized := Normalize(m.Canonical, raw, nil)
			dest := Header(m.Destination)
			if m.Canonical == "direction_facing" && (strings.Contains(dest, "degree") || strings.Contains(dest, "bearing")) {
				normalized = map[string]string{"N": "0", "NE": "45", "E": "90", "SE": "135", "S": "180", "SW": "225", "W": "270", "NW": "315"}[normalized]
			}
			if m.Canonical == "illumination" && strings.Contains(dest, "text") {
				normalized = map[string]string{"1": "Lit", "0": "Unlit"}[normalized]
			}
			key := m.Canonical + "\x00" + strings.ToLower(raw)
			if raw != "" && normalized != "" && raw != normalized && !seen[key] {
				out = append(out, Alias{m.Canonical, raw, normalized, false})
				seen[key] = true
			}
		}
	}
	return out
}
