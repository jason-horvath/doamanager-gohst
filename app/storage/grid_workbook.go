package storage

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"gohst/app/grid"
	"os"
	"os/exec"
	"time"
)

type GridWorkbook struct{}

func (*GridWorkbook) LegacyDestinationsReady() bool {
	path := os.Getenv("GRID_CONVERTER")
	if path == "" {
		return false
	}
	_, e := exec.LookPath(path)
	return e == nil
}

func gridAdapter(ctx context.Context, input any, output any) error {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	python := os.Getenv("GRID_PYTHON")
	if python == "" {
		python = ".local/contract-tools/bin/python"
	}
	raw, _ := json.Marshal(input)
	cmd := exec.CommandContext(ctx, python, "scripts/grid/workbook.py")
	cmd.Stdin = bytes.NewReader(raw)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	result, e := cmd.Output()
	if e != nil {
		message := "Unable to read or write this workbook. Use a valid bounded CSV/TSV/XLSX/XLS/ODS file; legacy destination conversion requires the configured converter."
		if ctx.Err() != nil {
			message = "Workbook processing exceeded its time limit. Use a smaller source scope."
		}
		return fmt.Errorf("%s", message)
	}
	return json.Unmarshal(result, output)
}
func (*GridWorkbook) Read(ctx context.Context, name string, raw []byte) (grid.Book, error) {
	var b grid.Book
	e := gridAdapter(ctx, map[string]any{"mode": "read", "name": name, "data": raw}, &b)
	if e == nil {
		b = grid.Inspect(b)
	}
	return b, e
}
func (*GridWorkbook) Write(ctx context.Context, name string, raw []byte, source, destination grid.Sheet, settings grid.Settings) ([]byte, error) {
	rows, _, e := grid.Transform(source, destination, settings, 0)
	if e != nil {
		return nil, e
	}
	types := []string{}
	mapped := []string{}
	for _, h := range destination.Headers {
		typ := "text"
		for _, m := range settings.Mappings {
			if m.Destination == h && m.Approved {
				mapped = append(mapped, h)
				typ = grid.FieldType(m.Canonical)
				if m.Canonical == "billboard_id" || m.Canonical == "geopath_id" {
					typ = "text"
				}
			}
		}
		types = append(types, typ)
	}
	var out struct {
		Data []byte `json:"data"`
	}
	e = gridAdapter(ctx, map[string]any{"mode": "write", "name": name, "data": raw, "rows": rows, "headers": destination.Headers, "header_row": destination.HeaderRow, "types": types, "mapped": mapped, "settings": settings}, &out)
	return out.Data, e
}
