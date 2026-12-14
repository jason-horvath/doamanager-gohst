package postgres

import (
	"context"
	"encoding/json"
	"github.com/lib/pq"
	"gohst/app/models"
	"gohst/app/services"
	"math/big"
	"sort"
	"strings"
	"time"
)

// Rate matching validates the entire selection before a single bulk write.
// Assignment and native Media edits serialize under the same campaign command
// lock. The source snapshot is immutable; effective Media may include overlays.
func (r *Flights) SyncRates(ctx context.Context, campaign, flight, actor int64, c models.FlightRateChange) ([]models.FlightRecord, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	tx, e := beginTrackedTx(ctx, r.db, nil, actor, "campaign_flight_rates.go.SyncRates")
	if e != nil {
		return nil, e
	}
	defer tx.Rollback()
	if _, e = flightCampaign(ctx, tx, campaign, true); e != nil {
		return nil, e
	}
	parent, e := readFlight(ctx, tx, campaign, "flight", flight)
	if e != nil {
		return nil, e
	}
	if parent.Deleted || parent.Value("isBillable") != "1" {
		return nil, flightProblem("Match rates is available for active billable flights.")
	}
	sort.Slice(c.Assignments, func(i, j int) bool { return c.Assignments[i].ID < c.Assignments[j].ID })
	ids := []int64{}
	for _, v := range c.Assignments {
		ids = append(ids, v.ID)
	}
	columns := "a." + strings.ReplaceAll(flightColumns, ",", ",a.")
	rows, e := tx.QueryContext(ctx, "SELECT "+columns+` FROM flights.records a JOIN flights.records cr ON cr.kind='creative' AND cr.id=a.creative_id AND cr.flight_id=a.flight_id AND cr.campaign_id=a.campaign_id AND NOT cr.is_deleted WHERE a.kind='assignment' AND a.campaign_id=$1 AND a.flight_id=$2 AND NOT a.is_deleted AND a.id=ANY($3) ORDER BY a.id`, campaign, flight, pq.Array(ids))
	if e != nil {
		return nil, e
	}
	old := map[int64]models.FlightRecord{}
	boards := []int64{}
	for rows.Next() {
		v, err := flightRecord(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		old[v.ID] = v
		boards = append(boards, v.Int("billboardId"))
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		return nil, e
	}
	if len(old) != len(ids) {
		return nil, services.ErrConflict
	}
	for _, v := range c.Assignments {
		if old[v.ID].Revision != v.Revision {
			return nil, services.ErrConflict
		}
	}
	type mediaRate struct {
		id             int64
		client, vendor string
	}
	sources := map[int64][]mediaRate{}
	rows, e = tx.QueryContext(ctx, `SELECT m.unit_id,m.id,coalesce(m.client_rate,0)::text,coalesce(m.vendor_quote,0)::text FROM readmodel.effective_campaign_media m JOIN legacy.current_snapshot s ON s.snapshot_id=m.snapshot_id WHERE m.campaign_id=$1 AND m.unit_id=ANY($2) AND m.status=1 AND m.row_status=1 ORDER BY m.id`, campaign, pq.Array(boards))
	if e != nil {
		return nil, e
	}
	for rows.Next() {
		var board int64
		var v mediaRate
		if e = rows.Scan(&board, &v.id, &v.client, &v.vendor); e != nil {
			rows.Close()
			return nil, e
		}
		sources[board] = append(sources[board], v)
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		return nil, e
	}
	equal := func(a, b string) bool {
		x, ok := new(big.Rat).SetString(a)
		if !ok {
			return false
		}
		y, ok := new(big.Rat).SetString(b)
		return ok && x.Cmp(y) == 0
	}
	type update struct {
		ID       int64           `json:"id"`
		Data     json.RawMessage `json:"data"`
		Previous json.RawMessage `json:"previous_data"`
	}
	plan := []update{}
	for _, v := range c.Assignments {
		a := old[v.ID]
		candidates := sources[a.Int("billboardId")]
		if source := a.Int("proposalBillboardId"); source > 0 {
			matched := []mediaRate{}
			for _, m := range candidates {
				if m.id == source {
					matched = append(matched, m)
				}
			}
			candidates = matched
		}
		if len(candidates) != 1 {
			return nil, flightProblem("A selected assignment has no unique active Media rate. Resolve its Media entry before matching rates.")
		}
		m := candidates[0]
		if equal(a.Value("periodCost"), m.client) && equal(a.Value("vendorPeriodCost"), m.vendor) {
			continue
		}
		var data map[string]json.RawMessage
		if e = json.Unmarshal(a.Data, &data); e != nil {
			return nil, e
		}
		data["periodCost"], _ = json.Marshal(m.client)
		data["vendorPeriodCost"], _ = json.Marshal(m.vendor)
		encoded, _ := json.Marshal(data)
		plan = append(plan, update{a.ID, encoded, a.Data})
	}
	if len(plan) > 0 {
		payload, _ := json.Marshal(plan)
		rows, e = tx.QueryContext(ctx, `WITH input AS(SELECT * FROM jsonb_to_recordset($1::jsonb) AS x(id bigint,data jsonb,previous_data jsonb)),
 updated AS(UPDATE flights.records r SET data=i.data,revision=r.revision+1,updated_at=clock_timestamp(),updated_by=$3 FROM input i WHERE r.kind='assignment' AND r.id=i.id AND r.campaign_id=$2 RETURNING r.*,i.previous_data),
 audits AS(INSERT INTO flights.audit(campaign_id,kind,record_id,revision,action,actor_id,before_state,after_state)
 SELECT campaign_id,kind,id,revision,'matched_media_rates',$3,jsonb_build_object('data',previous_data,'deleted',false),jsonb_build_object('data',data,'deleted',false) FROM updated RETURNING id,campaign_id),
 intents AS(INSERT INTO flights.integration_intents(audit_id,campaign_id) SELECT id,campaign_id FROM audits)
 SELECT `+flightColumns+` FROM updated ORDER BY id`, string(payload), campaign, actor)
		if e != nil {
			return nil, e
		}
		for rows.Next() {
			v, err := flightRecord(rows)
			if err != nil {
				rows.Close()
				return nil, err
			}
			old[v.ID] = v
		}
		e = rows.Err()
		rows.Close()
		if e != nil {
			return nil, e
		}
	}
	out := make([]models.FlightRecord, 0, len(ids))
	for _, id := range ids {
		out = append(out, old[id])
	}
	return out, tx.Commit()
}
