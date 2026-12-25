package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"github.com/lib/pq"
	"gohst/app/models"
	"gohst/app/planner"
	"gohst/app/purchases"
	"gohst/app/recordaudit"
	"gohst/app/services"
	"strconv"
	"strings"
	"time"
)

type Planner struct{ db *sql.DB }

func NewPlanner(db *sql.DB) *Planner { return &Planner{db} }

const plannerRunColumns = `j.id,j.campaign_id,j.actor_id,j.auth_version,concat_ws(' ',u.firstname,u.lastname),j.state,j.progress,j.attempts,j.error,j.created_at,j.finished_at,j.criteria,j.fingerprint,j.summary,j.payload,coalesce(j.lease_token,''),j.is_deleted,coalesce(j.retry_of,0)`

func scanPlanner(row scanner) (planner.Run, error) {
	var r planner.Run
	var criteria, summary []byte
	e := row.Scan(&r.ID, &r.CampaignID, &r.ActorID, &r.AuthVersion, &r.Actor, &r.State, &r.Progress, &r.Attempts, &r.Error, &r.CreatedAt, &r.FinishedAt, &criteria, &r.Fingerprint, &summary, &r.Payload, &r.LeaseToken, &r.Archived, &r.RetryOf)
	if e == nil {
		e = json.Unmarshal(criteria, &r.Criteria)
	}
	if e == nil {
		e = json.Unmarshal(summary, &r.Summary)
	}
	return r, e
}
func plannerRun(ctx context.Context, tx *sql.Tx, campaign, id int64) (planner.Run, error) {
	return scanPlanner(tx.QueryRowContext(ctx, `SELECT `+plannerRunColumns+` FROM planner.runs j JOIN users u ON u.id=j.actor_id WHERE j.campaign_id=$1 AND j.id=$2`, campaign, id))
}
func plannerRunSummary(ctx context.Context, tx *sql.Tx, campaign, id int64) (planner.Run, error) {
	columns := strings.Replace(plannerRunColumns, "j.payload,", "'{}'::jsonb,", 1)
	return scanPlanner(tx.QueryRowContext(ctx, `SELECT `+columns+` FROM planner.runs j JOIN users u ON u.id=j.actor_id WHERE j.campaign_id=$1 AND j.id=$2`, campaign, id))
}
func (r *Planner) Page(ctx context.Context, a models.StaffProfile, c int64, page int) (planner.Page, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	out := planner.Page{Runs: []planner.Run{}, Markets: []models.FlightOption{}, Page: page}
	tx, e := beginTrackedTx(ctx, r.db, nil, a, "planner.Page")
	if e != nil {
		return out, e
	}
	defer tx.Rollback()
	out.Campaign, e = mediaAccess(ctx, tx, a, c, false)
	if e != nil {
		return out, e
	}
	out.Defaults = defaultPlannerCriteria(out.Campaign)
	out.Demographics, e = plannerDemographics(ctx, tx)
	if e != nil {
		return out, e
	}
	var saved []byte
	if e = tx.QueryRowContext(ctx, `SELECT r.data FROM campaign.effective r JOIN legacy.current_snapshot cs ON cs.snapshot_id=r.snapshot_id WHERE r.source_table='proposal' AND r.source_id=$1`, c).Scan(&saved); e != nil {
		return out, e
	}
	defaults := mediaValues(saved)
	if radius, err := strconv.ParseFloat(defaults["locationRadius1"], 64); err == nil && radius >= 0 && radius <= 500 {
		out.Defaults.RadiusMiles = radius
	}
	units := 0
	for _, key := range []string{"numBB10", "numBB50", "numBB75", "numBB100"} {
		n, _ := strconv.Atoi(defaults[key])
		if n > 0 {
			units += n
		}
	}
	if units > 0 && units <= 250 {
		out.Defaults.Units = units
	}
	for i, pair := range []struct{ radius, count string }{{"locationRadius1", "numBB10"}, {"locationRadius2", "numBB50"}, {"locationRadius3", "numBB75"}, {"", "numBB100"}} {
		n, _ := strconv.Atoi(defaults[pair.count])
		radius, _ := strconv.ParseFloat(defaults[pair.radius], 64)
		if i == 3 {
			radius = 100
		}
		if n > 0 && radius > 0 {
			out.Defaults.Tiers = append(out.Defaults.Tiers, planner.ProximityTier{Label: []string{"Close", "Near", "Medium", "Wide"}[i], RadiusMiles: radius, Units: n})
		}
	}

	if defaults["coverageTypeId"] == "2" {
		out.Defaults.ZIPs = strings.FieldsFunc(defaults["zipCodes"], func(r rune) bool { return r == ',' || r == ';' || r == '|' || r == ' ' || r == '\n' || r == '\t' })
		out.Defaults.Counties = strings.FieldsFunc(defaults["counties"], func(r rune) bool { return r == ',' || r == ';' || r == '|' || r == '\n' })
	}

	if e = tx.QueryRowContext(ctx, `SELECT count(*) FROM planner.runs WHERE campaign_id=$1 AND NOT is_deleted`, c).Scan(&out.Total); e != nil {
		return out, e
	}
	cols := strings.Replace(plannerRunColumns, "j.payload,", "'{}'::jsonb,", 1)
	rows, e := tx.QueryContext(ctx, `SELECT `+cols+` FROM planner.runs j JOIN users u ON u.id=j.actor_id WHERE j.campaign_id=$1 AND NOT j.is_deleted ORDER BY j.id DESC LIMIT 20 OFFSET $2`, c, (page-1)*20)
	if e != nil {
		return out, e
	}
	for rows.Next() {
		v, err := scanPlanner(rows)
		if err != nil {
			e = err
			break
		}
		out.Runs = append(out.Runs, v)
	}
	if e == nil {
		e = rows.Err()
	}
	rows.Close()
	if e != nil {
		return out, e
	}
	rows, e = tx.QueryContext(ctx, `SELECT DISTINCT m.market_id,coalesce(mk.short_name,mk.name,'Market '||m.market_id::text) FROM readmodel.effective_campaign_markets m JOIN legacy.current_snapshot cs ON cs.snapshot_id=m.snapshot_id LEFT JOIN readmodel.markets mk ON mk.snapshot_id=m.snapshot_id AND mk.id=m.market_id WHERE m.campaign_id=$1 ORDER BY 2,1`, c)
	if e != nil {
		return out, e
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var name string
		if e = rows.Scan(&id, &name); e != nil {
			return out, e
		}
		out.Markets = append(out.Markets, models.FlightOption{Value: strconv.FormatInt(id, 10), Label: name})
	}
	return out, rows.Err()
}
func (r *Planner) enqueue(ctx context.Context, a models.StaffProfile, c int64, input planner.Request) (planner.Run, error) {
	out := planner.Run{}
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	tx, e := beginTrackedTx(ctx, r.db, &sql.TxOptions{Isolation: sql.LevelRepeatableRead}, a, "planner.Enqueue")
	if e != nil {
		return out, e
	}
	defer tx.Rollback()
	if _, e = mediaAccess(ctx, tx, a, c, true); e != nil {
		return out, e
	}
	hash := planner.Hash(struct {
		Criteria planner.Criteria
		Retry    int64
	}{input.Criteria, input.RetryOf})
	var id int64
	var previous string
	e = tx.QueryRowContext(ctx, `SELECT id,request_hash FROM planner.runs WHERE campaign_id=$1 AND actor_id=$2 AND request_key=$3`, c, a.ID, input.RequestKey).Scan(&id, &previous)
	if e == nil {
		if hash != previous {
			return out, services.ErrConflict
		}
		return plannerRun(ctx, tx, c, id)
	}
	if e != sql.ErrNoRows {
		return out, e
	}
	var snapshot planner.Snapshot
	if input.RetryOf > 0 {
		old, err := plannerRun(ctx, tx, c, input.RetryOf)
		if err != nil {
			return out, err
		}
		if old.State != "failed" && old.State != "cancelled" {
			return out, services.ErrConflict
		}
		if e = json.Unmarshal(old.Payload, &snapshot); e != nil {
			return out, e
		}
		if snapshot.PurchaseHistoryVersion < purchases.PolicyVersion {
			return out, plannerProblem("Create a fresh run: this immutable input predates the corrected purchase-history policy.")
		}
		if snapshot.QuotePolicyVersion < planner.QuotePolicyVersion {
			return out, plannerProblem("Create a new planning run: this immutable input predates hidden/draft quote, vendor-decline and reference-inventory checks.")
		}
		input.Criteria = snapshot.Criteria
	} else {
		snapshot, e = plannerInput(ctx, tx, a, c, input.Criteria)
		if e != nil {
			return out, e
		}
	}
	payload, e := json.Marshal(snapshot)
	if e != nil {
		return out, e
	}
	criteria, _ := json.Marshal(snapshot.Criteria)
	e = tx.QueryRowContext(ctx, `INSERT INTO planner.runs(campaign_id,actor_id,auth_version,request_key,request_hash,criteria,payload,fingerprint,retry_of)VALUES($1,$2,$3,$4,$5,$6,$7,$8,nullif($9,0))RETURNING id`, c, a.ID, a.AuthVersion, input.RequestKey, hash, string(criteria), string(payload), snapshot.Fingerprint, input.RetryOf).Scan(&id)
	if e != nil {
		return out, e
	}
	out, e = plannerRun(ctx, tx, c, id)
	if e != nil {
		return out, e
	}
	return out, tx.Commit()
}
func (r *Planner) Job(ctx context.Context, a models.StaffProfile, c, id int64) (planner.Run, error) {
	tx, e := beginTrackedTx(ctx, r.db, nil, a, "planner.Job")
	if e != nil {
		return planner.Run{}, e
	}
	defer tx.Rollback()
	if _, e = mediaAccess(ctx, tx, a, c, false); e != nil {
		return planner.Run{}, e
	}
	return plannerRunSummary(ctx, tx, c, id)
}
func (r *Planner) Cancel(ctx context.Context, a models.StaffProfile, c, id int64, archive bool) error {
	tx, e := beginTrackedTx(ctx, r.db, nil, a, "planner.Cancel")
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if _, e = mediaAccess(ctx, tx, a, c, false); e != nil {
		return e
	}
	sql := `UPDATE planner.runs SET state='cancelled',finished_at=clock_timestamp(),lease_token=NULL,lease_until=NULL WHERE campaign_id=$1 AND id=$2 AND state IN('queued','running')`
	if archive {
		sql = `UPDATE planner.runs SET is_deleted=true WHERE campaign_id=$1 AND id=$2 AND state IN('ready','failed','cancelled') AND NOT is_deleted`
	}
	result, e := tx.ExecContext(ctx, sql, c, id)
	if e != nil {
		return e
	}
	n, _ := result.RowsAffected()
	if n != 1 {
		return services.ErrConflict
	}
	return tx.Commit()
}
func (r *Planner) Claim(ctx context.Context, token string) (planner.Run, error) {
	tx, e := beginTrackedTx(ctx, r.db, nil, nil, "planner.Claim")
	if e != nil {
		return planner.Run{}, e
	}
	defer tx.Rollback()
	var id int64
	e = tx.QueryRowContext(ctx, `SELECT id FROM planner.runs WHERE NOT is_deleted AND(state='queued' OR state='running' AND lease_until<clock_timestamp())ORDER BY id FOR UPDATE SKIP LOCKED LIMIT 1`).Scan(&id)
	if e != nil {
		return planner.Run{}, e
	}
	if _, e = tx.ExecContext(ctx, `UPDATE planner.runs SET state=CASE WHEN attempts>=3 THEN 'failed' ELSE 'running' END,error=CASE WHEN attempts>=3 THEN 'The worker stopped repeatedly. Retry this frozen input.' ELSE '' END,finished_at=CASE WHEN attempts>=3 THEN clock_timestamp() END,progress=5,lease_token=$2,lease_until=clock_timestamp()+interval '5 minutes',attempts=attempts+1 WHERE id=$1`, id, token); e != nil {
		return planner.Run{}, e
	}
	job, e := scanPlanner(tx.QueryRowContext(ctx, `SELECT `+plannerRunColumns+` FROM planner.runs j JOIN users u ON u.id=j.actor_id WHERE j.id=$1`, id))
	if e != nil {
		return job, e
	}
	return job, tx.Commit()
}
func (r *Planner) Alive(ctx context.Context, j planner.Run) error {
	var alive bool
	e := r.db.QueryRowContext(ctx, `SELECT j.state='running' AND j.lease_token=$2 AND j.lease_until>clock_timestamp() AND NOT j.is_deleted AND u.active AND u.auth_version=j.auth_version AND r.name='admin' AND EXISTS(SELECT 1 FROM readmodel.effective_campaigns p JOIN legacy.current_snapshot cs ON cs.snapshot_id=p.snapshot_id WHERE p.id=j.campaign_id AND p.row_status=1) FROM planner.runs j JOIN users u ON u.id=j.actor_id JOIN roles r ON r.id=u.role_id WHERE j.id=$1`, j.ID, j.LeaseToken).Scan(&alive)
	if e != nil {
		return e
	}
	if !alive {
		return services.ErrConflict
	}
	return nil
}
func (r *Planner) Finish(ctx context.Context, j planner.Run, summary planner.Summary, cards []planner.Candidate, message string) error {
	ctx = recordaudit.WithSystem(ctx, "planner.worker", j.ActorID)
	tx, e := beginTrackedTx(ctx, r.db, nil, nil, "planner.Finish")
	if e != nil {
		return e
	}
	defer tx.Rollback()
	var state string
	e = tx.QueryRowContext(ctx, `SELECT state FROM planner.runs WHERE id=$1 AND lease_token=$2 AND lease_until>clock_timestamp()FOR UPDATE`, j.ID, j.LeaseToken).Scan(&state)
	if e != nil {
		return e
	}
	if state != "running" {
		return services.ErrConflict
	}
	var valid bool
	e = tx.QueryRowContext(ctx, `SELECT u.active AND u.auth_version=$2 AND r.name='admin' FROM users u JOIN roles r ON r.id=u.role_id WHERE u.id=$1 FOR SHARE OF u`, j.ActorID, j.AuthVersion).Scan(&valid)
	if e != nil {
		return e
	}
	if !valid {
		message = "The requesting account is no longer authorized."
	}
	if message == "" {
		statement, err := tx.PrepareContext(ctx, pq.CopyInSchema("planner", "cards", "run_id", "board_id", "market_id", "vendor_id", "rank", "score", "eligible", "recommended", "current", "data"))
		if err != nil {
			return err
		}
		defer statement.Close()
		for i, b := range cards {
			raw, err := json.Marshal(b)
			if err != nil {
				return err
			}
			rank := 100000 + i
			if b.PriorityRank > 0 {
				rank = b.PriorityRank
			}
			var score any
			if b.Ranked != nil {
				rank = b.Ranked.Rank
				score = b.Ranked.Score
			}
			if _, e = statement.ExecContext(ctx, j.ID, b.Board.ID, b.Board.MarketID, b.Board.VendorID, rank, score, b.Eligible, b.Recommended, b.Current, string(raw)); e != nil {
				return e
			}
		}
		if _, e = statement.ExecContext(ctx); e != nil {
			return e
		}
		if e = statement.Close(); e != nil {
			return e
		}
	}
	raw, _ := json.Marshal(summary)
	terminal := "ready"
	if message != "" {
		terminal = "failed"
	}
	_, e = tx.ExecContext(ctx, `UPDATE planner.runs SET state=$3,summary=$4,error=$5,progress=100,finished_at=clock_timestamp(),lease_token=NULL,lease_until=NULL WHERE id=$1 AND lease_token=$2 AND state='running'`, j.ID, j.LeaseToken, terminal, string(raw), message)
	if e != nil {
		return e
	}
	return tx.Commit()
}

