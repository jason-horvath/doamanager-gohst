package postgres

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"fmt"
	"github.com/lib/pq"
	"gohst/app/locations"
	"gohst/app/models"
	"gohst/app/recordaudit"
	"gohst/app/services"
	"time"
)

func (r *Geocoding) Pending(ctx context.Context) (bool, error) {
	var ready bool
	e := r.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM locations.geocoding_jobs WHERE state='queued' OR state='running' AND lease_until<clock_timestamp() OR state='cancelled' AND lease_until<clock_timestamp() AND lease_token IS NOT NULL)`).Scan(&ready)
	return ready, e
}
func geoWorkerIdentity(ctx context.Context, tx *sql.Tx, j locations.GeoJob, operation string) error {
	ctx = recordaudit.WithSystem(ctx, "locations.geocoding", j.RunAs)
	if e := bindTrackedTx(ctx, tx, nil, operation); e != nil {
		return e
	}
	_, e := tx.ExecContext(ctx, `SELECT set_config('record_audit.campaign_id',$1,true)`, fmt.Sprint(j.CampaignID))
	return e
}
func geoWorkerAccess(ctx context.Context, tx *sql.Tx, j locations.GeoJob) (locations.List, error) {
	a := models.StaffProfile{ID: j.RunAs, Role: "admin", AuthVersion: j.AuthVersion}
	campaign, e := mediaAccess(ctx, tx, a, j.CampaignID, false)
	if e != nil {
		return locations.List{}, e
	}
	if campaign.RowStatus != 1 {
		return locations.List{}, services.ErrDeleted
	}
	l, e := locationList(ctx, tx, j.ListID)
	if e != nil {
		return l, e
	}
	if l.Deleted || !locationEligible(l, campaign) {
		return l, services.ErrForbidden
	}
	if l.Proof != j.Basis {
		return l, services.ErrConflict
	}
	return l, nil
}
func (r *Geocoding) Claim(ctx context.Context, cfg locations.GeoConfig) (locations.GeoWork, error) {
	out := locations.GeoWork{Queries: []locations.GeoQuery{}}
	tx, e := beginTrackedTx(recordaudit.WithSystem(ctx, "locations.geocoding.claim", 0), r.db, nil, nil, "geocoding.Claim")
	if e != nil {
		return out, e
	}
	defer tx.Rollback()
	j, e := scanGeoJob(tx.QueryRowContext(ctx, `SELECT `+geoJobColumns+` FROM locations.geocoding_jobs j WHERE state='queued' OR state='running' AND lease_until<clock_timestamp() OR state='cancelled' AND lease_until<clock_timestamp() AND lease_token IS NOT NULL ORDER BY coalesce(updated_at,created_at),id LIMIT 1 FOR UPDATE SKIP LOCKED`))
	if e == sql.ErrNoRows {
		return out, nil
	}
	if e != nil {
		return out, e
	}
	if e = geoWorkerIdentity(ctx, tx, j, "geocoding.claim"); e != nil {
		return out, e
	}
	if j.State == "running" || j.State == "cancelled" {
		_, e = tx.ExecContext(ctx, `UPDATE locations.geocoding_queries SET state='uncertain',message='Worker lease expired after reservation. Provider completion is unknown; explicit retry is required.' WHERE job_id=$1 AND state='inflight'`, j.ID)
		if e != nil {
			return out, e
		}
		state := "paused"
		if j.State == "cancelled" {
			state = "cancelled"
		}
		_, e = tx.ExecContext(ctx, `UPDATE locations.geocoding_jobs SET state=$2,message='Interrupted lookup retained as uncertain. No automatic paid repeat.',lease_token=NULL,lease_until=NULL WHERE id=$1`, j.ID, state)
		if e != nil {
			return out, e
		}
		return out, tx.Commit()
	}
	pause := func(message string) (locations.GeoWork, error) {
		_, err := tx.ExecContext(ctx, `UPDATE locations.geocoding_jobs SET state='paused',message=$2,lease_token=NULL,lease_until=NULL WHERE id=$1`, j.ID, message)
		if err != nil {
			return out, err
		}
		return out, tx.Commit()
	}
	if !cfg.Ready || cfg.Fingerprint != j.ConfigFingerprint {
		return pause("Geocoding configuration changed or became unavailable. Review settings before retrying")
	}
	if _, e = geoWorkerAccess(ctx, tx, j); e != nil {
		if e == services.ErrForbidden || e == services.ErrConflict || e == services.ErrDeleted || e == sql.ErrNoRows {
			return pause("Account, campaign, source or list changed. Review current inputs before continuing")
		}
		return out, e
	}
	if _, e = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(617230650)`); e != nil {
		return out, e
	}
	used, e := geocodingUsed(ctx, tx)
	if e != nil {
		return out, e
	}
	available := cfg.DailyLimit - used
	if available <= 0 {
		return pause("Daily UTC lookup reservation limit reached. Resume explicitly after reviewing the limit")
	}
	limit := min(available, locations.GeocodingBatchSize)
	rows, e := tx.QueryContext(ctx, `SELECT id,query_key,payload FROM locations.geocoding_queries WHERE job_id=$1 AND state='waiting' ORDER BY id LIMIT $2 FOR UPDATE`, j.ID, limit)
	if e != nil {
		return out, e
	}
	ids := []int64{}
	for rows.Next() {
		var q locations.GeoQuery
		var raw []byte
		if e = rows.Scan(&q.ID, &q.Key, &raw); e != nil {
			break
		}
		if e = json.Unmarshal(raw, &q.Address); e != nil {
			break
		}
		ids = append(ids, q.ID)
		out.Queries = append(out.Queries, q)
	}
	if e == nil {
		e = rows.Err()
	}
	rows.Close()
	if e != nil {
		return out, e
	}
	if len(ids) == 0 {
		_, e = tx.ExecContext(ctx, `UPDATE locations.geocoding_jobs SET state='review',message='Lookup requests finished. Review retained candidates before applying coordinates.',lease_token=NULL,lease_until=NULL WHERE id=$1`, j.ID)
		if e != nil {
			return out, e
		}
		return locations.GeoWork{}, tx.Commit()
	}
	token := make([]byte, 24)
	if _, e = rand.Read(token); e != nil {
		return out, e
	}
	j.Token = fmt.Sprintf("%x", token)
	_, e = tx.ExecContext(ctx, `UPDATE locations.geocoding_queries SET state='inflight',message='',attempts=attempts+1 WHERE id=ANY($1)`, pq.Array(ids))
	if e != nil {
		return out, e
	}
	attemptRows, e := tx.QueryContext(ctx, `INSERT INTO locations.geocoding_attempts(job_id,query_id,attempt,dispatch_token,requested_by)SELECT job_id,id,attempts,$2,$3 FROM locations.geocoding_queries WHERE id=ANY($1)RETURNING id,query_id`, pq.Array(ids), j.Token, j.RunAs)
	if e != nil {
		return out, e
	}
	attempts := map[int64]int64{}
	for attemptRows.Next() {
		var id, qid int64
		if e = attemptRows.Scan(&id, &qid); e != nil {
			break
		}
		attempts[qid] = id
	}
	if e == nil {
		e = attemptRows.Err()
	}
	attemptRows.Close()
	if e != nil {
		return out, e
	}
	for i := range out.Queries {
		out.Queries[i].AttemptID = attempts[out.Queries[i].ID]
	}
	_, e = tx.ExecContext(ctx, `UPDATE locations.geocoding_jobs SET state='running',lease_token=$2,lease_until=clock_timestamp()+interval '60 seconds',message='Lookup batch in progress; no coordinates are changed automatically.' WHERE id=$1`, j.ID, j.Token)
	if e != nil {
		return out, e
	}
	j.State = "running"
	out.Job = j
	return out, tx.Commit()
}
func (r *Geocoding) Alive(ctx context.Context, work locations.GeoWork) error {
	tx, e := r.db.BeginTx(ctx, nil)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	j, e := geoJob(ctx, tx, work.Job.CampaignID, work.Job.ID)
	if e != nil {
		return e
	}
	if j.State != "running" || j.Token != work.Job.Token {
		return services.ErrConflict
	}
	var alive bool
	if e = tx.QueryRowContext(ctx, `SELECT lease_until>clock_timestamp() FROM locations.geocoding_jobs WHERE id=$1`, j.ID).Scan(&alive); e != nil {
		return e
	}
	if !alive {
		return services.ErrConflict
	}
	_, e = geoWorkerAccess(ctx, tx, j)
	return e
}
func (r *Geocoding) Finish(ctx context.Context, work locations.GeoWork, answers []locations.GeoAnswer) error {
	tx, e := beginTrackedTx(recordaudit.WithSystem(ctx, "locations.geocoding.finish", work.Job.RunAs), r.db, nil, nil, "geocoding.finish")
	if e != nil {
		return e
	}
	defer tx.Rollback()
	var id int64
	if e = tx.QueryRowContext(ctx, `SELECT id FROM locations.geocoding_jobs WHERE id=$1 FOR UPDATE`, work.Job.ID).Scan(&id); e != nil {
		return e
	}
	j, e := geoJob(ctx, tx, work.Job.CampaignID, id)
	if e != nil {
		return e
	}
	if j.Token != work.Job.Token || !oneOfLocation(j.State, "running", "cancelled") {
		return services.ErrConflict
	}
	if e = geoWorkerIdentity(ctx, tx, j, "geocoding.finish"); e != nil {
		return e
	}
	resultByKey := map[string]locations.GeoAnswer{}
	valid := len(answers) == len(work.Queries)
	for _, a := range answers {
		if _, ok := resultByKey[a.Key]; ok {
			valid = false
		}
		resultByKey[a.Key] = a
	}
	payload := []map[string]any{}
	paused := false
	var retryAfter *time.Time
	for _, q := range work.Queries {
		a, ok := resultByKey[q.Key]
		if !valid || !ok {
			a = locations.GeoAnswer{Key: q.Key, Status: "uncertain", Message: "Result identities did not match the reserved lookup batch"}
		}
		if !oneOfLocation(a.Status, "matched", "no_match", "failed", "uncertain", "not_sent") {
			a.Status = "uncertain"
			a.Candidates = nil
			a.Message = "Provider completion was not confirmed"
		}
		if a.Status == "matched" {
			if len(a.Candidates) == 0 || len(a.Candidates) > 5 {
				a.Status = "uncertain"
				a.Candidates = nil
				a.Message = "Provider returned an invalid candidate set"
			}
			for index, candidate := range a.Candidates {
				a.Candidates[index].Partial = locations.CandidateNeedsReview(candidate)
				if locations.GeoResultIssue(candidate, q.Address.Country) != "" {
					a.Status = "uncertain"
					a.Candidates = nil
					a.Message = "Provider returned invalid retained coordinates"
					break
				}
			}
		}
		if a.Status == "not_sent" {
			a.Status = "failed"
		}
		if a.Status == "failed" || a.Status == "uncertain" || a.RetryAfter != nil {
			paused = true
		}
		if a.RetryAfter != nil && (retryAfter == nil || a.RetryAfter.After(*retryAfter)) {
			retryAfter = a.RetryAfter
		}
		if len(a.Message) > 1000 {
			a.Message = "Provider request requires review"
		}
		if a.Candidates == nil {
			a.Candidates = []locations.Candidate{}
		}
		payload = append(payload, map[string]any{"query_id": q.ID, "attempt_id": q.AttemptID, "status": a.Status, "message": a.Message, "candidates": a.Candidates, "payload": map[string]any{"address": q.Address, "query_key": q.Key, "body_digest": a.Digest, "policy": locations.GeocodingPolicy}})
	}
	_, e = tx.ExecContext(ctx, `WITH results AS(INSERT INTO locations.geocodes(campaign_id,list_id,point_id,basis,candidates,payload,provider,created_by,job_id,query_id,attempt_id) SELECT $2,$3,0,$4,x.candidates,x.payload,$5,$6,$7,x.query_id,x.attempt_id FROM jsonb_to_recordset($1::jsonb)x(query_id bigint,attempt_id bigint,candidates jsonb,payload jsonb)JOIN locations.geocoding_attempts attempt ON attempt.id=x.attempt_id AND attempt.query_id=x.query_id AND attempt.dispatch_token=$8 RETURNING id,query_id)UPDATE locations.geocoding_queries q SET geocode_id=results.id,state=x.status,message=x.message FROM results JOIN jsonb_to_recordset($1::jsonb)x(query_id bigint,status text,message text)ON x.query_id=results.query_id WHERE q.id=results.query_id AND q.job_id=$7 AND q.state='inflight'`, string(locations.JSON(payload)), j.CampaignID, j.ListID, j.Basis, j.Provider, j.RunAs, j.ID, j.Token)
	if e != nil {
		return e
	}
	state, message := "queued", "Waiting for the next bounded lookup batch"
	if j.State == "cancelled" {
		state = "cancelled"
		message = "Cancelled. Any observed in-flight results remain evidence and cannot be applied from this batch."
	} else if paused {
		state = "paused"
		message = "Some provider requests need review. Successful results are retained; retries are explicit."
	} else {
		var remaining int
		if e = tx.QueryRowContext(ctx, `SELECT count(*) FROM locations.geocoding_queries WHERE job_id=$1 AND state='waiting'`, j.ID).Scan(&remaining); e != nil {
			return e
		}
		if remaining == 0 {
			state = "review"
			message = "Lookup complete. Review and explicitly choose coordinates before applying."
		}
	}
	_, e = tx.ExecContext(ctx, `UPDATE locations.geocoding_jobs SET state=$2,message=$3,lease_token=NULL,lease_until=NULL,retry_after=$4 WHERE id=$1`, j.ID, state, message, retryAfter)
	if e != nil {
		return e
	}
	return tx.Commit()
}
