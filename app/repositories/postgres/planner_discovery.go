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

// Scope selection reuses the partial spatial index before joining raw source
// details. Direct responses and frozen board IDs do not require coordinates.
const plannerDiscoveryPool = `, anchors AS MATERIALIZED(SELECT (x->>'longitude')::double precision lon,(x->>'latitude')::double precision lat FROM jsonb_array_elements($3::jsonb)x),spatial AS MATERIALIZED(
 SELECT DISTINCT unit.id FROM anchors a JOIN readmodel.inventory unit ON ST_DWithin(ST_SetSRID(ST_MakePoint(unit.longitude::double precision,unit.latitude::double precision),4326)::geography,ST_SetSRID(ST_MakePoint(a.lon,a.lat),4326)::geography,$4)
 JOIN crm.companies sv ON sv.id=unit.company_id LEFT JOIN readmodel.inventory_markets im ON im.snapshot_id=unit.snapshot_id AND im.unit_id=unit.id
 WHERE NOT sv.is_deleted AND sv.business_status=1 AND sv.type_id=3 AND unit.snapshot_id=$2 AND unit.row_status=1 AND unit.status=1 AND unit.latitude BETWEEN -90 AND 90 AND unit.longitude BETWEEN -180 AND 180 AND NOT(unit.latitude=0 AND unit.longitude=0) AND($5::bigint=0 OR im.market_id=$5)AND($6::bigint=0 OR unit.company_id=$6) LIMIT 20001
),pool AS MATERIALIZED(SELECT id FROM spatial UNION SELECT unit.id FROM(SELECT unit_id FROM quotes UNION SELECT unnest($7::bigint[])) ids(id) JOIN readmodel.inventory unit USING(id) LEFT JOIN readmodel.inventory_markets im ON im.snapshot_id=unit.snapshot_id AND im.unit_id=unit.id JOIN crm.companies vendor ON vendor.id=unit.company_id WHERE unit.snapshot_id=$2 AND unit.row_status=1 AND unit.status=1 AND NOT vendor.is_deleted AND vendor.business_status=1 AND vendor.type_id=3 AND($5::bigint=0 OR im.market_id=$5)AND($6::bigint=0 OR unit.company_id=$6) ORDER BY id LIMIT 20001)`

