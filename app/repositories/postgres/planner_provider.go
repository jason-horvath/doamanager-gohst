package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"gohst/app/planner"
	"gohst/app/recordaudit"
	"gohst/app/services"
)

func (r *Planner) GeminiCall(ctx context.Context, j planner.Run, input planner.GeminiRequest) (*planner.GeminiResult, error) {
	ctx = recordaudit.WithSystem(ctx, "planner.gemini", j.ActorID)
	tx, e := beginTrackedTx(ctx, r.db, nil, nil, "planner.GeminiBegin")
	if e != nil {
		return nil, e
	}
	defer tx.Rollback()
	var state string
	if e = tx.QueryRowContext(ctx, `SELECT state FROM planner.runs WHERE id=$1 AND lease_token=$2 AND lease_until>clock_timestamp() FOR UPDATE`, j.ID, j.LeaseToken).Scan(&state); e != nil {
		return nil, e
	}
	if state != "running" {
		return nil, services.ErrConflict
	}
	hash := planner.Hash(input)
	var previous, status string
	var raw []byte
	e = tx.QueryRowContext(ctx, `SELECT request_hash,state,result FROM planner.provider_calls WHERE run_id=$1`, j.ID).Scan(&previous, &status, &raw)
	if e == nil {
		if previous != hash {
			return nil, services.ErrConflict
		}
		if status == "started" {
			return nil, plannerProblem("A prior Gemini request was interrupted with an unknown result. Create an explicit frozen-input retry; it may incur another provider charge.")
		}
		var result planner.GeminiResult
		if e = json.Unmarshal(raw, &result); e != nil {
			return nil, e
		}
		return &result, nil
	}
	if e != sql.ErrNoRows {
		return nil, e
	}
	_, e = tx.ExecContext(ctx, `INSERT INTO planner.provider_calls(run_id,request_hash,prompt_version,state,campaign_id)VALUES($1,$2,$3,'started',$4)`, j.ID, hash, input.PromptVersion, j.CampaignID)
	if e != nil {
		return nil, e
	}
	return nil, tx.Commit()
}
func (r *Planner) FinishGeminiCall(ctx context.Context, j planner.Run, result planner.GeminiResult) error {
	ctx = recordaudit.WithSystem(ctx, "planner.gemini", j.ActorID)
	tx, e := beginTrackedTx(ctx, r.db, nil, nil, "planner.GeminiComplete")
	if e != nil {
		return e
	}
	defer tx.Rollback()
	raw, e := json.Marshal(result)
	if e != nil {
		return e
	}
	v, e := tx.ExecContext(ctx, `UPDATE planner.provider_calls SET state=$3,result=$4,completed_at=clock_timestamp() WHERE run_id=$1 AND request_hash=$2 AND state='started'`, j.ID, result.RequestHash, result.State, string(raw))
	if e != nil {
		return e
	}
	n, e := v.RowsAffected()
	if e != nil {
		return e
	}
	if n != 1 {
		return services.ErrConflict
	}
	return tx.Commit()
}
