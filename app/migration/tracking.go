package migration

import (
	"context"
	"database/sql"
)

// Imports preserve unknown historical authors/dates; import time is not creation.
func beginImportTx(ctx context.Context, db *sql.DB, opts *sql.TxOptions) (*sql.Tx, error) {
	tx, e := db.BeginTx(ctx, opts)
	if e != nil {
		return nil, e
	}
	if opts != nil && opts.ReadOnly {
		return tx, nil
	}
	if _, e = tx.ExecContext(ctx, `SELECT set_config('record_audit.actor_kind','import',true),set_config('record_audit.actor_label','Source import',true),set_config('record_audit.operation','legacy.import',true)`); e != nil {
		tx.Rollback()
		return nil, e
	}
	return tx, nil
}
