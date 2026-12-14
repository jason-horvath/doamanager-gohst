package postgres

import (
	"context"
	"database/sql"
	"fmt"
	"gohst/app/grid"
	"math"
	"sort"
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
	type target struct {
		name, address, city, state, number string
		lat, lon                           float64
	}
	targets := []target{}
	rows, e := tx.QueryContext(ctx, `SELECT DISTINCT coalesce(l.data->>'locationName',''),coalesce(l.data->>'address',''),coalesce(l.data->>'city',''),coalesce(st.code,''),coalesce(l.data->>'locationNumber',''),(l.data->>'latitude')::numeric,(l.data->>'longitude')::numeric FROM grid_source.source l JOIN grid_source.import imp ON imp.snapshot_id=l.snapshot_id JOIN readmodel.campaign_locations pl ON pl.location_list_id=(l.data->>'locationListId')::bigint JOIN legacy.current_snapshot cs ON cs.snapshot_id=pl.snapshot_id JOIN readmodel.location_lists ll ON ll.snapshot_id=cs.snapshot_id AND ll.id=pl.location_list_id AND ll.row_status=1 LEFT JOIN crm.states st ON st.id=(l.data->>'state')::bigint WHERE pl.campaign_id=$1 AND l.source_table='location' AND l.data->>'rowStatus'='1' AND (l.data->>'latitude')::numeric BETWEEN -90 AND 90 AND (l.data->>'longitude')::numeric BETWEEN -180 AND 180 LIMIT 10001`, c)
	if e != nil {
		return e
	}
	for rows.Next() {
		var t target
		if e = rows.Scan(&t.name, &t.address, &t.city, &t.state, &t.number, &t.lat, &t.lon); e != nil {
			rows.Close()
			return e
		}
		targets = append(targets, t)
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		return e
	}
	if len(targets) > 10000 || len(targets)*len(s.Rows) > 50000000 {
		return mediaProblem("This proximity source is too large. Reduce the source scope or omit proximity fields; no rows were dropped.")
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
	join := func(v ...string) string {
		out := []string{}
		for _, x := range v {
			if x = strings.TrimSpace(x); x != "" {
				out = append(out, x)
			}
		}
		return strings.Join(out, ", ")
	}
	for _, row := range s.Rows {
		if e = ctx.Err(); e != nil {
			return e
		}
		lat, e1 := strconv.ParseFloat(row[latidx], 64)
		lon, e2 := strconv.ParseFloat(row[lonidx], 64)
		if e1 != nil || e2 != nil || lat < -90 || lat > 90 || lon < -180 || lon > 180 {
			continue
		}
		nearest := math.Inf(1)
		chosen := -1
		within := map[string]bool{}
		for i, t := range targets {
			r := math.Pi / 180
			a := math.Sin((t.lat - lat) * r / 2)
			b := math.Sin((t.lon - lon) * r / 2)
			h := a*a + math.Cos(lat*r)*math.Cos(t.lat*r)*b*b
			distance := 2 * 6370986 * math.Asin(math.Sqrt(min(1, max(0, h)))) / 1609.34
			if distance < nearest {
				nearest = distance
				chosen = i
			}
			if radius.Valid && radius.Float64 > 0 && distance <= radius.Float64 && strings.TrimSpace(t.name) != "" {
				within[t.name] = true
			}
		}
		set := func(h, v string) {
			if i, ok := idx[h]; ok {
				row[i] = v
			}
		}
		if chosen >= 0 {
			t := targets[chosen]
			address := join(t.address, t.city, t.state)
			display := strings.TrimSpace(t.name)
			full := address
			withAddress := address
			if display != "" {
				full = display
				if address != "" {
					full += ": " + address
					withAddress = display + ", " + address
				} else {
					withAddress = display
				}
			} else {
				display = address
			}
			set("Distance to Closest Location", fmt.Sprintf("%.1f", nearest))
			set("Closest Location", display)
			set("Closest Location Full", fmt.Sprintf("%.2f miles from %s", nearest, full))
			set("Closest Location with Address", withAddress)
			set("Closest Location #", t.number)
			set("Closest Location and Distance", fmt.Sprintf("%.2f miles from %s", nearest, display))
		}
		names := []string{}
		for name := range within {
			names = append(names, name)
		}
		sort.Strings(names)
		set("Locations In Range", strings.Join(names, ", "))
	}
	return nil
}