func (r *Planner) Discovery(ctx context.Context, a models.StaffProfile, c, id int64, q planner.DiscoveryQuery) (planner.Discovery, error) {
	out := planner.Discovery{RunID: id, MarketID: q.MarketID, VendorID: q.VendorID, RadiusMiles: q.RadiusMiles, Anchor: q.Anchor, Page: q.Page, Items: []planner.DiscoveryRow{}, Markets: []models.FlightOption{}, Vendors: []models.FlightOption{}, Warnings: []string{}, StatusCounts: append([]planner.DiscoveryCount{}, planner.DiscoveryStatuses...)}
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	tx, e := beginTrackedTx(ctx, r.db, &sql.TxOptions{Isolation: sql.LevelRepeatableRead}, a, "planner.Discovery")
	if e != nil {
		return out, e
	}
	defer tx.Rollback()
	campaign, e := mediaAccess(ctx, tx, a, c, false)
	if e != nil {
		return out, e
	}
	job, e := plannerRunSummary(ctx, tx, c, id)
	if e != nil {
		return out, e
	}
	if job.State != "ready" {
		return out, services.ErrConflict
	}
	if _, e = tx.ExecContext(ctx, `SET LOCAL jit=off`); e != nil {
		return out, e
	}
	var raw []byte
	var baseline pq.Int64Array
	e = tx.QueryRowContext(ctx, `SELECT jsonb_build_object('anchors',coalesce(payload->'anchors','[]'),'excluded_anchors',coalesce(payload->'excluded_anchors','[]'),'criteria',payload->'criteria','requested_markets',coalesce(payload->'requested_markets','[]'),'source_id',payload->'source_id','campaign',jsonb_build_object('start_date',payload->'campaign'->'start_date','end_date',payload->'campaign'->'end_date')),ARRAY(SELECT DISTINCT(e->>'unit_id')::bigint FROM jsonb_array_elements(payload->'current')e WHERE(e->>'unit_id')::bigint>0) FROM planner.runs WHERE id=$1`, id).Scan(&raw, &baseline)
	if e != nil {
		return out, e
	}
	var frozen planner.Snapshot
	if e = json.Unmarshal(raw, &frozen); e != nil {
		return out, e
	}
	out.Anchors = append([]planner.Anchor{}, frozen.Anchors...)
	if frozen.Campaign.StartDate != nil {
		out.FlightStart = *frozen.Campaign.StartDate
	}
	if frozen.Campaign.EndDate != nil {
		out.FlightEnd = *frozen.Campaign.EndDate
	}
	if campaign.StartDate == nil || campaign.EndDate == nil || *campaign.StartDate != out.FlightStart || *campaign.EndDate != out.FlightEnd {
		out.Warnings = append(out.Warnings, "Campaign dates changed since this run. Date checks here use the captured flight; create a fresh plan for current dates.")
	}
	if q.Anchor == -2 {
		q.Anchor = -1
		if len(out.Anchors) > 75 {
			q.Anchor = 0
			out.Warnings = append(out.Warnings, "This run has more than 75 anchors. Discovery starts at the first anchor; choose an anchor to inspect another area.")
		}
	}
	if q.Anchor >= len(out.Anchors) || q.Anchor < -1 || q.Anchor == -1 && len(out.Anchors) > 75 {
		return out, plannerProblem("Choose one captured anchor when the run has more than 75 anchors.")
	}
	anchors := out.Anchors
	if q.Anchor >= 0 {
		anchors = anchors[q.Anchor : q.Anchor+1]
	}
	out.Anchor = q.Anchor
	if len(anchors) == 0 {
		out.Warnings = append(out.Warnings, "No captured anchor coordinates are available. This view includes current campaign responses and captured baseline/candidate inventory only.")
	}
	var historyID, lookupID sql.NullInt64
	e = tx.QueryRowContext(ctx, `SELECT s.id,s.captured_at,clock_timestamp(),(SELECT snapshot_id FROM image_history.import),(SELECT max(id) FROM campaign_pdf.direction_snapshots) FROM legacy.current_snapshot cs JOIN legacy.snapshots s ON s.id=cs.snapshot_id`).Scan(&out.SourceID, &out.SourceCapturedAt, &out.ObservedAt, &historyID, &lookupID)
	if e != nil {
		return out, e
	}
	type capturedCard struct {
		quote                       models.MediaQuote
		eligible, hidden, generated bool
		reason, brand               string
	}
	captured := map[int64]capturedCard{}
	ids := append([]int64{}, baseline...)
	rows, e := tx.QueryContext(ctx, `SELECT board_id,eligible,coalesce(data->>'reason',''),data->'quote',coalesce((data->>'quote_hidden')::boolean,false),coalesce((data->>'quote_generated')::boolean,false),coalesce(data->>'reference_brand','') FROM planner.cards WHERE run_id=$1 ORDER BY board_id LIMIT 2001`, id)
	if e != nil {
		return out, e
	}
	for rows.Next() {
		var bid int64
		var v capturedCard
		var quote []byte
		if e = rows.Scan(&bid, &v.eligible, &v.reason, &quote, &v.hidden, &v.generated, &v.brand); e != nil {
			break
		}
		if e = json.Unmarshal(quote, &v.quote); e != nil {
			break
		}
		captured[bid] = v
		ids = append(ids, bid)
	}
	if e == nil {
		e = rows.Err()
	}
	rows.Close()
	if e != nil {
		return out, e
	}
	if len(captured) > 2000 {
		return out, services.ErrConflict
	}
	formats := []int64{}
	rows, e = tx.QueryContext(ctx, `SELECT DISTINCT type_id FROM readmodel.rfp_ad_types WHERE snapshot_id=$1 AND campaign_id=$2 ORDER BY type_id`, frozen.SourceID, c)
	if e != nil {
		return out, e
	}
	for rows.Next() {
		var typ int64
		if e = rows.Scan(&typ); e != nil {
			break
		}
		formats = append(formats, typ)
	}
	if e == nil {
		e = rows.Err()
	}
	rows.Close()
	if e != nil {
		return out, e
	}
	anchorJSON, _ := json.Marshal(anchors)
	// Resolve and bound IDs before projecting metadata or computing distances.
	poolRows, err := tx.QueryContext(ctx, mediaQuotesCTE+plannerDiscoveryPool+` SELECT id FROM pool ORDER BY id`, c, out.SourceID, string(anchorJSON), q.RadiusMiles*1609.344, q.MarketID, q.VendorID, pq.Array(ids))
	if err != nil {
		return out, err
	}
	poolIDs := []int64{}
	for poolRows.Next() {
		var bid int64
		if err = poolRows.Scan(&bid); err != nil {
			break
		}
		poolIDs = append(poolIDs, bid)
	}
	if err == nil {
		err = poolRows.Err()
	}
	poolRows.Close()
	if err != nil {
		return out, err
	}
	if len(poolIDs) > planner.DiscoveryLimit {
		return out, plannerProblem("More than 20,000 boards match this discovery area. Choose one anchor, a market/vendor, or a smaller radius for complete counts.")
	}
	// Narrow scalar rows only: no raw inventory JSON, images, features or notes.
	query := mediaQuotesCTE + ` SELECT unit.id,coalesce(unit.unit_number,''),coalesce(unit.name,''),vendor.id,vendor.name,coalesce(im.market_id,0),coalesce(unit.market,''),coalesce(unit.media_type,''),coalesce(unit.city,''),coalesce(unit.state,''),coalesce(unit.postal_code,''),unit.latitude,unit.longitude,coalesce(inventory_rule.type_id,0),quote.origin,quote.id,coalesce(quote.available,0),coalesce(quote.rate,'0'),coalesce(quote.production,'0'),coalesce(quote.installation,'0'),coalesce(quote.spots,0),coalesce(quote.start_date,''),coalesce(quote.end_date,''),coalesce(quote.forced_production,false),coalesce(quote.hidden,false),coalesce(quote.generated,false),md5(coalesce(quote.notes,'')),EXISTS(SELECT 1 FROM readmodel.effective_campaign_blacklist x WHERE x.snapshot_id=$2 AND x.campaign_id=$1 AND x.unit_id=unit.id),coalesce(n.revision,0),coalesce(vendor_request.state,'') FROM readmodel.inventory unit JOIN crm.companies vendor ON vendor.id=unit.company_id LEFT JOIN readmodel.inventory_markets im ON im.snapshot_id=unit.snapshot_id AND im.unit_id=unit.id LEFT JOIN readmodel.rfp_inventory_rules inventory_rule ON inventory_rule.snapshot_id=unit.snapshot_id AND inventory_rule.unit_id=unit.id LEFT JOIN quotes quote ON quote.unit_id=unit.id LEFT JOIN inventory.records n ON n.id=unit.id LEFT JOIN rfp.requests vendor_request ON vendor_request.campaign_id=$1 AND vendor_request.company_id=vendor.id WHERE unit.snapshot_id=$2 AND unit.id=ANY($3) ORDER BY unit.id`
	rows, e = tx.QueryContext(ctx, query, c, out.SourceID, pq.Array(poolIDs))
	if e != nil {
		return out, e
	}
	type evidence struct {
		Row       planner.DiscoveryRow
		NotesHash string
		Revision  int64
	}
	all := []evidence{}
	base := map[int64]bool{}
	for _, bid := range baseline {
		base[bid] = true
	}
	contains := func(values []int64, id int64) bool {
		for _, v := range values {
			if v == id {
				return true
			}
		}
		return false
	}
	for rows.Next() {
		if len(all)%128 == 0 && ctx.Err() != nil {
			e = ctx.Err()
			break
		}
		v := evidence{}
		b := &v.Row.Board
		quote := models.MediaQuote{}
		var origin sql.NullString
		var quoteID sql.NullInt64
		var format int64
		if e = rows.Scan(&b.ID, &b.Number, &b.Name, &b.VendorID, &b.Vendor, &b.MarketID, &b.Market, &b.Format, &b.City, &b.State, &b.ZIP, &b.Latitude, &b.Longitude, &format, &origin, &quoteID, &quote.Available, &quote.Rate, &quote.Production, &quote.Install, &quote.Spots, &quote.Start, &quote.End, &quote.ForcedProduction, &v.Row.Hidden, &v.Row.Generated, &v.NotesHash, &v.Row.Blacklisted, &v.Revision, &v.Row.VendorRequestState); e != nil {
			break
		}
		b.Active = true
		b.Found = true
		if quoteID.Valid {
			quote.ID = quoteID.Int64
			quote.Origin = origin.String
			v.Row.Quote = &quote
		}
		v.Row.ReferenceBrand = planner.ReferenceBrand(b.VendorID, b.Vendor)
		quoteContext := v.Row
		quoteContext.VendorRequestState = ""
		v.Row.ResponseStatus = planner.DiscoveryStatus(quoteContext, out.FlightStart, out.FlightEnd)
		v.Row.Status = planner.DiscoveryStatus(v.Row, out.FlightStart, out.FlightEnd)
		v.Row.MarketMatch = (len(frozen.RequestedMarkets) == 0 || contains(frozen.RequestedMarkets, b.MarketID)) && (frozen.Criteria.MarketID == 0 || frozen.Criteria.MarketID == b.MarketID)
		v.Row.FormatMatch = len(formats) == 0 || contains(formats, format)
		v.Row.Baseline = base[b.ID]
		if planner.Coordinates(planner.Candidate{Board: *b}) {
			for index, anchor := range anchors {
				distance := planner.Miles(*b.Latitude, *b.Longitude, anchor.Latitude, anchor.Longitude)
				if v.Row.DistanceMiles == nil || distance < *v.Row.DistanceMiles {
					v.Row.DistanceMiles = &distance
					i := index
					if q.Anchor >= 0 {
						i = q.Anchor
					}
					v.Row.Anchor = &i
				}
			}
			for _, anchor := range frozen.ExcludedAnchors {
				if frozen.Criteria.RadiusMiles > 0 && planner.Miles(*b.Latitude, *b.Longitude, anchor.Latitude, anchor.Longitude) <= frozen.Criteria.RadiusMiles {
					v.Row.ExcludedLocation = true
					break
				}
			}
		}
		if card, ok := captured[b.ID]; ok {
			v.Row.Captured = true
			v.Row.CapturedEligible = card.eligible
			v.Row.CapturedReason = card.reason
			v.Row.CapturedQuoteChanged = v.Row.Quote == nil || !planner.DiscoveryQuoteEqual(card.quote, *v.Row.Quote) || card.hidden != v.Row.Hidden || card.generated != v.Row.Generated || card.brand != v.Row.ReferenceBrand || v.Row.VendorRequestState == "declined" && card.eligible
		}
		all = append(all, v)
	}
	if e == nil {
		e = rows.Err()
	}
	rows.Close()
	if e != nil {
		return out, e
	}
	if len(all) > planner.DiscoveryLimit {
		return out, plannerProblem("More than 20,000 boards match this discovery area. Choose one anchor, a market/vendor, or a smaller radius for complete counts.")
	}
	out.ScopeTotal = len(all)
	markets, vendors := map[int64]string{}, map[int64]string{}
	for _, v := range all {
		row := v.Row
		markets[row.Board.MarketID] = row.Board.Market
		vendors[row.Board.VendorID] = row.Board.Vendor
		if row.ReferenceBrand != "" {
			out.ReferenceTotal++
		}
		for i := range out.StatusCounts {
			if out.StatusCounts[i].Key == row.Status {
				out.StatusCounts[i].Count++
			}
		}
	}
	for key, label := range markets {
		out.Markets = append(out.Markets, models.FlightOption{Value: strconv.FormatInt(key, 10), Label: label})
	}
	for key, label := range vendors {
		out.Vendors = append(out.Vendors, models.FlightOption{Value: strconv.FormatInt(key, 10), Label: label})
	}
	sort.Slice(out.Markets, func(i, j int) bool { return out.Markets[i].Label < out.Markets[j].Label })
	sort.Slice(out.Vendors, func(i, j int) bool { return out.Vendors[i].Label < out.Vendors[j].Label })
	out.Fingerprint = planner.Hash([]any{id, job.Fingerprint, out.SourceID, historyID.Int64, lookupID.Int64, q.Anchor, q.RadiusMiles, q.MarketID, q.VendorID, all})
	if q.Fingerprint != "" && q.Fingerprint != out.Fingerprint {
		return out, services.ErrConflict
	}
	sort.SliceStable(all, func(i, j int) bool {
		a, b := all[i].Row, all[j].Row
		switch q.Sort {
		case "unit":
			if a.Board.Number != b.Board.Number {
				return a.Board.Number < b.Board.Number
			}
		case "vendor":
			if a.Board.Vendor != b.Board.Vendor {
				return a.Board.Vendor < b.Board.Vendor
			}
		case "status":
			if a.Status != b.Status {
				return a.Status < b.Status
			}
		default:
			if a.DistanceMiles == nil && b.DistanceMiles != nil {
				return false
			}
			if a.DistanceMiles != nil && b.DistanceMiles == nil {
				return true
			}
			if a.DistanceMiles != nil && b.DistanceMiles != nil && *a.DistanceMiles != *b.DistanceMiles {
				return *a.DistanceMiles < *b.DistanceMiles
			}
		}
		return a.Board.ID < b.Board.ID
	})
	for _, v := range all {
		row := v.Row
		if q.BoardID > 0 && row.Board.ID != q.BoardID {
			continue
		}
		if q.Status != "all" && row.Status != q.Status || q.Reference == "only" && row.ReferenceBrand == "" || q.Reference == "exclude" && row.ReferenceBrand != "" || q.Scope == "basic" && !planner.DiscoveryBasicScope(row) || q.Scope == "outside" && planner.DiscoveryBasicScope(row) || q.Scope == "captured" && !row.Captured || q.Scope == "baseline" && !row.Baseline {
			continue
		}
		if q.Query != "" && !strings.Contains(strings.ToLower(fmt.Sprint(row.Board.ID)+" "+row.Board.Number+" "+row.Board.Name+" "+row.Board.Vendor+" "+row.Board.Market+" "+row.Board.City), strings.ToLower(q.Query)) {
			continue
		}
		if out.Total >= (q.Page-1)*40 && len(out.Items) < 40 {
			out.Items = append(out.Items, row)
		}
		out.Total++
	}
	pageIDs := []int64{}
	for _, v := range out.Items {
		pageIDs = append(pageIDs, v.Board.ID)
	}
	if len(pageIDs) > 0 {
		details, err := plannerNearbyDetails(ctx, tx, out.SourceID, pageIDs)
		if err != nil {
			return out, err
		}
		for i := range out.Items {
			v := &out.Items[i]
			d := details[v.Board.ID]
			v.Board.ImageID = d.Board.ImageID
			v.Board.County = d.Board.County
			v.Board.Width = d.Board.Width
			v.Board.Height = d.Board.Height
			v.Board.AdWidth = d.Board.AdWidth
			v.Board.AdHeight = d.Board.AdHeight
			v.Board.Digital = d.Board.Digital
			v.Impressions, v.AudienceSource = planner.NearbyAudience(d.Tab18Plus, d.DailyCirculation)
			v.Facing = d.Facing
			v.Read = d.Read
		}
	}
	out.Warnings = append(out.Warnings, "Current inventory and vendor responses are shown against this run's captured anchors/flight. Discovery radius and basic scope do not validate ZIP polygons, demographics, budget or allocation. Create a fresh plan after quote/scope changes; reference rows cannot be checked here.")
	return out, nil
}

func (r *Planner) DiscoveryNearby(ctx context.Context, a models.StaffProfile, c, id int64, scope planner.DiscoveryQuery, q planner.NearbyQuery) (planner.Nearby, error) {
	scope.BoardID = q.BoardID
	scope.Status = "all"
	scope.Reference = "all"
	scope.Scope = "all"
	scope.Query = ""
	scope.Page = 1
	d, e := r.Discovery(ctx, a, c, id, scope)
	if e != nil {
		return planner.Nearby{}, e
	}
	if len(d.Items) != 1 || d.Items[0].Board.ID != q.BoardID {
		return planner.Nearby{}, services.ErrNotFound
	}
	return r.nearby(ctx, a, c, id, q, true)
}
