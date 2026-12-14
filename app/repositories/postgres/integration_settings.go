package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"github.com/lib/pq"
	"gohst/app/integrationconfig"
	"gohst/app/models"
	"gohst/app/services"
)

type IntegrationSettings struct{ db *sql.DB }

func NewIntegrationSettings(db *sql.DB) *IntegrationSettings { return &IntegrationSettings{db} }
func readIntegration(row scanner) (integrationconfig.Stored, error) {
	v := integrationconfig.Stored{Values: map[string]string{}, Configured: []string{}}
	var raw []byte
	var configured pq.StringArray
	e := row.Scan(&v.Revision, &raw, &v.SecretCipher, &v.KeyID, &configured)
	if e == sql.ErrNoRows {
		return v, nil
	}
	if e != nil {
		return v, e
	}
	e = json.Unmarshal(raw, &v.Values)
	v.Configured = append(v.Configured, configured...)
	return v, e
}

const integrationColumns = `revision,values,secret_cipher,key_id,configured`

func (r *IntegrationSettings) Load(ctx context.Context) (integrationconfig.Stored, error) {
	return readIntegration(r.db.QueryRowContext(ctx, `SELECT `+integrationColumns+` FROM integration_settings.settings WHERE id`))
}
func (r *IntegrationSettings) AdminLoad(ctx context.Context, a models.StaffProfile) (integrationconfig.Stored, error) {
	tx, e := beginTrackedTx(ctx, r.db, nil, a, "integrations.View")
	if e != nil {
		return integrationconfig.Stored{}, e
	}
	defer tx.Rollback()
	if e = libraryAccess(ctx, tx, a); e != nil {
		return integrationconfig.Stored{}, e
	}
	return readIntegration(tx.QueryRowContext(ctx, `SELECT `+integrationColumns+` FROM integration_settings.settings WHERE id`))
}
func (r *IntegrationSettings) Save(ctx context.Context, a models.StaffProfile, cmd integrationconfig.Command, next integrationconfig.Stored, hash string, changed []string) (integrationconfig.Receipt, error) {
	result := integrationconfig.Receipt{Changed: changed}
	tx, e := beginTrackedTx(ctx, r.db, nil, a, "integrations.Save")
	if e != nil {
		return result, e
	}
	defer tx.Rollback()
	if e = libraryAccess(ctx, tx, a); e != nil {
		return result, e
	}
	if _, e = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(617230491)`); e != nil {
		return result, e
	}
	var old string
	var raw []byte
	e = tx.QueryRowContext(ctx, `SELECT request_hash,result FROM integration_settings.receipts WHERE actor_id=$1 AND request_key=$2`, a.ID, cmd.RequestKey).Scan(&old, &raw)
	if e == nil {
		if old != hash {
			return result, services.ErrConflict
		}
		if e = json.Unmarshal(raw, &result); e != nil {
			return result, e
		}
		result.Replayed = true
		return result, tx.Commit()
	}
	if e != sql.ErrNoRows {
		return result, e
	}
	var revision int64
	e = tx.QueryRowContext(ctx, `SELECT revision FROM integration_settings.settings WHERE id FOR UPDATE`).Scan(&revision)
	if e != nil && e != sql.ErrNoRows {
		return result, e
	}
	if revision != cmd.Revision {
		return result, services.ErrConflict
	}
	result.Revision = revision
	if len(changed) > 0 {
		values, _ := json.Marshal(next.Values)
		result.Revision++
		_, e = tx.ExecContext(ctx, `INSERT INTO integration_settings.settings(id,revision,values,secret_cipher,key_id,configured)VALUES(true,$1,$2,$3,$4,$5)ON CONFLICT(id)DO UPDATE SET revision=excluded.revision,values=excluded.values,secret_cipher=excluded.secret_cipher,key_id=excluded.key_id,configured=excluded.configured`, result.Revision, string(values), next.SecretCipher, next.KeyID, pq.Array(next.Configured))
		if e != nil {
			return result, e
		}
	}
	raw, _ = json.Marshal(result)
	if _, e = tx.ExecContext(ctx, `INSERT INTO integration_settings.receipts(actor_id,request_key,request_hash,result)VALUES($1,$2,$3,$4)`, a.ID, cmd.RequestKey, hash, string(raw)); e != nil {
		return result, e
	}
	return result, tx.Commit()
}
