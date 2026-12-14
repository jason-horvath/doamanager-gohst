package postgres

import (
	"context"
	"database/sql"
	"gohst/app/models"
	"gohst/app/recordaudit"
	"gohst/app/services"
	"strconv"
	"strings"
)

func beginTrackedTx(ctx context.Context, db *sql.DB, options *sql.TxOptions, identity any, operation string) (*sql.Tx, error) {
	tx, e := db.BeginTx(ctx, options)
	if e != nil {
		return nil, e
	}
	if options != nil && options.ReadOnly {
		return tx, nil
	}
	if e = bindTrackedTx(ctx, tx, identity, operation); e != nil {
		tx.Rollback()
		return nil, e
	}
	return tx, nil
}
func bindTrackedTx(ctx context.Context, tx *sql.Tx, identity any, operation string) error {
	v := recordaudit.FromContext(ctx)
	switch a := identity.(type) {
	case models.StaffProfile:
		if a.ID > 0 {
			if v.Kind == "user" && v.AccountID > 0 && v.AccountID != a.ID {
				return services.ErrForbidden
			}
			v.AccountID = a.ID
			v.AuthVersion = a.AuthVersion
			v.Kind = "user"
		}
	case int64:
		if a > 0 {
			if v.Kind == "user" && v.AccountID > 0 && v.AccountID != a {
				return services.ErrForbidden
			}
			v.AccountID = a
			v.Kind = "user"
		}
	case models.DownloadJob:
		v = recordaudit.FromContext(recordaudit.WithSystem(ctx, operation, a.ActorID))
	case models.CampaignPDFJob:
		v = recordaudit.FromContext(recordaudit.WithSystem(ctx, operation, a.ActorID))
	case models.GridJob:
		v = recordaudit.FromContext(recordaudit.WithSystem(ctx, operation, a.ActorID))
	case models.ImagePreview:
		v = recordaudit.FromContext(recordaudit.WithSystem(ctx, operation, a.ActorID))
	}
	if identity == nil && v.Kind == "unattributed" && (strings.Contains(operation, ".Claim") || strings.Contains(operation, ".claim")) {
		v.Kind = "system"
		v.Component = operation
	}
	label := v.Component
	if v.AccountID > 0 {
		var version int64
		var active bool
		var name string
		e := tx.QueryRowContext(ctx, `SELECT auth_version,active,trim(concat_ws(' ',firstname,lastname)) FROM users WHERE id=$1`, v.AccountID).Scan(&version, &active, &name)
		if e != nil {
			return e
		}
		if !active || v.AuthVersion > 0 && v.AuthVersion != version {
			return services.ErrForbidden
		}
		label = name
	}
	if v.Kind == "anonymous" || v.Kind == "" {
		v.Kind = "unattributed"
	}
	if v.Kind == "unattributed" {
		label = "Unattributed database operation"
	}
	if v.Kind == "system" && label == "" {
		label = operation
	}
	v.Operation = operation
	_, e := tx.ExecContext(ctx, `SELECT set_config('record_audit.actor_id',$1,true),set_config('record_audit.actor_kind',$2,true),set_config('record_audit.actor_label',$3,true),set_config('record_audit.requested_by',$4,true),set_config('record_audit.request_id',$5,true),set_config('record_audit.operation',$6,true),set_config('record_audit.campaign_id',$7,true)`, strconv.FormatInt(v.AccountID, 10), v.Kind, label, strconv.FormatInt(v.RequestedBy, 10), v.RequestID, v.Operation, strconv.FormatInt(v.CampaignID, 10))
	return e
}
func trackedExec(ctx context.Context, db *sql.DB, identity any, operation, query string, args ...any) (sql.Result, error) {
	tx, e := beginTrackedTx(ctx, db, nil, identity, operation)
	if e != nil {
		return nil, e
	}
	defer tx.Rollback()
	r, e := tx.ExecContext(ctx, query, args...)
	if e != nil {
		return nil, e
	}
	return r, tx.Commit()
}

type trackedRow struct {
	tx  *sql.Tx
	row *sql.Row
	err error
}

func (r *trackedRow) Scan(dest ...any) error {
	if r.err != nil {
		return r.err
	}
	defer r.tx.Rollback()
	if e := r.row.Scan(dest...); e != nil {
		return e
	}
	return r.tx.Commit()
}
func trackedQueryRow(ctx context.Context, db *sql.DB, identity any, operation, query string, args ...any) *trackedRow {
	tx, e := beginTrackedTx(ctx, db, nil, identity, operation)
	if e != nil {
		return &trackedRow{err: e}
	}
	return &trackedRow{tx: tx, row: tx.QueryRowContext(ctx, query, args...)}
}
