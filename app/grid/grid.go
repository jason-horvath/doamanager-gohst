package grid

import (
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
)

//go:embed fields.json
var catalogJSON []byte

type Field struct {
	Name        string   `json:"name"`
	Label       string   `json:"label"`
	Type        string   `json:"type"`
	Required    bool     `json:"required"`
	Description string   `json:"description"`
	Aliases     []string `json:"aliases"`
}

var Fields = func() []Field {
	var f []Field
	if e := json.Unmarshal(catalogJSON, &f); e != nil {
		panic(e)
	}
	return f
}()
var nonHeader = regexp.MustCompile(`[^a-z0-9]+`)
var headerPunctuation = strings.NewReplacer("&", " and ", "+", " and ")

func Header(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = headerPunctuation.Replace(s)
	return nonHeader.ReplaceAllString(s, "")
}

// The PHP field ordering determines ambiguous aliases. Resolve that catalog
// once; mapping/preview must not repeatedly normalize all 877 registered names.
var canonicalHeaders = func() map[string]string {
	out := map[string]string{}
	for _, f := range Fields {
		for _, name := range append([]string{f.Name, f.Label}, f.Aliases...) {
			h := Header(name)
			if h != "" && out[h] == "" {
				out[h] = f.Name
			}
		}
	}
	return out
}()
var fieldTypes = func() map[string]string {
	out := map[string]string{}
	for _, f := range Fields {
		out[f.Name] = f.Type
	}
	return out
}()

func Canonical(s string) string {
	h := Header(s)
	if h == "clientratecard" {
		if strings.ContainsAny(s, "%") || strings.Contains(strings.ToLower(s), "percent") || strings.Contains(strings.ToLower(s), "pct") {
			return "client_rate_card_percent"
		}
		return "client_rate_card"
	}
	if field := canonicalHeaders[h]; field != "" {
		return field
	}
	if (strings.Contains(h, "4week") || strings.Contains(h, "fourweek")) && (strings.Contains(h, "impressions") || strings.Contains(h, "imps")) {
		if strings.Contains(h, "selected") || strings.Contains(h, "campaigndemo") {
			return "selected_demo_four_week_impressions"
		}
		return "four_week_impressions"
	}
	return ""
}
func FieldType(name string) string {
	if typ := fieldTypes[name]; typ != "" {
		return typ
	}
	return "text"
}
func Fingerprint(headers []string) string {
	v := []string{}
	for _, h := range headers {
		v = append(v, Header(h))
	}
	sum := sha256.Sum256([]byte(strings.Join(v, "|")))
	return hex.EncodeToString(sum[:])
}

type Sheet struct {
	Name      string     `json:"name"`
	HeaderRow int        `json:"header_row"`
	Headers   []string   `json:"headers"`
	Rows      [][]string `json:"rows,omitempty"`
	Count     int        `json:"count"`
}
type Book struct {
	Format      string   `json:"format"`
	Sheets      []Sheet  `json:"sheets"`
	Warnings    []string `json:"warnings"`
	Fingerprint string   `json:"fingerprint"`
}
type Mapping struct {
	Source      string  `json:"source"`
	Destination string  `json:"destination"`
	Canonical   string  `json:"canonical"`
	Confidence  float64 `json:"confidence"`
	Origin      string  `json:"origin"`
	Reason      string  `json:"reason"`
	Approved    bool    `json:"approved"`
}
type Alias struct {
	Field    string `json:"field"`
	Raw      string `json:"raw"`
	Value    string `json:"value"`
	Approved bool   `json:"approved"`
}
type Settings struct {
	SourceSheet      int       `json:"source_sheet"`
	DestinationSheet int       `json:"destination_sheet"`
	Mappings         []Mapping `json:"mappings"`
	Aliases          []Alias   `json:"aliases"`
	Format           string    `json:"format"`
	ExtraColumns     []string  `json:"extra_columns"`
}