func (r *Planner) Map(ctx context.Context, a models.StaffProfile, c, id int64, variant string) (models.CampaignMapData, error) {
	v, e := r.MapWorkbench(ctx, a, c, id, variant)
	if e != nil {
		return models.CampaignMapData{}, e
	}
	out := models.CampaignMapData{Fingerprint: v.Fingerprint, Radius: v.Radius, ProximityRadii: v.ProximityRadii, Points: []models.CampaignMapPoint{}}
	for _, b := range v.Boards {
		if !b.Candidate || !planner.MapCoordinates(b) {
			continue
		}
		rank := "–"
		if b.Rank != nil {
			rank = strconv.Itoa(*b.Rank)
		}
		out.Points = append(out.Points, models.CampaignMapPoint{Kind: "board", ID: b.ID, Pin: rank, Label: b.Number, Address: b.Name, Market: b.Market, Vendor: b.Vendor, Digital: b.Digital, Selected: b.Recommended, Latitude: *b.Latitude, Longitude: *b.Longitude, Planning: true})
	}
	for i, a := range v.Anchors {
		out.Points = append(out.Points, models.CampaignMapPoint{Kind: "target", ID: int64(i + 1), Pin: fmt.Sprintf("A%d", i+1), Label: a.Name, Latitude: a.Latitude, Longitude: a.Longitude, Planning: true})
	}
	return out, nil
}

