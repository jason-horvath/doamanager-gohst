package contracts

import (
	"errors"
	"html"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

type Workbook struct {
	Sheets []Sheet `json:"sheets"`
}
type Sheet struct {
	Name string     `json:"name"`
	Rows [][]string `json:"rows"`
}
type SortOptions struct {
	Sheet  string
	Header int
	Column string
	Mode   string
}

var tokenLetters = regexp.MustCompile(`[^a-z0-9]+`)
var tokenWords = regexp.MustCompile(`[A-Za-z0-9][A-Za-z0-9._#/\-]*`)
var tokenDigits = regexp.MustCompile(`[0-9]+`)
var markup = regexp.MustCompile(`<[^>]*>`)

func normToken(s string) string {
	return tokenLetters.ReplaceAllString(strings.ToLower(html.UnescapeString(markup.ReplaceAllString(s, ""))), "")
}

var identifierPattern = regexp.MustCompile(`^[0-9]+(?:\.0+)?$`)
var naturalParts = regexp.MustCompile(`([0-9]+)|([^0-9]+)`)

func identifier(s string) string {
	s = strings.ReplaceAll(strings.TrimSpace(html.UnescapeString(markup.ReplaceAllString(s, ""))), ",", "")
	if !identifierPattern.MatchString(s) {
		return ""
	}
	s = strings.SplitN(s, ".", 2)[0]
	s = strings.TrimLeft(s, "0")
	if s == "" {
		return "0"
	}
	return s
}

func tokens(s string) map[string]bool {
	out := map[string]bool{}
	if n := normToken(s); n != "" {
		out[n] = true
	}
	for _, v := range tokenWords.FindAllString(s, -1) {
		if n := normToken(v); len(n) >= 3 {
			out[n] = true
		}
	}
	for _, v := range tokenDigits.FindAllString(s, -1) {
		if len(v) >= 3 {
			v = strings.TrimLeft(v, "0")
			if v == "" {
				v = "0"
			}
			out[v] = true
		}
	}
	return out
}
func SortLines(lines []map[string]string, book Workbook, o SortOptions) ([]map[string]string, int, error) {
	if len(o.Column) > 8192 || len(o.Sheet) > 255 {
		return nil, 0, errors.New("Invalid workbook selection.")
	}
	if len(book.Sheets) == 0 {
		return nil, 0, errors.New("The workbook has no sheets.")
	}
	sheet := book.Sheets[0]
	if o.Sheet != "" {
		found := false
		for _, s := range book.Sheets {
			if s.Name == o.Sheet {
				sheet = s
				found = true
			}
		}
		if !found {
			return nil, 0, errors.New("That sheet could not be found.")
		}
	}
	if o.Header == 0 {
		best := -1
		for i, row := range sheet.Rows {
			if i >= 40 {
				break
			}
			score := 0
			for _, v := range row {
				if strings.TrimSpace(v) != "" {
					score++
				}
				switch normToken(v) {
				case "billboardid", "doaid", "unitnumber", "vendorid", "market", "location":
					score += 10
				}
			}
			if score > best {
				best = score
				o.Header = i + 1
			}
		}
	}
	if o.Header < 1 || o.Header > len(sheet.Rows) || o.Header > 40 {
		return nil, 0, errors.New("Choose a header row between 1 and 40.")
	}
	headers := sheet.Rows[o.Header-1]
	column := -1
	for i, v := range headers {
		if strings.EqualFold(strings.TrimSpace(v), strings.TrimSpace(o.Column)) {
			column = i
			break
		}
	}
	if column < 0 {
		n := 0
		columnLetter := strings.ToUpper(strings.TrimSpace(o.Column))
		if len(columnLetter) > 3 {
			columnLetter = ""
		}
		for _, r := range columnLetter {
			if r < 'A' || r > 'Z' {
				n = 0
				break
			}
			n = n*26 + int(r-'A'+1)
		}
		if n > 0 && n <= len(headers) {
			column = n - 1
		}
	}
	if column < 0 || column >= 120 {
		return nil, 0, errors.New("Enter an existing column heading or its letter.")
	}
	if o.Mode != "spreadsheet" && o.Mode != "asc" && o.Mode != "desc" {
		return nil, 0, errors.New("Choose spreadsheet order, ascending or descending.")
	}
	internal := false
	switch normToken(headers[column]) {
	case "vendorid", "billboardid", "internalbillboardid", "doabillboardid", "doaid":
		internal = true
	}
	rows := sheet.Rows[o.Header:]
	if len(rows) > 5000 {
		return nil, 0, errors.New("A contract sort supports at most 5,000 rows.")
	}
	type decorated struct {
		line          map[string]string
		original, row int
		value         string
	}
	selectedIndex := map[string][]int{}
	allIndex := map[string][]int{}
	exactIndex := map[string]int{}
	selectedValues := make([]string, len(rows))
	for i, row := range rows {
		value := ""
		if column < len(row) {
			value = row[column]
		}
		selectedValues[i] = value
		if id := identifier(value); id != "" {
			if _, ok := exactIndex[id]; !ok {
				exactIndex[id] = i
			}
		}
		for token := range tokens(value) {
			selectedIndex[token] = append(selectedIndex[token], i)
		}
		all := map[string]bool{}
		for _, cell := range row {
			for token := range tokens(cell) {
				all[token] = true
			}
		}
		for token := range all {
			allIndex[token] = append(allIndex[token], i)
		}
	}
	items := []decorated{}
	matched := 0
	for i, line := range lines {
		x := decorated{line: line, original: i, row: -1}
		if id := identifier(line["billboardId"]); id != "" {
			if row, ok := exactIndex[id]; ok {
				x.row = row
			}
		}
		if x.row < 0 && !internal {
			weights := map[string]int{}
			for field, weight := range map[string]int{"billboardId": 100, "bpId": 100, "unitNumber": 90, "tabId": 80, "dmaShort": 60, "locationName": 20, "description": 20, "bbCity": 20, "advertisingType": 20} {
				for token := range tokens(line[field]) {
					if weights[token] < weight {
						weights[token] = weight
					}
				}
			}
			for _, selectedOnly := range []bool{true, false} {
				scores := map[int]int{}
				for token, weight := range weights {
					if selectedOnly {
						for _, row := range selectedIndex[token] {
							scores[row] += weight * 3
						}
					} else {
						for _, row := range allIndex[token] {
							scores[row] += weight
						}
						for _, row := range selectedIndex[token] {
							scores[row] += weight * 2
						}
					}
				}
				best := 49
				for row, score := range scores {
					if score > best || score == best && score >= 50 && (x.row < 0 || row < x.row) {
						best = score
						x.row = row
					}
				}
				if x.row >= 0 {
					break
				}
			}
		}
		if x.row >= 0 {
			x.value = selectedValues[x.row]
			matched++
		}
		items = append(items, x)
	}

	sort.SliceStable(items, func(i, j int) bool {
		a, b := items[i], items[j]
		if (a.row >= 0) != (b.row >= 0) {
			return a.row >= 0
		}
		if a.row < 0 {
			return a.original < b.original
		}
		if o.Mode != "spreadsheet" {
			c := compareCell(a.value, b.value)
			if c != 0 {
				if o.Mode == "desc" {
					return c > 0
				}
				return c < 0
			}
		}
		if a.row != b.row {
			return a.row < b.row
		}
		return a.original < b.original
	})
	out := make([]map[string]string, 0, len(items))
	for _, x := range items {
		out = append(out, x.line)
	}
	return out, matched, nil
}
func compareCell(a, b string) int {
	a = strings.TrimSpace(a)
	b = strings.TrimSpace(b)
	if a == "" && b != "" {
		return 1
	}
	if b == "" && a != "" {
		return -1
	}
	clean := func(s string) string { return strings.NewReplacer("$", "", "%", "", ",", "", " ", "").Replace(s) }
	an, ae := Decimal(clean(a))
	bn, be := Decimal(clean(b))
	if ae == nil && be == nil && an.Cmp(bn) != 0 {
		return an.Cmp(bn)
	}
	for _, layout := range []string{"1/2/2006", "1/2/06", "1-2-2006", "1-2-06"} {
		at, ae := time.Parse(layout, a)
		bt, be := time.Parse(layout, b)
		if ae == nil && be == nil {
			return at.Compare(bt)
		}
	}
	ap := naturalParts.FindAllString(strings.ToLower(a), -1)
	bp := naturalParts.FindAllString(strings.ToLower(b), -1)
	for i := 0; i < len(ap) && i < len(bp); i++ {
		ai, ae := strconv.ParseUint(ap[i], 10, 64)
		bi, be := strconv.ParseUint(bp[i], 10, 64)
		if ae == nil && be == nil {
			if ai < bi {
				return -1
			}
			if ai > bi {
				return 1
			}
		} else if c := strings.Compare(ap[i], bp[i]); c != 0 {
			return c
		}
	}
	if len(ap) < len(bp) {
		return -1
	}
	if len(ap) > len(bp) {
		return 1
	}
	return 0
}