func UniqueHeaders(raw []string) []string {
	last := -1
	for i, s := range raw {
		if strings.TrimSpace(s) != "" {
			last = i
		}
	}
	out := []string{}
	seen := map[string]bool{}
	for i := 0; i <= last; i++ {
		s := strings.TrimSpace(raw[i])
		if s == "" {
			s = fmt.Sprintf("column_%d", i+1)
		}
		base := s
		for suffix := 2; seen[Header(s)]; suffix++ {
			s = fmt.Sprintf("%s %d", base, suffix)
		}
		seen[Header(s)] = true
		out = append(out, s)
	}
	return out
}
func HeaderScore(row []string) int {
	score := 0
	seen := map[string]bool{}
	numeric := regexp.MustCompile(`^\d+(\.\d+)?$`)
	for _, s := range row {
		v := strings.TrimSpace(s)
		if v == "" {
			continue
		}
		score += 2
		if len(v) <= 80 {
			score++
		} else {
			score--
		}
		if !numeric.MatchString(v) {
			score++
		}
		if Canonical(v) != "" {
			score += 6
		}
		h := Header(v)
		if h != "" && !seen[h] {
			score++
			seen[h] = true
		}
	}
	return score
}
func Inspect(book Book) Book {
	for i := range book.Sheets {
		s := &book.Sheets[i]
		if s.HeaderRow <= 0 {
			best, bestScore := 0, -1
			for row := 0; row < min(20, len(s.Rows)); row++ {
				if score := HeaderScore(s.Rows[row]); score > bestScore {
					best, bestScore = row, score
				}
			}
			s.HeaderRow = best + 1
		}
		if len(s.Headers) == 0 && s.HeaderRow <= len(s.Rows) {
			s.Headers = UniqueHeaders(s.Rows[s.HeaderRow-1])
			s.Rows = s.Rows[s.HeaderRow:]
			filtered := [][]string{}
			for _, r := range s.Rows {
				if strings.TrimSpace(strings.Join(r, "")) != "" {
					filtered = append(filtered, r)
				}
			}
			s.Rows = filtered
		}
		s.Count = len(s.Rows)
	}
	if len(book.Sheets) > 0 {
		book.Fingerprint = Fingerprint(book.Sheets[Preferred(book)].Headers)
	}
	return book
}
func Preferred(b Book) int {
	for i, s := range b.Sheets {
		if strings.EqualFold(s.Name, "template") && len(s.Headers) > 0 {
			return i
		}
	}
	for i, s := range b.Sheets {
		for _, h := range s.Headers {
			if Header(h) == "assetid" || Header(h) == "inventorynumber" {
				return i
			}
		}
	}
	for i, s := range b.Sheets {
		if len(s.Headers) > 0 {
			return i
		}
	}
	return 0
}
func Propose(source Sheet, dest Sheet, saved []Mapping) []Mapping {
	out := []Mapping{}
	for _, d := range dest.Headers {
		field := Canonical(d)
		best := Mapping{}
		score := -1 << 30
		for i, h := range source.Headers {
			sf := Canonical(h)
			n := 0
			if Header(h) == Header(d) {
				n += 1000
			}
			if strings.Contains(Header(h), Header(d)) || strings.Contains(Header(d), Header(h)) {
				n += 100
			}
			if Header(d) == "partner" || Header(d) == "mediapartner" {
				if Header(h) == "vendoroverridedoa" {
					n += 900
				} else if Header(h) == "vendoroverridedigitaloutdooradvertising" {
					n += 850
				} else if Header(h) == "vendor" {
					n += 100
				}
			}
			for _, r := range source.Rows[:min(5, len(source.Rows))] {
				if i < len(r) && strings.TrimSpace(r[i]) != "" && r[i] != "0" && r[i] != "0.00" && r[i] != "0.0000000" {
					n += 10
				}
			}
			n -= i
			if field != "" && sf == field || field == "" && Header(h) == Header(d) {
				if n > score {
					best = Mapping{h, d, field, .99, "exact", "Matching field meaning or header", true}
					score = n
				}
			}
		}
		if best.Source == "" {
			for _, m := range saved {
				if (Header(m.Destination) == Header(d) || field != "" && m.Canonical == field) && contains(source.Headers, m.Source) {
					best = m
					best.Destination = d
					best.Origin = "saved_template"
					best.Confidence = .9
					break
				}
			}
		}
		if best.Source != "" {
			out = append(out, best)
		}
	}
	return out
}
func contains(a []string, v string) bool {
	for _, s := range a {
		if s == v {
			return true
		}
	}
	return false
}
func Transform(s Sheet, d Sheet, settings Settings, limit int) ([][]string, []string, error) {
	index := map[string]int{}
	for i, h := range s.Headers {
		index[h] = i
	}
	maps := map[string]Mapping{}
	warnings := []string{}
	for _, m := range settings.Mappings {
		if m.Source == "" {
			continue
		}
		if _, ok := index[m.Source]; !ok {
			return nil, nil, fmt.Errorf("source column %q is unavailable", m.Source)
		}
		if !contains(d.Headers, m.Destination) {
			return nil, nil, fmt.Errorf("destination column %q is unavailable", m.Destination)
		}
		if _, ok := maps[m.Destination]; ok {
			return nil, nil, fmt.Errorf("a destination can have only one mapping")
		}
		if !m.Approved {
			return nil, nil, fmt.Errorf("approve or remove the suggested mapping for %s", m.Destination)
		}
		maps[m.Destination] = m
	}
	for _, h := range d.Headers {
		field := Canonical(h)
		for _, f := range Fields {
			if f.Name == field && f.Required && maps[h].Source == "" {
				warnings = append(warnings, "Required destination is unmapped: "+h)
			}
		}
	}
	for _, m := range settings.Mappings {
		if m.Canonical == "external_id" && Canonical(m.Source) == "unit_number" && contains(s.Headers, "Unit Number Collision Warning") {
			warnings = append(warnings, "A unit number is mapped into a global identifier. Use the collision-safe external ID or vendor unit key when vendors share unit numbers.")
		}
	}
	rows := [][]string{}
	for _, r := range s.Rows {
		if limit > 0 && len(rows) >= limit {
			break
		}
		row := make([]string, len(d.Headers))
		for i, h := range d.Headers {
			m, ok := maps[h]
			if !ok {
				continue
			}
			idx := index[m.Source]
			if idx < len(r) {
				row[i] = Normalize(m.Canonical, r[idx], settings.Aliases)
			}
		}
		rows = append(rows, row)
	}
	for i, h := range d.Headers {
		if maps[h].Source == "" {
			continue
		}
		nonblank := false
		for _, r := range rows {
			if r[i] != "" {
				nonblank = true
			}
		}
		if !nonblank {
			warnings = append(warnings, "Mapped destination is blank in this preview: "+h)
		}
	}
	return rows, warnings, nil
}

// Review covers all captured rows even when the on-screen preview is sampled.
func Review(source Sheet, settings Settings) []string {
	warnings := []string{}
	index := map[string]int{}
	for i, h := range source.Headers {
		index[h] = i
	}
	for _, m := range settings.Mappings {
		idx, ok := index[m.Source]
		if !ok || !m.Approved {
			continue
		}
		blank := 0
		for _, row := range source.Rows {
			if idx < len(row) && strings.TrimSpace(row[idx]) != "" && Normalize(m.Canonical, row[idx], settings.Aliases) == "" {
				blank++
			}
		}
		if blank > 0 {
			warnings = append(warnings, fmt.Sprintf("%s: %d nonempty source values cannot be converted and will be blank. Review the source or add value aliases.", m.Destination, blank))
		}
	}
	return warnings
}
