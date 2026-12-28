package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"gohst/app/integrationconfig"
	"gohst/app/models"
	"gohst/app/services"
	"time"
)

type IntegrationProbes struct{ db *sql.DB }

func NewIntegrationProbes(db *sql.DB) *IntegrationProbes { return &IntegrationProbes{db} }
func (r *IntegrationProbes) Reserve(ctx context.Context, a models.StaffProfile, c integrationconfig.ProbeCommand, digest, config string, geoLimit int) (integrationconfig.ProbeReservation, error) {
	out := integrationconfig.ProbeReservation{}
	tx, e := beginTrackedTx(ctx, r.db, nil, a, "integrations.test.start")
	if e != nil {
		return out, e
	}
	defer tx.Rollback()
	if _, e = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(617230560)`); e != nil {
		return out, e
	}
	if e = mailAdminAccess(ctx, tx, a); e != nil {
		return out, e
	}
	if c.Provider == "geocodio" {
		if _, e = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(617230650)`); e != nil {
			return out, e
		}
	}
	var previous, state string
	var raw []byte
	var started time.Time
	e = tx.QueryRowContext(ctx, `SELECT id,request_digest,state,result,started_at FROM integration_settings.probes WHERE actor_id=$1 AND request_key=$2`, a.ID, c.RequestKey).Scan(&out.ID, &previous, &state, &raw, &started)
	if e == nil {
		if previous != digest {
			return out, services.ErrConflict
		}
		res := integrationconfig.ProbeResult{}
		if string(raw) != "{}" {
			if e = json.Unmarshal(raw, &res); e != nil {
				return out, e
			}
		} else {
			pending := "pending"
			if time.Since(started) > 30*time.Second {
				pending = "unknown"
			}
			res = integrationconfig.ProbeResult{ID: out.ID, Provider: c.Provider, State: pending, CheckedAt: started, Summary: "This test was already reserved; its result is pending or unavailable. No automatic repeat will be sent."}
		}
		res.Duplicate = true
		out.Existing = &res
		return out, tx.Commit()
	}
	if e != sql.ErrNoRows {
		return out, e
	}
	var revision int64
	if e = tx.QueryRowContext(ctx, `SELECT coalesce((SELECT revision FROM integration_settings.settings WHERE id),0)`).Scan(&revision); e != nil {
		return out, e
	}
	if revision != c.Revision {
		return out, services.ErrConflict
	}
	var active, recent, paidToday int
	if e = tx.QueryRowContext(ctx, `SELECT (SELECT count(*)FROM integration_settings.probes WHERE state='pending'AND started_at>clock_timestamp()-interval '30 seconds'),(SELECT count(*)FROM integration_settings.probes WHERE actor_id=$1 AND provider=$2 AND started_at>clock_timestamp()-interval '10 seconds'),(SELECT count(*)FROM integration_settings.probes WHERE provider=$2 AND paid AND started_at>=date_trunc('day',now()AT TIME ZONE'UTC')AT TIME ZONE'UTC')`, a.ID, c.Provider).Scan(&active, &recent, &paidToday); e != nil {
		return out, e
	}
	if active >= 3 {
		return out, deliveryProblem("Three integration tests are already in progress. Wait for a result before starting another.")
	}
	if recent > 0 {
		return out, deliveryProblem("Wait 10 seconds before another test of this integration.")
	}
	spec, _ := integrationconfig.ProbeDefinition(c.Provider)
	if spec.Paid && paidToday >= 20 {
		return out, deliveryProblem("The installation's daily limit of 20 sample tests for this integration has been reached.")
	}
	if c.Provider == "geocodio" {
		used, e := geocodingUsed(ctx, tx)
		if e != nil {
			return out, e
		}
		if used >= geoLimit {
			return out, deliveryProblem("The geocoding daily lookup limit is reached. Sample tests use the same daily allowance.")
		}
	}
	if e = tx.QueryRowContext(ctx, `INSERT INTO integration_settings.probes(actor_id,auth_version,provider,request_key,request_digest,settings_revision,config_digest,paid,cost_acknowledged,state)VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,'pending')RETURNING id`, a.ID, a.AuthVersion, c.Provider, c.RequestKey, digest, c.Revision, config, spec.Paid, c.CostAcknowledged).Scan(&out.ID); e != nil {
		return out, e
	}
	return out, tx.Commit()
}
func (r *IntegrationProbes) Finish(ctx context.Context, a models.StaffProfile, id int64, result integrationconfig.ProbeResult) (integrationconfig.ProbeResult, error) {
	tx, e := beginTrackedTx(ctx, r.db, nil, a, "integrations.test.finish")
	if e != nil {
		return result, e
	}
	defer tx.Rollback()
	if _, e = tx.ExecContext(ctx, `UPDATE integration_settings.probes SET state=$4,result=$5,finished_at=clock_timestamp()WHERE id=$1 AND actor_id=$2 AND auth_version=$3 AND state='pending'`, id, a.ID, a.AuthVersion, result.State, confirmationJSON(result)); e != nil {
		return result, e
	}
	return result, tx.Commit()
}
