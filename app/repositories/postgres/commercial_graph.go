package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"gohst/app/commercial"
	"gohst/app/grid"
)

type commercialMedia struct {
	ID       int64           `json:"id"`
	UnitID   int64           `json:"unit_id"`
	Data     json.RawMessage `json:"data"`
	Revision int64           `json:"revision"`
}
type commercialDetail struct {
	ID      int64           `json:"id"`
	MediaID int64           `json:"media_id"`
	Data    json.RawMessage `json:"data"`
}
type commercialLocation struct {
	ID       int64  `json:"list_id"`
	Role     string `json:"role"`
	Scope    string `json:"scope"`
	ClientID int64  `json:"client_id"`
	Deleted  *bool  `json:"deleted"`
}
type commercialContact struct {
	ID           int64 `json:"id"`
	Availability bool  `json:"availability"`
	Production   bool  `json:"production"`
	Contracts    bool  `json:"contracts"`
	POP          bool  `json:"pop"`
}
type commercialGraph struct {
	Raw     json.RawMessage `json:"-"`
	Brief   json.RawMessage `json:"brief"`
	Formats []int64         `json:"formats"`
	Markets []struct {
		ID        int64  `json:"id"`
		Order     int    `json:"order"`
		Reference string `json:"reference"`
	} `json:"markets"`
	Audiences  []json.RawMessage    `json:"audiences"`
	Locations  []commercialLocation `json:"locations"`
	Media      []commercialMedia    `json:"media"`
	Details    []commercialDetail   `json:"details"`
	Exclusions []int64              `json:"exclusions"`
	Contacts   []commercialContact  `json:"contacts"`
	Layout     []grid.LayoutField   `json:"layout"`
}

func loadCommercialGraph(ctx context.Context, tx *sql.Tx, c int64, layout bool) (commercialGraph, error) {
	var g commercialGraph
	var raw []byte
	if e := tx.QueryRowContext(ctx, `SELECT campaign.snapshot($1)`, c).Scan(&raw); e != nil {
		return g, e
	}
	if e := json.Unmarshal(raw, &g); e != nil {
		return g, e
	}
	g.Raw = raw
	if layout && len(g.Layout) == 0 {
		v, _, e := gridLayoutDefinition(ctx, tx, c)
		if e != nil && e != sql.ErrNoRows {
			return g, e
		}
		g.Layout = v
	}
	return g, nil
}
func graphCounts(g commercialGraph) commercial.Counts {
	counts := commercial.Counts{Details: int64(len(g.Details)), Formats: int64(len(g.Formats)), Markets: int64(len(g.Markets)), Locations: int64(len(g.Locations)), Exclusions: int64(len(g.Exclusions)), Contacts: int64(len(g.Contacts)), Audiences: int64(len(g.Audiences)), Layout: int64(len(g.Layout))}
	for _, m := range g.Media {
		v := contractValues(m.Data)
		if v["rowStatus"] != "1" {
			continue
		}
		if v["status"] == "1" {
			counts.Media++
		} else if v["status"] == "2" {
			counts.Removed++
		}
	}
	return counts
}
func copyableMedia(g commercialGraph, c commercial.Command) []commercialMedia {
	out := []commercialMedia{}
	if !c.Copy.Media {
		return out
	}
	for _, m := range g.Media {
		v := contractValues(m.Data)
		if v["rowStatus"] == "1" && (v["status"] == "1" || c.Copy.Removed) {
			out = append(out, m)
		}
	}
	return out
}
func scopedLocations(g commercialGraph, client int64) []commercialLocation {
	v := []commercialLocation{}
	for _, l := range g.Locations {
		if l.Deleted != nil && !*l.Deleted && (l.Scope == "shared" || l.Scope == "client" && l.ClientID == client) {
			v = append(v, l)
		}
	}
	return v
}
