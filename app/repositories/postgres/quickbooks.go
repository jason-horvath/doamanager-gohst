package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"gohst/app/finance"
	qb "gohst/app/integrations/quickbooks"
	"gohst/app/models"
	"gohst/app/services"
	"time"
)

type QuickBooks struct{ db *sql.DB }

func NewQuickBooks(db *sql.DB) *QuickBooks { return &QuickBooks{db} }

const qbConnectionCols = `realm_id,environment,company_name,secret_cipher,key_id,config_fingerprint,access_expires,refresh_expires,legacy_alias,reason,revision,is_deleted`

func scanQBConnection(row scanner) (qb.Connection, error) {
	v := qb.Connection{}
	e := row.Scan(&v.Realm, &v.Environment, &v.Company, &v.Cipher, &v.KeyID, &v.ConfigFingerprint, &v.Expires, &v.RefreshExpires, &v.Alias, &v.Reason, &v.Revision, &v.Deleted)
	if e == sql.ErrNoRows {
		return v, nil
	}
	return v, e
}

const qbJobCols = `id,campaign_id,actor_id,auth_version,request_key,criteria,realm_id,environment,config_fingerprint,state,error,coalesce(statement_id,0),coalesce(lease_token,''),created_at`

func scanQBJob(row scanner) (qb.Job, error) {
	v := qb.Job{}
	var raw []byte
	e := row.Scan(&v.ID, &v.CampaignID, &v.ActorID, &v.AuthVersion, &v.RequestKey, &raw, &v.Realm, &v.Environment, &v.Fingerprint, &v.State, &v.Error, &v.StatementID, &v.Lease, &v.CreatedAt)
	if e == nil {
		e = json.Unmarshal(raw, &v.Criteria)
	}
	return v, e
}
func (r *QuickBooks) Page(ctx context.Context, a models.StaffProfile, c int64) (qb.Connection, []qb.Job, error) {
	tx, e := beginTrackedTx(ctx, r.db, &sql.TxOptions{Isolation: sql.LevelRepeatableRead}, a, "quickbooks.Page")
	if e != nil {
		return qb.Connection{}, nil, e
	}
	defer tx.Rollback()
	if e = libraryAccess(ctx, tx, a); e != nil {
		return qb.Connection{}, nil, e
	}
	if c > 0 {
		if _, e = mediaAccess(ctx, tx, a, c, false); e != nil {
			return qb.Connection{}, nil, e
		}
	}
	connection, e := scanQBConnection(tx.QueryRowContext(ctx, `SELECT `+qbConnectionCols+` FROM financial.quickbooks_connection WHERE id`))
	if e != nil {
		return connection, nil, e
	}
	jobs := []qb.Job{}
	rows, e := tx.QueryContext(ctx, `SELECT `+qbJobCols+` FROM financial.quickbooks_jobs WHERE($1=0 OR campaign_id=$1) ORDER BY id DESC LIMIT 30`, c)
	if e != nil {
		return connection, jobs, e
	}
	for rows.Next() {
		job, err := scanQBJob(rows)
		if err != nil {
			e = err
			break
		}
		jobs = append(jobs, job)
	}
	if e == nil {
		e = rows.Err()
	}
	rows.Close()
	return connection, jobs, e
}
func (r *QuickBooks) Begin(ctx context.Context, a models.StaffProfile, t qb.Ticket) error {
	tx, e := beginTrackedTx(ctx, r.db, nil, a, "quickbooks.Authorize")
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if e = libraryAccess(ctx, tx, a); e != nil || a.Role != "admin" {
		return services.ErrForbidden
	}
	_, e = tx.ExecContext(ctx, `INSERT INTO financial.quickbooks_states(state_hash,cookie_hash,actor_id,auth_version,config_fingerprint,redirect_uri,environment,expires_at)VALUES($1,$2,$3,$4,$5,$6,$7,$8)`, t.StateHash, t.CookieHash, a.ID, a.AuthVersion, t.Fingerprint, t.Redirect, t.Environment, t.Expires)
	if e != nil {
		return e
	}
	return tx.Commit()
}
func (r *QuickBooks) Consume(ctx context.Context, state, cookie string) (qb.Ticket, models.StaffProfile, error) {
	t := qb.Ticket{}
	a := models.StaffProfile{}
	tx, e := r.db.BeginTx(ctx, nil)
	if e != nil {
		return t, a, e
	}
	defer tx.Rollback()
	e = tx.QueryRowContext(ctx, `SELECT s.actor_id,s.auth_version,s.config_fingerprint,s.redirect_uri,s.environment,s.expires_at,role.name FROM financial.quickbooks_states s JOIN users u ON u.id=s.actor_id JOIN roles role ON role.id=u.role_id WHERE s.state_hash=$1 AND s.cookie_hash=$2 AND s.used_at IS NULL AND s.expires_at>clock_timestamp() AND u.active AND NOT u.is_deleted AND u.auth_version=s.auth_version AND role.name='admin' FOR UPDATE OF s`, state, cookie).Scan(&a.ID, &a.AuthVersion, &t.Fingerprint, &t.Redirect, &t.Environment, &t.Expires, &a.Role)
	if e != nil {
		return t, a, services.ErrForbidden
	}
	if _, e = tx.ExecContext(ctx, `UPDATE financial.quickbooks_states SET used_at=clock_timestamp() WHERE state_hash=$1`, state); e != nil {
		return t, a, e
	}
	return t, a, tx.Commit()
}
func (r *QuickBooks) Mutate(ctx context.Context, a models.StaffProfile, change func(*qb.Connection) error) (qb.Connection, error) {
	tx, e := beginTrackedTx(ctx, r.db, nil, a, "quickbooks.Connection")
	if e != nil {
		return qb.Connection{}, e
	}
	defer tx.Rollback()
	if e = libraryAccess(ctx, tx, a); e != nil {
		return qb.Connection{}, e
	}
	if _, e = tx.ExecContext(ctx, `SET LOCAL lock_timeout='25s'`); e != nil {
		return qb.Connection{}, e
	}
	if _, e = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(617230495)`); e != nil {
		return qb.Connection{}, e
	}
	old, e := scanQBConnection(tx.QueryRowContext(ctx, `SELECT `+qbConnectionCols+` FROM financial.quickbooks_connection WHERE id FOR UPDATE`))
	if e != nil {
		return old, e
	}
	v := old
	if e = change(&v); e != nil {
		return old, e
	}
	if finance.Hash(old) != finance.Hash(v) || string(old.Cipher) != string(v.Cipher) {
		if old.Alias != v.Alias || old.Realm != v.Realm || old.Environment != v.Environment || old.Deleted != v.Deleted {
			if _, e = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(617230489)`); e != nil {
				return old, e
			}
		}
		v.Revision = old.Revision + 1
		_, e = tx.ExecContext(ctx, `INSERT INTO financial.quickbooks_connection(id,realm_id,environment,company_name,secret_cipher,key_id,config_fingerprint,access_expires,refresh_expires,legacy_alias,reason,revision,created_by,updated_by,is_deleted)VALUES(true,$1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$12,$13)ON CONFLICT(id)DO UPDATE SET realm_id=excluded.realm_id,environment=excluded.environment,company_name=excluded.company_name,secret_cipher=excluded.secret_cipher,key_id=excluded.key_id,config_fingerprint=excluded.config_fingerprint,access_expires=excluded.access_expires,refresh_expires=excluded.refresh_expires,legacy_alias=excluded.legacy_alias,reason=excluded.reason,revision=excluded.revision,updated_by=$12,is_deleted=excluded.is_deleted`, v.Realm, v.Environment, v.Company, v.Cipher, v.KeyID, v.ConfigFingerprint, v.Expires, v.RefreshExpires, v.Alias, v.Reason, v.Revision, a.ID, v.Deleted)
		if e != nil {
			return old, e
		}
	}
	return v, tx.Commit()
}
func (r *QuickBooks) Enqueue(ctx context.Context, a models.StaffProfile, c int64, key string, criteria qb.Criteria, connection qb.Connection) (qb.Job, error) {
	tx, e := beginTrackedTx(ctx, r.db, nil, a, "quickbooks.Enqueue")
	if e != nil {
		return qb.Job{}, e
	}
	defer tx.Rollback()
	if _, e = mediaAccess(ctx, tx, a, c, true); e != nil {
		return qb.Job{}, e
	}
	if len(criteria.Invoices)+len(criteria.Bills) == 0 {
		rows, e := tx.QueryContext(ctx, `SELECT DISTINCT kind,external_id FROM financial.active_observations WHERE campaign_id=$1 AND namespace=$2 AND kind IN('invoice','bill') AND status='confirmed' AND external_id ~ '^[1-9][0-9]{0,24}$' ORDER BY kind,external_id LIMIT 201`, c, connection.Namespace())
		if e != nil {
			return qb.Job{}, e
		}
		for rows.Next() {
			var kind, id string
			if e = rows.Scan(&kind, &id); e != nil {
				break
			}
			if kind == "invoice" {
				criteria.Invoices = append(criteria.Invoices, id)
			} else {
				criteria.Bills = append(criteria.Bills, id)
			}
		}
		if e == nil {
			e = rows.Err()
		}
		rows.Close()
		if e != nil {
			return qb.Job{}, e
		}
	}
	if len(criteria.Invoices)+len(criteria.Bills) == 0 || len(criteria.Invoices) > 100 || len(criteria.Bills) > 100 {
		return qb.Job{}, plannerProblem("Enter at most 100 verified QuickBooks provider IDs per document type, or explicitly map the verified legacy namespace first.")
	}
	hash := finance.Hash([]any{c, criteria, connection.Realm, connection.Environment, connection.ConfigFingerprint})
	if _, e = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,617230496))`, key); e != nil {
		return qb.Job{}, e
	}
	var existingHash string
	var id int64
	e = tx.QueryRowContext(ctx, `SELECT id,request_hash FROM financial.quickbooks_jobs WHERE actor_id=$1 AND request_key=$2`, a.ID, key).Scan(&id, &existingHash)
	if e == nil {
		if hash != existingHash {
			return qb.Job{}, services.ErrConflict
		}
		return scanQBJob(tx.QueryRowContext(ctx, `SELECT `+qbJobCols+` FROM financial.quickbooks_jobs WHERE id=$1`, id))
	}
	if e != sql.ErrNoRows {
		return qb.Job{}, e
	}
	raw, _ := json.Marshal(criteria)
	job, e := scanQBJob(tx.QueryRowContext(ctx, `INSERT INTO financial.quickbooks_jobs(campaign_id,actor_id,auth_version,request_key,request_hash,criteria,realm_id,environment,config_fingerprint)VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)RETURNING `+qbJobCols, c, a.ID, a.AuthVersion, key, hash, string(raw), connection.Realm, connection.Environment, connection.ConfigFingerprint))
	if e != nil {
		return job, e
	}
	return job, tx.Commit()
}
func (r *QuickBooks) Claim(ctx context.Context) (qb.Job, error) {
	tx, e := beginTrackedTx(ctx, r.db, nil, nil, "quickbooks.Claim")
	if e != nil {
		return qb.Job{}, e
	}
	defer tx.Rollback()
	if _, e = tx.ExecContext(ctx, `UPDATE financial.quickbooks_jobs SET state='failed',error='Capture worker stopped; create a fresh read-only capture.' WHERE state='running' AND lease_until<clock_timestamp()`); e != nil {
		return qb.Job{}, e
	}
	job, e := scanQBJob(tx.QueryRowContext(ctx, `SELECT `+qbJobCols+` FROM financial.quickbooks_jobs WHERE state='queued' ORDER BY id FOR UPDATE SKIP LOCKED LIMIT 1`))
	if e == sql.ErrNoRows {
		return qb.Job{}, nil
	}
	if e != nil {
		return job, e
	}
	job.Lease = finance.Hash([]any{time.Now().UnixNano(), job.ID})
	_, e = tx.ExecContext(ctx, `UPDATE financial.quickbooks_jobs SET state='running',lease_token=$2,lease_until=clock_timestamp()+interval '120 seconds' WHERE id=$1`, job.ID, job.Lease)
	if e != nil {
		return job, e
	}
	job.State = "running"
	return job, tx.Commit()
}
func (r *QuickBooks) Alive(ctx context.Context, j qb.Job) error {
	var live bool
	e := r.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM financial.quickbooks_jobs j JOIN users u ON u.id=j.actor_id JOIN financial.quickbooks_connection c ON c.realm_id=j.realm_id AND c.environment=j.environment AND c.config_fingerprint=j.config_fingerprint WHERE j.id=$1 AND j.state='running' AND j.lease_token=$2 AND j.lease_until>clock_timestamp() AND NOT c.is_deleted AND u.active AND NOT u.is_deleted AND u.auth_version=j.auth_version)`, j.ID, j.Lease).Scan(&live)
	if e != nil {
		return e
	}
	if !live {
		return services.ErrConflict
	}
	return nil
}
func (r *QuickBooks) Finish(ctx context.Context, j qb.Job, statement int64, message string) error {
	a := models.StaffProfile{ID: j.ActorID, AuthVersion: j.AuthVersion, Role: "admin"}
	tx, e := beginTrackedTx(ctx, r.db, nil, a, "quickbooks.Finish")
	if e != nil {
		return e
	}
	defer tx.Rollback()
	state := "ready"
	var id any = statement
	if message != "" {
		state = "failed"
		id = nil
	}
	result, e := tx.ExecContext(ctx, `UPDATE financial.quickbooks_jobs SET state=$3,statement_id=$4,error=$5,lease_until=NULL WHERE id=$1 AND lease_token=$2 AND state='running'`, j.ID, j.Lease, state, id, message)
	if e != nil {
		return e
	}
	n, _ := result.RowsAffected()
	if n != 1 {
		return services.ErrConflict
	}
	return tx.Commit()
}
func (r *QuickBooks) Cancel(ctx context.Context, a models.StaffProfile, c, id int64) error {
	tx, e := beginTrackedTx(ctx, r.db, nil, a, "quickbooks.Cancel")
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if _, e = mediaAccess(ctx, tx, a, c, true); e != nil {
		return e
	}
	result, e := tx.ExecContext(ctx, `UPDATE financial.quickbooks_jobs SET state='cancelled',error='Cancelled by user',lease_until=NULL WHERE id=$1 AND campaign_id=$2 AND state IN('queued','running')`, id, c)
	if e != nil {
		return e
	}
	n, _ := result.RowsAffected()
	if n != 1 {
		return services.ErrConflict
	}
	return tx.Commit()
}
