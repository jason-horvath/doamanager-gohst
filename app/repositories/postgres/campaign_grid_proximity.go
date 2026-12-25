package postgres

import (
	"context"
	"database/sql"
	"fmt"
	"gohst/app/grid"
	"gohst/app/proximity"
	"strconv"
	"strings"
)

func gridProximity(ctx context.Context, tx *sql.Tx, c int64, s *grid.Sheet, fields []grid.LayoutField) error {
	needed := false
	for _, f := range fields {
		if strings.HasPrefix(f.Key, "closestLocation") || f.Key == "distanceToClosestLocation" || f.Key == "locationsInRange" {
			needed = true
		}
	}
	if !needed {
		return nil
	}
	campaign, e := flightCampaign(ctx, tx, c, false)
	if e != nil {
		return e
	}
	scope, e := targetScopeTx(ctx, tx, campaign, "grid")
	if e != nil {
		return e
	}
	var radius sql.NullFloat64
	if e = tx.QueryRowContext(ctx, `SELECT nullif(content->>'locationRadius1','')::numeric FROM campaign.briefs WHERE campaign_id=$1`, c).Scan(&radius); e != nil {
		return e
	}
	idx := map[string]int{}
	for i, h := range s.Headers {
		idx[h] = i
	}
	latidx, latok := idx["Latitude"]
	lonidx, lonok := idx["Longitude"]
	if !latok || !lonok {
		return nil
	}
	points := []proximity.InputPoint{}
	for i, row := range s.Rows {
		lat, e1 := strconv.ParseFloat(row[latidx], 64)
		lon, e2 := strconv.ParseFloat(row[lonidx], 64)
		if e1 == nil && e2 == nil && proximity.Valid(proximity.Point{Latitude: lat, Longitude: lon}) {
			points = append(points, proximity.InputPoint{ID: int64(i), Latitude: lat, Longitude: lon})
		}
	}
	// Nearest labels and all matching names are looked up in batches on the server.
	matches, e := lookupProximityTx(ctx, tx, "grid", scope, points, 0, false)
	if e != nil {
		return e
	}
	ranges := map[int64]string{}
	if radius.Valid && radius.Float64 > 0 {
		ranges, e = proximityNamesTx(ctx, tx, "grid", scope, points, radius.Float64)
		if e != nil {
			return e
		}
	}
	for i, row := range s.Rows {
		set := func(h, v string) {
			if col, ok := idx[h]; ok {
				row[col] = v
			}
		}
		// Clear stale supplied values when coordinates or linked targets are absent.
		for _, h := range []string{"Distance to Closest Location", "Closest Location", "Closest Location Full", "Closest Location with Address", "Closest Location #", "Closest Location and Distance", "Locations In Range"} {
			set(h, "")
		}
		m := matches[int64(i)]
		if m.Miles != nil {
			display := strings.TrimSpace(m.Name)
			full, withAddress := m.Address, m.Address
			if display != "" {
				full = display
				withAddress = display
				if m.Address != "" {
					full += ": " + m.Address
					withAddress += ", " + m.Address
				}
			} else {
				display = m.Address
			}
			set("Distance to Closest Location", fmt.Sprintf("%.1f", *m.Miles))
			set("Closest Location", display)
			set("Closest Location Full", fmt.Sprintf("%.2f miles from %s", *m.Miles, full))
			set("Closest Location with Address", withAddress)
			set("Closest Location #", m.Number)
			set("Closest Location and Distance", fmt.Sprintf("%.2f miles from %s", *m.Miles, display))
		}
		set("Locations In Range", ranges[int64(i)])
	}
	return nil
}
