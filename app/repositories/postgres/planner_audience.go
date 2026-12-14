package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"github.com/lib/pq"
	"gohst/app/models"
	"gohst/app/planner"
	"math"
	"strconv"
)

func plannerAudience(ctx context.Context, tx *sql.Tx, s *planner.Snapshot) error {
	c := s.Criteria
	var snapshot sql.NullInt64
	if e := tx.QueryRowContext(ctx, `SELECT snapshot_id FROM grid_source.import`).Scan(&snapshot); e != nil && e != sql.ErrNoRows {
		return e
	}
	s.AudienceSnapshot = snapshot.Int64
	s.AudienceID = c.DemographicID
	s.AudienceRatingsBy = c.RatingsBy
	s.AudienceRatingsRange = c.RatingsRange
	var envelope map[string]json.RawMessage
	json.Unmarshal(s.CampaignInput, &envelope)
	values := mediaValues(envelope["source"])
	if s.AudienceRatingsBy == 0 {
		s.AudienceRatingsBy, _ = strconv.Atoi(values["geopathRatingsBy"])
	}
	if s.AudienceRatingsBy == 0 {
		s.AudienceRatingsBy = 1
	}
	if s.AudienceRatingsRange == 0 {
		s.AudienceRatingsRange, _ = strconv.Atoi(values["geopathRange"])
	}
	if s.AudienceRatingsRange == 0 {
		s.AudienceRatingsRange = 1
	}
	if s.AudienceID == 0 && snapshot.Valid {
		e := tx.QueryRowContext(ctx, `SELECT (data->>'demoId')::bigint FROM grid_source.source WHERE snapshot_id=$1 AND source_table='proposal_tab' AND (data->>'proposalId')::bigint=$2 ORDER BY source_id LIMIT 1`, snapshot.Int64, s.Campaign.ID).Scan(&s.AudienceID)
		if e != nil && e != sql.ErrNoRows {
			return e
		}
	}
	if s.AudienceID > 0 {
		if !snapshot.Valid {
			return plannerProblem("Import audience observations before selecting a demographic.")
		}
		var valid bool
		if e := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM grid_source.source WHERE snapshot_id=$1 AND source_table='geopath_demo_category' AND source_id=$2 AND data->>'rowStatus'='1')`, snapshot.Int64, s.AudienceID).Scan(&valid); e != nil {
			return e
		}
		if !valid {
			return plannerProblem("The chosen demographic is missing or inactive in the captured audience catalog.")
		}
	} else if c.RequireDemographic {
		return plannerProblem("Choose an imported demographic before requiring a matching audience observation.")
	}
	ids := []int64{}
	for _, b := range s.Candidates {
		ids = append(ids, b.Board.ID)
	}
	type audience struct {
		data       []byte
		duplicates int
	}
	matched := map[int64]audience{}
	if s.AudienceID > 0 {
		rows, e := tx.QueryContext(ctx, `SELECT DISTINCT ON((data->>'billboardId')::bigint) (data->>'billboardId')::bigint,data,count(*)OVER(PARTITION BY(data->>'billboardId')::bigint) FROM grid_source.source WHERE snapshot_id=$1 AND source_table='billboard_tab_data' AND (data->>'billboardId')::bigint=ANY($2) AND (data->>'demoId')::bigint=$3 AND data->>'rowStatus'='1' AND (data->>'geopathRatingsBy')::integer=$4 AND (data->>'geopathRange')::integer=$5 ORDER BY (data->>'billboardId')::bigint,source_id DESC`, snapshot.Int64, pq.Array(ids), s.AudienceID, s.AudienceRatingsBy, s.AudienceRatingsRange)
		if e != nil {
			return e
		}
		for rows.Next() {
			var id int64
			var a audience
			if e = rows.Scan(&id, &a.data, &a.duplicates); e != nil {
				rows.Close()
				return e
			}
			matched[id] = a
		}
		e = rows.Err()
		rows.Close()
		if e != nil {
			return e
		}
	}
	rawBoards := map[int64][]byte{}
	rows, e := tx.QueryContext(ctx, `SELECT source_id,data FROM inventory.effective WHERE snapshot_id=$1 AND source_table='billboard' AND source_id=ANY($2)`, s.SourceID, pq.Array(ids))
	if e != nil {
		return e
	}
	for rows.Next() {
		var id int64
		var raw []byte
		if e = rows.Scan(&id, &raw); e != nil {
			rows.Close()
			return e
		}
		rawBoards[id] = raw
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		return e
	}
	duplicates := 0
	for i := range s.Candidates {
		b := &s.Candidates[i]
		a, ok := matched[b.Board.ID]
		if ok {
			v := mediaValues(a.data)
			b.Impressions = plannerAudienceNumber(v["total"])
			b.Reach = plannerAudienceNumber(v["reach"])
			b.AudienceSource = "demographic"
			b.AudienceFingerprint = planner.Hash(json.RawMessage(a.data))
			if a.duplicates > 1 {
				duplicates++
			}
			continue
		}
		v := mediaValues(rawBoards[b.Board.ID])
		b.AudienceSource = "inventory"
		if s.AudienceID > 0 {
			b.Impressions = nil
			b.AudienceSource = "unknown"
		}
		if b.Impressions == nil {
			if n := plannerAudienceNumber(v["tab18Plus"]); n != nil && *n > 0 {
				b.Impressions = n
				b.Reach = plannerAudienceNumber(v["tab18PlusReach"])
				b.AudienceSource = "generic_18plus"
			} else if n := plannerAudienceNumber(v["dailyEffectiveCirculation"]); n != nil && *n > 0 {
				impressions := *n * 28
				b.Impressions = &impressions
				b.AudienceSource = "estimated_dec_28_days"
			} else {
				b.AudienceSource = "unknown"
			}
		}
	}
	if duplicates > 0 {
		s.Warnings = append(s.Warnings, "Duplicate demographic observations were found; the highest original source ID was selected deterministically and fingerprinted.")
	}
	return nil
}
func plannerAudienceNumber(raw string) *float64 {
	if raw == "" {
		return nil
	}
	v, e := strconv.ParseFloat(raw, 64)
	if e != nil || v < 0 || math.IsNaN(v) || math.IsInf(v, 0) {
		return nil
	}
	return &v
}
func plannerDemographics(ctx context.Context, tx *sql.Tx) ([]models.FlightOption, error) {
	out := []models.FlightOption{}
	rows, e := tx.QueryContext(ctx, `SELECT source_id,coalesce(data->>'title','') FROM grid_source.source r JOIN grid_source.import s ON s.snapshot_id=r.snapshot_id WHERE source_table='geopath_demo_category' AND data->>'rowStatus'='1' AND data->>'isCommon'='1' ORDER BY nullif(data->>'demoNo','')::numeric,source_id LIMIT 60`)
	if e != nil {
		return out, e
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var label string
		if e = rows.Scan(&id, &label); e != nil {
			return out, e
		}
		out = append(out, models.FlightOption{Value: strconv.FormatInt(id, 10), Label: label})
	}
	return out, rows.Err()
}
