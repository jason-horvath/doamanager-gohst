package storage

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"gohst/app/contracts"
	"os"
	"os/exec"
	"time"
)

type ContractLocalWorkbook struct{}

func (*ContractLocalWorkbook) Read(ctx context.Context, name string, data []byte) (contracts.Workbook, error) {
	var book contracts.Workbook
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	python := os.Getenv("CONTRACT_PYTHON")
	if python == "" {
		python = ".local/contract-tools/bin/python"
	}
	payload, _ := json.Marshal(map[string]any{"name": name, "data": data})
	cmd := exec.CommandContext(ctx, python, "scripts/contracts/workbook.py")
	cmd.Stdin = bytes.NewReader(payload)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	raw, e := cmd.Output()
	if e != nil {
		return book, fmt.Errorf("Unable to read this workbook; use XLSX, XLS or UTF-8 CSV within 5,000 rows and 120 columns")
	}
	e = json.Unmarshal(raw, &book)
	return book, e
}