func (r *Planner) Baseline(ctx context.Context, a models.StaffProfile, c, id int64) ([]planner.BaselineEntry, error) {
	out := []planner.BaselineEntry{}
	tx, e := beginTrackedTx(ctx, r.db, nil, a, "planner.Baseline")
	if e != nil {
		return out, e
	}
	defer tx.Rollback()
	if _, e = mediaAccess(ctx, tx, a, c, false); e != nil {
		return out, e
	}
	job, e := plannerRunSummary(ctx, tx, c, id)
	if e != nil {
		return out, e
	}
	if job.State != "ready" {
		return out, services.ErrConflict
	}
	rows, e := tx.QueryContext(ctx, `SELECT x.id,x.unit_id,x.status,coalesce(b.data->'board'->>'number',u.unit_number,x.unit_id::text),coalesce(b.data->'board'->>'name',u.name,''),coalesce(b.eligible,false),coalesce(nullif(b.data->>'reason',''),CASE WHEN b.board_id IS NULL THEN 'No active, non-excluded quoted candidate was captured for this board.' ELSE '' END) FROM planner.runs j CROSS JOIN LATERAL jsonb_to_recordset(j.payload->'current')AS x(id bigint,unit_id bigint,status integer)LEFT JOIN planner.cards b ON b.run_id=j.id AND b.board_id=x.unit_id LEFT JOIN readmodel.inventory u ON u.snapshot_id=(j.payload->>'source_id')::bigint AND u.id=x.unit_id WHERE j.id=$1 ORDER BY x.id LIMIT 2000`, id)
	if e != nil {
		return out, e
	}
	defer rows.Close()
	for rows.Next() {
		var b planner.BaselineEntry
		if e = rows.Scan(&b.EntryID, &b.BoardID, &b.Status, &b.Number, &b.Name, &b.Eligible, &b.Reason); e != nil {
			return out, e
		}
		out = append(out, b)
	}
	return out, rows.Err()
}
