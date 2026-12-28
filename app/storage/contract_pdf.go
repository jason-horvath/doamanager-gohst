package storage

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"sync"
	"time"
)

// ContractLocalPDF uses an offline Chromium adapter; no URLs, cookies or live
// pages are supplied to the renderer. Its concurrency and duration are bounded.
type ContractLocalPDF struct {
	slots chan struct{}
	once  sync.Once
}

func (s *ContractLocalPDF) Render(ctx context.Context, html []byte, attachments [][]byte) ([]byte, error) {
	s.once.Do(func() { s.slots = make(chan struct{}, 2) })
	select {
	case s.slots <- struct{}{}:
		defer func() { <-s.slots }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	payload, e := json.Marshal(struct {
		HTML        []byte   `json:"html"`
		Attachments [][]byte `json:"attachments"`
	}{html, attachments})
	if e != nil {
		return nil, e
	}
	cmd := exec.CommandContext(ctx, "node", "scripts/contracts/render.mjs")
	cmd.Stdin = bytes.NewReader(payload)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	pdf, e := cmd.Output()
	if e != nil {
		return nil, fmt.Errorf("contract PDF adapter: %w: %.1000s", e, stderr.String())
	}
	if !bytes.HasPrefix(pdf, []byte("%PDF-")) || !bytes.HasSuffix(bytes.TrimSpace(pdf), []byte("%%EOF")) {
		return nil, errors.New("contract renderer returned invalid PDF")
	}
	return pdf, nil
}
