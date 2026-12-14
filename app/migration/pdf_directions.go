package migration

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"time"
)

func ImportPDFDirections(ctx context.Context, db *sql.DB, path string) error {
	raw, e := os.ReadFile(path)
	if e != nil {
		return e
	}
	if len(raw) > 2<<20 {
		return errors.New("direction inventory too large")
	}
	var input struct {
		Source     string            `json:"source"`
		CapturedAt time.Time         `json:"captured_at"`
		Count      int               `json:"count"`
		Rows       []json.RawMessage `json:"rows"`
	}
	if e = json.Unmarshal(raw, &input); e != nil {
		return e
	}
	if input.Source != "doa_manager.lu_direction" || input.CapturedAt.IsZero() || input.Count != len(input.Rows) || input.Count < 1 {
		return errors.New("invalid complete direction inventory")
	}
	ids := map[int64]bool{}
	for _, row := range input.Rows {
		var d struct {
			ID      int64   `json:"id"`
			Content *string `json:"content"`
		}
		if json.Unmarshal(row, &d) != nil || d.ID <= 0 || ids[d.ID] || d.Content == nil {
			return errors.New("invalid direction row")
		}
		ids[d.ID] = true
	}
	hash := sha256.Sum256(raw)
	digest := hex.EncodeToString(hash[:])
	tx, e := beginImportTx(ctx, db, nil)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if _, e = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(617230470)`); e != nil {
		return e
	}
	var id int64
	e = tx.QueryRowContext(ctx, `SELECT id FROM campaign_pdf.direction_snapshots WHERE digest=$1`, digest).Scan(&id)
	if e == nil {
		return tx.Commit()
	}
	if e != sql.ErrNoRows {
		return e
	}
	var latest sql.NullTime
	if e = tx.QueryRowContext(ctx, `SELECT max(captured_at) FROM campaign_pdf.direction_snapshots`).Scan(&latest); e != nil {
		return e
	}
	if latest.Valid && !input.CapturedAt.After(latest.Time) {
		return errors.New("direction inventory predates the current snapshot")
	}
	rowsJSON, _ := json.Marshal(input.Rows)
	if e = tx.QueryRowContext(ctx, `INSERT INTO campaign_pdf.direction_snapshots(digest,captured_at,rows) VALUES($1,$2,$3) RETURNING id`, digest, input.CapturedAt, string(rowsJSON)).Scan(&id); e != nil {
		return e
	}
	if _, e = tx.ExecContext(ctx, `DELETE FROM campaign_pdf.directions`); e != nil {
		return e
	}
	for _, row := range input.Rows {
		var d struct{ ID int64 }
		_ = json.Unmarshal(row, &d)
		if _, e = tx.ExecContext(ctx, `INSERT INTO campaign_pdf.directions VALUES($1,$2,$3)`, d.ID, string(row), id); e != nil {
			return e
		}
	}
	return tx.Commit()
}
