package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"github.com/lib/pq"
	"gohst/app/models"
	"gohst/app/planner"
	"gohst/app/services"
	"sort"
	"strconv"
	"strings"
	"time"
)

func (r *Planner) Cards(ctx context.Context, a models.StaffProfile, c, id int64, q planner.CardQuery) (planner.Cards, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	out := planner.Cards{ZIPs: []models.FlightOption{}, Tiers: []models.FlightOption{}, Items: []planner.Candidate{}, Markets: []models.FlightOption{}, Vendors: []models.FlightOption{}, Page: q.Page}
	tx, e := beginTrackedTx(ctx, r.db, &sql.TxOptions{Isolation: sql.LevelRepeatableRead}, a, "planner.Cards")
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
	if !plannerVariantAvailable(job, q.Variant) || job.State != "ready" {
		return out, services.ErrConflict
	}
	checked := pq.Int64Array{}
	e = tx.QueryRowContext(ctx, `SELECT revision,board_ids FROM planner.reviews WHERE run_id=$1 AND actor_id=$2 AND campaign_id=$3`, id, a.ID, c).Scan(&out.ReviewRevision, &checked)
	if e != nil && e != sql.ErrNoRows {
		return out, e
	}
	if q.ReviewRevision != nil && *q.ReviewRevision != out.ReviewRevision {
		return out, services.ErrConflict
	}
	for _, zip := range job.Criteria.ZIPs {
		out.ZIPs = append(out.ZIPs, models.FlightOption{Value: "zip:" + zip, Label: zip})
	}
	var unused pq.Int64Array
	if q.State == "unused" {
		e = tx.QueryRowContext(ctx, `SELECT ARRAY(SELECT DISTINCT (e->>'unit_id')::bigint FROM planner.runs j CROSS JOIN LATERAL jsonb_array_elements(j.payload->'current')e WHERE j.id=$1 AND (e->>'status')::int=2 AND (e->>'unit_id')::bigint>0)`, id).Scan(&unused)
		if e != nil {
			return out, e
		}
	}
	recommendation := "recommended"
	if q.Variant == "gemini" {
		recommendation = "coalesce((data->>'gemini_recommended')::boolean,false)"
	}
	where := ` WHERE run_id=$1`
	args := []any{id}
	bind := func(value any) string { args = append(args, value); return fmt.Sprintf("$%d", len(args)) }
	if q.State == "recommended" {
		where += ` AND ` + recommendation
	} else if q.State == "alternatives" {
		where += ` AND eligible AND NOT (` + recommendation + `)`
	} else if q.State == "current" {
		where += ` AND current`
	} else if q.State == "blocked" {
		where += ` AND NOT eligible`
	} else if q.State == "eligible" {
		where += ` AND eligible`
	} else if q.State == "checked" || q.State == "overlap" {
		where += ` AND board_id=ANY(` + bind(checked) + `::bigint[])`
		if q.State == "overlap" {
			where += ` AND current`
		}
	} else if q.State == "candidate_only" {
		where += ` AND NOT current AND NOT(board_id=ANY(` + bind(checked) + `::bigint[]))`
	} else if q.State == "unused" {
		where += ` AND NOT current AND board_id=ANY(` + bind(unused) + `::bigint[])`
	} else if q.State == "purchased" {
		where += ` AND(coalesce((data->>'previous_agency')::bigint,0)>0 OR coalesce((data->>'previous_client')::bigint,0)>0)`
	}
	agency := `(data->>'previous_agency')::bigint`
	client := `(data->>'previous_client')::bigint`
	switch q.History {
	case "either":
		where += ` AND(coalesce(` + agency + `,0)>0 OR coalesce(` + client + `,0)>0)`
	case "agency":
		where += ` AND ` + agency + `>0`
	case "client":
		where += ` AND ` + client + `>0`
	case "both":
		where += ` AND ` + agency + `>0 AND ` + client + `>0`
	case "none":
		where += ` AND ` + agency + `=0 AND ` + client + `=0`
	case "unknown":
		where += ` AND (` + agency + ` IS NULL OR ` + client + ` IS NULL)`
	}
	if q.ZIP == "inside" || q.ZIP == "border" {
		where += ` AND data->>'zip_class'=` + bind(q.ZIP)
	} else if q.ZIP == "unclassified" {
		where += ` AND coalesce(data->>'zip_class','') NOT IN('inside','border')`
	} else if strings.HasPrefix(q.ZIP, "zip:") {
		where += ` AND coalesce((data->>'zip_match_version')::int,0)>=1 AND (data->'matched_zips') ? ` + bind(strings.TrimPrefix(q.ZIP, "zip:"))
	}
	tierExpr := `coalesce(data->>'allocated_tier','')`
	if q.Variant == "gemini" {
		tierExpr = `coalesce(data->>'gemini_allocated_tier','')`
	}
	if q.Tier == "none" {
		where += ` AND ` + tierExpr + `=''`
	} else if q.Tier != "all" {
		where += ` AND ` + tierExpr + `=` + bind(strings.TrimPrefix(q.Tier, "tier:"))
	}
	if q.FocusID > 0 {
		where += ` AND board_id=` + bind(q.FocusID)
	}
	if q.MarketID > 0 {
		where += ` AND market_id=` + bind(q.MarketID)
	}
	if q.VendorID > 0 {
		where += ` AND vendor_id=` + bind(q.VendorID)
	}
	if q.Query != "" {
		where += ` AND concat_ws(' ',data->'board'->>'number',data->'board'->>'name',data->'board'->>'vendor',data->'board'->>'market',data->'board'->>'city',data->'board'->>'state',data->'board'->>'zip')ILIKE ` + bind(literalSearch(q.Query))
	}
	if e = tx.QueryRowContext(ctx, `SELECT count(*) FROM planner.cards`+where, args...).Scan(&out.Total); e != nil {
		return out, e
	}
	if q.IncludeIDs {
		out.MatchingIDs = []int64{}
		ids, e := tx.QueryContext(ctx, `SELECT board_id FROM planner.cards`+where+` ORDER BY board_id LIMIT 2001`, args...)
		if e != nil {
			return out, e
		}
		for ids.Next() {
			var bid int64
			if e = ids.Scan(&bid); e != nil {
				break
			}
			out.MatchingIDs = append(out.MatchingIDs, bid)
		}
		if e == nil {
			e = ids.Err()
		}
		ids.Close()
		if e != nil {
			return out, e
		}
		if len(out.MatchingIDs) != out.Total || len(out.MatchingIDs) > 2000 {
			return out, services.ErrConflict
		}
	}
	expr := map[string]string{"rank": "rank", "score": "score", "cost": "(data->>'total_cost')::numeric", "impressions": "(data->>'impressions')::numeric", "distance": "(data->>'distance')::numeric", "cpm": "(data->>'cpm')::numeric", "unit": "lower(data->'board'->>'number')", "market": "lower(data->'board'->>'market')", "location": "lower(data->'board'->>'name')", "vendor": "lower(data->'board'->>'vendor')", "tier": "lower(nullif(" + tierExpr + ",''))"}[q.Sort]
	if q.Variant == "gemini" && (q.Sort == "rank" || q.Sort == "score") {
		expr = `(data->'gemini_rank'->>'rank')::int`
		if q.Sort == "score" {
			expr = `-(` + expr + `)`
			out.SortNote = "Gemini does not supply a numeric local score; score ordering uses its rank as an ordering proxy."
		}
	}
	direction := q.Direction
	if direction == "auto" || direction == "" {
		direction = "asc"
		if q.Sort == "score" || q.Sort == "impressions" {
			direction = "desc"
		}
	}
	order := expr + " " + strings.ToUpper(direction) + " NULLS LAST,board_id ASC"
	args = append(args, (q.Page-1)*40)
	rows, e := tx.QueryContext(ctx, `SELECT data FROM planner.cards`+where+` ORDER BY `+order+fmt.Sprintf(` LIMIT 40 OFFSET $%d`, len(args)), args...)
	if e != nil {
		return out, e
	}
	for rows.Next() {
		var raw []byte
		var card planner.Candidate
		if e = rows.Scan(&raw); e == nil {
			e = json.Unmarshal(raw, &card)
		}
		if e != nil {
			break
		}
		plannerVariantCard(&card, q.Variant)
		out.Items = append(out.Items, card)
	}
	if e == nil {
		e = rows.Err()
	}
	rows.Close()
	if e != nil {
		return out, e
	}
	rows, e = tx.QueryContext(ctx, `SELECT market_id,data->'board'->>'market',vendor_id,data->'board'->>'vendor',`+tierExpr+`,coalesce((data->>'zip_match_version')::int,0) FROM planner.cards WHERE run_id=$1 ORDER BY 2,4,1,3`, id)
	if e != nil {
		return out, e
	}
	defer rows.Close()
	markets, vendors := map[int64]bool{}, map[int64]bool{}
	tiers := map[string]bool{}
	for rows.Next() {
		var market, vendor int64
		var m, v, tier string
		var zipVersion int
		if e = rows.Scan(&market, &m, &vendor, &v, &tier, &zipVersion); e != nil {
			return out, e
		}
		out.RunTotal++
		if zipVersion < 1 {
			out.ZIPMatchUnknown++
		}
		if tier != "" && !tiers[tier] {
			tiers[tier] = true
			out.Tiers = append(out.Tiers, models.FlightOption{Value: "tier:" + tier, Label: tier})
		}
		if !markets[market] {
			markets[market] = true
			out.Markets = append(out.Markets, models.FlightOption{Value: strconv.FormatInt(market, 10), Label: m})
		}
		if !vendors[vendor] {
			vendors[vendor] = true
			out.Vendors = append(out.Vendors, models.FlightOption{Value: strconv.FormatInt(vendor, 10), Label: v})
		}
	}
	sort.Slice(out.Tiers, func(i, j int) bool {
		a, b := strings.ToLower(out.Tiers[i].Label), strings.ToLower(out.Tiers[j].Label)
		if a == b {
			return out.Tiers[i].Value < out.Tiers[j].Value
		}
		return a < b
	})
	return out, rows.Err()
}
