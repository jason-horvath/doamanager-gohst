package storage

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"gohst/app/models"
	"gohst/app/services"
	"io"
	"os"
	"os/exec"
	"time"
)

type DownloadSpecs struct{ Files services.FlightFiles }

func (s *DownloadSpecs) RenderSpecs(ctx context.Context, p models.DownloadPayload, m models.DownloadMember) ([]byte, []string, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	rows := []map[string]any{}
	for _, b := range p.Source.Specs {
		if b.MarketID != m.MarketID || m.EntryID > 0 && b.EntryID != m.EntryID {
			continue
		}
		raw, _ := json.Marshal(b)
		v := map[string]any{}
		_ = json.Unmarshal(raw, &v)
		if b.CustomKey != "" {
			f, _, e := s.Files.Open(ctx, b.CustomKey)
			if e != nil {
				return nil, nil, e
			}
			raw, e = io.ReadAll(io.LimitReader(f, (16<<20)+1))
			f.Close()
			if e != nil {
				return nil, nil, e
			}
			v["custom_data"] = base64.StdEncoding.EncodeToString(raw)
		}
		rows = append(rows, v)
	}
	source := map[string]any{"specs": rows, "digital_due": p.Source.DigitalDue, "static_due": p.Source.StaticDue}
	payload, _ := json.Marshal(map[string]any{"source": source, "member": m, "format": p.Options.Format, "campaign": p.Source.PDF.Document.Campaign.DisplayName(), "phone": p.Source.ProductionPhone})
	python := os.Getenv("CONTRACT_PYTHON")
	if python == "" {
		python = ".local/contract-tools/bin/python"
	}
	cmd := exec.CommandContext(ctx, python, "scripts/downloads/specs.py")
	cmd.Stdin = bytes.NewReader(payload)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	raw, e := cmd.Output()
	if e != nil {
		return nil, nil, fmt.Errorf("specification renderer: %w: %.1000s", e, stderr.String())
	}
	var out struct {
		PDF      []byte   `json:"pdf"`
		Warnings []string `json:"warnings"`
	}
	e = json.Unmarshal(raw, &out)
	return out.PDF, out.Warnings, e
}
