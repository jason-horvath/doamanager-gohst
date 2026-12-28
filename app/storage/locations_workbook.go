package storage

import (
	"bytes"
	"context"
	"encoding/csv"
	"fmt"
	"gohst/app/grid"
	"gohst/app/locations"
	"io"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

type LocationsWorkbook struct{}

func (*LocationsWorkbook) Read(ctx context.Context, name string, raw []byte) (grid.Book, error) {
	ext := strings.ToLower(filepath.Ext(name))
	var b grid.Book
	if ext == ".csv" || ext == ".tsv" {
		if !utf8.Valid(raw) {
			return b, fmt.Errorf("Use UTF-8 text")
		}
		r := csv.NewReader(bytes.NewReader(bytes.TrimPrefix(raw, []byte{0xef, 0xbb, 0xbf})))
		r.FieldsPerRecord = -1
		if ext == ".tsv" {
			r.Comma = '\t'
		}
		sheet := grid.Sheet{Name: "Locations", Rows: [][]string{}}
		for {
			row, e := r.Read()
			if e == io.EOF {
				break
			}
			if e != nil {
				return b, fmt.Errorf("Invalid delimited file: %v", e)
			}
			if len(row) > 32 {
				return b, fmt.Errorf("Use at most 32 columns")
			}
			sheet.Rows = append(sheet.Rows, row)
			if len(sheet.Rows) > locations.MaxRows+1 {
				return b, fmt.Errorf("Use at most 25,000 data rows")
			}
		}
		b = grid.Book{Format: strings.TrimPrefix(ext, "."), Sheets: []grid.Sheet{sheet}}
	} else if ext == ".xlsx" {
		if e := gridAdapter(ctx, map[string]any{"mode": "locations_read", "name": name, "data": raw}, &b); e != nil {
			return b, e
		}
	} else {
		return b, fmt.Errorf("Upload CSV, TSV or XLSX")
	}
	return locations.InspectBook(b)
}
