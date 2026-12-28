package services

import (
	"bytes"
	"context"
	"encoding/csv"
	"fmt"
	"gohst/app/models"
	"gohst/app/proximity"
	"math"
	"sort"
	"strconv"
	"strings"
)

type ProximityRepository interface {
	Report(context.Context, models.StaffProfile, int64, proximity.Query) (proximity.Report, error)
	Detail(context.Context, models.StaffProfile, int64, proximity.Query) (proximity.Detail, error)
}
type ProximityService struct{ repo ProximityRepository }

func NewProximityService(r ProximityRepository) *ProximityService { return &ProximityService{r} }
func NormalizeProximity(q proximity.Query) (proximity.Query, error) {
	if q.Page == 0 {
		q.Page = 1
	}
	if q.State == "" {
		q.State = "selected"
	}
	if q.Status == "" {
		q.Status = "all"
	}
	if q.Sort == "" {
		q.Sort = "distance"
	}
	q.Search = strings.TrimSpace(q.Search)
	if q.Page < 1 || q.Page > 10000 || q.ListID < 0 || q.BoardID < 0 || len(q.Search) > 180 || math.IsNaN(q.Radius) || math.IsInf(q.Radius, 0) || q.Radius < 0 || q.Radius > 500 || !oneOf(q.State, "selected", "retained") || !oneOf(q.Status, "all", "within", "outside", "unknown", "coordinates") || !oneOf(q.Sort, "distance", "farthest", "unit", "matches") || q.Fingerprint != "" && !billingHashPatternService(q.Fingerprint) {
		return q, ErrInvalidFilter
	}
	return q, nil
}

// FinishProximity filters the complete calculated cohort before pagination.
func FinishProximity(d *proximity.Report) {
	d.Policy = proximity.Policy
	d.Boards = len(d.All)
	rows := []proximity.Board{}
	for _, r := range d.All {
		switch r.Status {
		case "within":
			d.Within++
		case "outside":
			d.Outside++
		case "coordinates":
			d.Invalid++
		default:
			d.Unknown++
		}
		if d.Query.Status != "all" && r.Status != d.Query.Status {
			continue
		}
		if d.Query.Search != "" && !strings.Contains(strings.ToLower(r.Unit+" "+r.Vendor+" "+r.Market+" "+r.Match.Name+" "+r.Match.Address+" "+r.Match.Number), strings.ToLower(d.Query.Search)) {
			continue
		}
		rows = append(rows, r)
	}
	sort.SliceStable(rows, func(i, j int) bool {
		a, b := rows[i], rows[j]
		switch d.Query.Sort {
		case "unit":
			if a.Unit != b.Unit {
				return a.Unit < b.Unit
			}
		case "matches":
			if a.Match.InRange != b.Match.InRange {
				return a.Match.InRange > b.Match.InRange
			}
		default:
			if a.Match.Miles == nil && b.Match.Miles != nil {
				return false
			}
			if a.Match.Miles != nil && b.Match.Miles == nil {
				return true
			}
			if a.Match.Miles != nil && b.Match.Miles != nil && *a.Match.Miles != *b.Match.Miles {
				if d.Query.Sort == "farthest" {
					return *a.Match.Miles > *b.Match.Miles
				}
				return *a.Match.Miles < *b.Match.Miles
			}
		}
		return a.ID < b.ID
	})
	d.All = rows
	d.Total = len(rows)
	start := min((d.Query.Page-1)*50, len(rows))
	d.Rows = append([]proximity.Board{}, rows[start:min(start+50, len(rows))]...)
}
func (s *ProximityService) Report(ctx context.Context, a models.StaffProfile, c int64, q proximity.Query) (proximity.Report, error) {
	if !canBrowse(a) {
		return proximity.Report{}, ErrForbidden
	}
	if c <= 0 {
		return proximity.Report{}, ErrNotFound
	}
	q, e := NormalizeProximity(q)
	if e != nil {
		return proximity.Report{}, e
	}
	d, e := s.repo.Report(ctx, a, c, q)
	return d, notFound(e)
}
func (s *ProximityService) Detail(ctx context.Context, a models.StaffProfile, c int64, q proximity.Query) (proximity.Detail, error) {
	if !canBrowse(a) {
		return proximity.Detail{}, ErrForbidden
	}
	q, e := NormalizeProximity(q)
	if e != nil {
		return proximity.Detail{}, e
	}
	if c <= 0 || q.BoardID <= 0 || q.Fingerprint == "" {
		return proximity.Detail{}, ErrInvalidFilter
	}
	d, e := s.repo.Detail(ctx, a, c, q)
	return d, notFound(e)
}
func (s *ProximityService) CSV(ctx context.Context, a models.StaffProfile, c int64, q proximity.Query) ([]byte, error) {
	if q.Fingerprint == "" {
		return nil, ErrInvalidFilter
	}
	d, e := s.Report(ctx, a, c, q)
	if e != nil {
		return nil, e
	}
	var b bytes.Buffer
	w := csv.NewWriter(&b)
	w.Write([]string{"Board ID", "Unit", "Vendor", "Market", "Proposal entries", "State", "Nearest location ID", "List ID", "Location", "Address", "Location number", "Great-circle miles", "Locations within radius", "Radius miles", "Source snapshot", "Policy"})
	for _, r := range d.All {
		m := r.Match
		distance := ""
		if m.Miles != nil {
			distance = strconv.FormatFloat(*m.Miles, 'f', 8, 64)
		}
		w.Write([]string{fmt.Sprint(r.ID), safeCSV(r.Unit), safeCSV(r.Vendor), safeCSV(r.Market), fmt.Sprint(r.Entries), r.Status, fmt.Sprint(m.TargetID), fmt.Sprint(m.ListID), safeCSV(m.Name), safeCSV(m.Address), safeCSV(m.Number), distance, fmt.Sprint(m.InRange), fmt.Sprint(q.Radius), fmt.Sprint(d.Scope.Snapshot), d.Policy})
	}
	w.Flush()
	return b.Bytes(), w.Error()
}
func safeCSV(v string) string {
	if strings.ContainsAny(strings.TrimLeft(v, " \t\r\n")[:min(1, len(strings.TrimLeft(v, " \t\r\n")))], "=+-@") || strings.HasPrefix(v, "\t") || strings.HasPrefix(v, "\r") {
		return "'" + v
	}
	return v
}
