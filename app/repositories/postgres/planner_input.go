package postgres

import (
	"context"
	"database/sql"
	"github.com/lib/pq"
	"gohst/app/models"
	"gohst/app/planner"
	"gohst/app/purchases"
	"gohst/app/services"
	"strconv"
	"strings"
	"time"
)

func plannerProblem(message string) error {
	return &services.ValidationError{Fields: map[string]string{"_form": message}}
}
func plannerInput(ctx context.Context, tx *sql.Tx, a models.StaffProfile, id int64, c planner.Criteria) (planner.Snapshot, error) {
	s := planner.Snapshot{Criteria: c, Candidates: []planner.Candidate{}, Current: []planner.Entry{}, Anchors: []planner.Anchor{}, ExcludedAnchors: []planner.Anchor{}, ZIPCentroids: []planner.Anchor{}, RequestedMarkets: []int64{}, Warnings: []string{}}
	var e error
	s.Campaign, e = mediaAccess(ctx, tx, a, id, false)
	if e != nil {
		return s, e
	}
	if s.Campaign.RowStatus != 1 {
		return s, services.ErrDeleted
	}
	if s.Campaign.DateIssue() {
		return s, plannerProblem("Save usable campaign start and end dates before planning.")
	}
	if _, e = tx.ExecContext(ctx, `SET LOCAL jit=off`); e != nil {
		return s, e
	}
	e = tx.QueryRowContext(ctx, `SELECT cs.snapshot_id,snap.captured_at,jsonb_build_object('source',r.data,'brief',coalesce(b.content,'{}')) FROM legacy.current_snapshot cs JOIN legacy.snapshots snap ON snap.id=cs.snapshot_id JOIN campaign.effective r ON r.snapshot_id=cs.snapshot_id AND r.source_table='proposal' AND r.source_id=$1 LEFT JOIN campaign.briefs b ON b.campaign_id=$1`, id).Scan(&s.SourceID, &s.SourceCapturedAt, &s.CampaignInput)
	if e != nil {
		return s, e
	}
	// Exclusion memberships were not present in the older location import. A
	// complete explicit source capture is required; absence must not mean none.
	e = tx.QueryRowContext(ctx, `SELECT snapshot_id FROM planner.source_import WHERE id`).Scan(&s.ExclusionsID)
	if e == sql.ErrNoRows {
		return s, plannerProblem("Import the planner exclusion-location source before creating a plan.")
	}
	if e != nil {
		return s, e
	}
	var markets pq.Int64Array
	e = tx.QueryRowContext(ctx, `SELECT coalesce(array_agg(DISTINCT market_id ORDER BY market_id),'{}') FROM readmodel.effective_campaign_markets WHERE snapshot_id=$2 AND campaign_id=$1`, id, s.SourceID).Scan(&markets)
	if e != nil {
		return s, e
	}
	s.RequestedMarkets = append(s.RequestedMarkets, markets...)
	rows, e := tx.QueryContext(ctx, `SELECT m.id,coalesce(m.unit_id,0),coalesce(n.revision,0),m.status,coalesce(n.data,r.data,'{}') FROM readmodel.effective_campaign_media m LEFT JOIN campaign_media.entries n ON n.id=m.id LEFT JOIN legacy.records r ON r.snapshot_id=m.snapshot_id AND r.source_table='proposal_billboard' AND r.source_id=m.id WHERE m.snapshot_id=$2 AND m.campaign_id=$1 AND m.row_status=1 ORDER BY m.id LIMIT 2001`, id, s.SourceID)
	if e != nil {
		return s, e
	}
	current := map[int64]bool{}
	for rows.Next() {
		var v planner.Entry
		if e = rows.Scan(&v.ID, &v.UnitID, &v.Revision, &v.Status, &v.Data); e != nil {
			break
		}
		s.Current = append(s.Current, v)
		current[v.UnitID] = current[v.UnitID] || v.Status == 1
	}
	if e == nil {
		e = rows.Err()
	}
	rows.Close()
	if e != nil {
		return s, e
	}
	if len(s.Current) > 2000 {
		return s, plannerProblem("This campaign has more than 2,000 media entries. Split the campaign before planning.")
	}
	// Shared quote precedence and inventory eligibility. No per-board historical
	// price or image subqueries; the planner needs current real quotes only.
	where, args := candidateWhere(models.MediaQuery{Source: "responses", RequestedOnly: true})
	args = append([]any{id}, args...)
	args = append(args, c.MarketID, pq.Array(planner.ReferenceIDs()))
	scope := ` AND coalesce(planner_request.state,'')<>'declined' AND NOT quote.hidden AND NOT quote.generated AND vendor.id<>ALL($3::bigint[]) AND NOT(lower(btrim(vendor.name)) LIKE ANY(ARRAY['clear channel%','lamar%','outfront%'])) AND ($2::bigint=0 OR im.market_id=$2) AND NOT EXISTS(SELECT 1 FROM readmodel.effective_campaign_blacklist x WHERE x.snapshot_id=unit.snapshot_id AND x.campaign_id=$1 AND x.unit_id=unit.id) AND(NOT EXISTS(SELECT 1 FROM readmodel.effective_rfp_ad_types t WHERE t.snapshot_id=unit.snapshot_id AND t.campaign_id=$1)OR inventory_rule.type_id IN(SELECT t.type_id FROM readmodel.effective_rfp_ad_types t WHERE t.snapshot_id=unit.snapshot_id AND t.campaign_id=$1))`
	rows, e = tx.QueryContext(ctx, mediaQuotesCTE+` SELECT `+mediaBoardCols+`,quote.origin,quote.id,quote.available,quote.rate,quote.production,quote.installation,quote.spots,quote.start_date,quote.end_date,quote.notes,quote.forced_production,quote.hidden,quote.generated,coalesce(planner_request.state,''),nullif(raw_board.data->>'impressions','')::numeric,coalesce((ad_type.data->>'isDigital')::integer,0)=1,coalesce(dir.data->>'abbreviation',dir.data->>'abbrev',dir.data->>'content','')`+mediaBoardJoins+` JOIN quotes quote ON quote.unit_id=unit.id LEFT JOIN rfp.requests planner_request ON planner_request.campaign_id=$1 AND planner_request.company_id=vendor.id LEFT JOIN legacy.records ad_type ON ad_type.snapshot_id=unit.snapshot_id AND ad_type.source_table='lu_advertisingtype' AND ad_type.source_id=nullif(raw_board.data->>'typeId','')::bigint LEFT JOIN campaign_pdf.directions dir ON dir.source_id=nullif(raw_board.data->>'direction','')::bigint WHERE true`+where+scope+` ORDER BY unit.id LIMIT 2001`, args...)
	if e != nil {
		return s, e
	}
	ids := []int64{}
	for rows.Next() {
		var b planner.Candidate
		var raw []byte
		v := &b.Board
		q := &b.Quote
		var impressions sql.NullFloat64
		var digital bool
		if e = rows.Scan(&v.ID, &v.Number, &v.Name, &v.VendorID, &v.Vendor, &v.MarketID, &v.Market, &v.Format, &v.City, &v.State, &v.ZIP, &v.Active, &v.Latitude, &v.Longitude, &raw, &v.PhotoFee, &q.Origin, &q.ID, &q.Available, &q.Rate, &q.Production, &q.Install, &q.Spots, &q.Start, &q.End, &q.Notes, &q.ForcedProduction, &b.QuoteHidden, &b.QuoteGenerated, &b.VendorRequestState, &impressions, &digital, &b.Direction); e != nil {
			break
		}
		fillMediaBoard(v, raw)
		v.Digital = digital
		if impressions.Valid {
			x := impressions.Float64
			b.Impressions = &x
		}
		b.Current = current[v.ID]
		b.ReferenceBrand = planner.ReferenceBrand(v.VendorID, v.Vendor)
		rawValues := mediaValues(raw)
		b.Illuminated = rawValues["illumination"] == "1" || strings.EqualFold(rawValues["illumination"], "yes")
		b.Fingerprint = planner.Hash([]any{b.Board, b.Quote, b.QuoteHidden, b.QuoteGenerated, b.VendorRequestState, b.ReferenceBrand, raw, rawValues["illumination"], b.Impressions, b.Direction})
		s.Candidates = append(s.Candidates, b)
		ids = append(ids, v.ID)
	}
	if e == nil {
		e = rows.Err()
	}
	rows.Close()
	if e != nil {
		return s, e
	}
	if len(s.Candidates) > 2000 {
		return s, plannerProblem("More than 2,000 quoted boards match. Choose one market before planning.")
	}
	if len(s.Candidates) == 0 && len(s.Current) == 0 {
		return s, plannerProblem("No active, non-excluded boards have an available positive vendor quote in the requested markets and formats.")
	}
	var history sql.NullInt64
	var locations sql.NullInt64
	e = tx.QueryRowContext(ctx, `SELECT(SELECT snapshot_id FROM flights.import),(SELECT snapshot_id FROM rfp_coverage.import)`).Scan(&history, &locations)
	if e != nil {
		return s, e
	}
	s.HistoryID = history.Int64
	s.LocationsID = locations.Int64
	counts, err := purchaseCampaignCounts(ctx, tx, s.SourceID, id, s.Campaign.AgencyID, s.Campaign.ClientID, ids)
	if err != nil {
		return s, err
	}
	for i := range s.Candidates {
		v := counts[s.Candidates[i].Board.ID]
		s.Candidates[i].PreviousAgency = v.Agency
		s.Candidates[i].PreviousClient = v.Client
	}
	s.PurchaseHistoryVersion = purchases.PolicyVersion

	if locations.Valid {
		var missing bool
		e = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM locations.effective_links x WHERE $1::bigint>=0 AND NOT x.is_deleted AND x.role='exclude' AND x.campaign_id=$2 AND NOT EXISTS(SELECT 1 FROM locations.coverage_source l WHERE l.snapshot_id=$3 AND l.source_table='location_lists' AND l.source_id=x.list_id))`, s.ExclusionsID, id, s.LocationsID).Scan(&missing)
		if e != nil {
			return s, e
		}
		if missing {
			return s, plannerProblem("An excluded location list is missing from the location source. Refresh the location import before planning.")
		}
	}
	if locations.Valid {
		rows, e = tx.QueryContext(ctx, `WITH lists AS MATERIALIZED(SELECT DISTINCT(pl.data->>'locationListId')::bigint list_id,false excluded FROM locations.coverage_source pl WHERE pl.snapshot_id=$2 AND $3::bigint>=0 AND pl.source_table='proposal_locations' AND(pl.data->>'proposalId')::bigint=$1 UNION SELECT list_id,true FROM locations.effective_links WHERE NOT is_deleted AND role='exclude' AND campaign_id=$1)SELECT l.source_id,coalesce(l.data->>'locationName',''),l.data->>'latitude',l.data->>'longitude',lists.excluded,coalesce((ll.data->>'company_id')::bigint,0),CASE WHEN ll.data->>'scope'='shared' THEN '0' ELSE coalesce(ll.data->>'createdByApi','0') END,ll.data->>'rowStatus' FROM lists JOIN locations.coverage_source ll ON ll.snapshot_id=$2 AND ll.source_table='location_lists' AND ll.source_id=lists.list_id JOIN locations.coverage_source l ON l.snapshot_id=$2 AND l.source_table='location' AND(l.data->>'locationListId')::bigint=lists.list_id WHERE l.data->>'rowStatus'='1' ORDER BY lists.excluded,l.source_id LIMIT 100001`, id, s.LocationsID, s.ExclusionsID)
		if e != nil {
			return s, e
		}
		locationCount := 0
		for rows.Next() {
			var p planner.Anchor
			locationCount++
			var lat, lon sql.NullString
			var excluded bool
			var owner int64
			var api string
			var state sql.NullString
			if e = rows.Scan(&p.ID, &p.Name, &lat, &lon, &excluded, &owner, &api, &state); e != nil {
				break
			}
			if state.String != "1" {
				continue
			}
			if owner != s.Campaign.ClientID && !(owner == 0 && api == "0") {
				rows.Close()
				return s, plannerProblem("A linked target list belongs to a different company. Review the campaign location lists before planning.")
			}
			p.Kind = "location"
			p.Latitude, _ = strconv.ParseFloat(lat.String, 64)
			p.Longitude, _ = strconv.ParseFloat(lon.String, 64)
			if !lat.Valid || !lon.Valid || !validPlannerAnchor(p) {
				continue
			}
			if excluded {
				s.ExcludedAnchors = append(s.ExcludedAnchors, p)
			} else {
				s.Anchors = append(s.Anchors, p)
			}
		}
		if e == nil {
			e = rows.Err()
		}
		rows.Close()
		if e != nil {
			return s, e
		}
		if locationCount > 100000 {
			return s, plannerProblem("This planning scope exceeds 100,000 target records. Narrow the linked lists; no records were omitted.")
		}
	} else {
		return s, plannerProblem("Import client target locations before planning; missing exclusion targets cannot be assumed empty.")
	}
	if c.AnchorMode == "markets" {
		s.Anchors = []planner.Anchor{}
	}
	if c.AnchorMode == "locations" && len(s.Anchors) == 0 {
		return s, plannerProblem("No usable client-list anchors are linked to this campaign.")
	}
	if c.AnchorMode == "markets" || c.AnchorMode == "both" || c.AnchorMode == "auto" && len(s.Anchors) == 0 {
		rows, e = tx.QueryContext(ctx, `SELECT r.source_id,coalesce(r.data->>'dmaShort',r.data->>'dma','Market'),r.data->>'latitude',r.data->>'longitude' FROM legacy.records r WHERE r.snapshot_id=$1 AND r.source_table='lu_market' AND r.source_id=ANY($2) AND($3::bigint=0 OR r.source_id=$3) ORDER BY r.source_id`, s.SourceID, pq.Array(s.RequestedMarkets), c.MarketID)
		if e != nil {
			return s, e
		}
		for rows.Next() {
			var p planner.Anchor
			var lat, lon sql.NullString
			if e = rows.Scan(&p.ID, &p.Name, &lat, &lon); e != nil {
				break
			}
			p.Kind = "market"
			p.Latitude, _ = strconv.ParseFloat(lat.String, 64)
			p.Longitude, _ = strconv.ParseFloat(lon.String, 64)
			if lat.Valid && lon.Valid && validPlannerAnchor(p) {
				s.Anchors = append(s.Anchors, p)
			}
		}
		if e == nil {
			e = rows.Err()
		}
		rows.Close()
		if e != nil {
			return s, e
		}
	}
	if len(c.ZIPs) > 0 {
		var ready bool
		e = tx.QueryRowContext(ctx, `SELECT data->>'status'='ready' FROM geodata.records WHERE snapshot_id=$1 AND source_table='geo_dataset' AND data->>'id'=$2`, c.GeographySnapshot, strconv.FormatInt(c.GeographyDataset, 10)).Scan(&ready)
		if e != nil {
			return s, e
		}
		if !ready {
			return s, services.ErrConflict
		}
		rows, e = tx.QueryContext(ctx, `SELECT coalesce(data->>'PONAME',zip),data->>'latitude',data->>'longitude' FROM geodata.records WHERE snapshot_id=$1 AND source_table='zip_coord' AND zip=ANY($2) ORDER BY zip,source_key`, c.GeographySnapshot, pq.Array(c.ZIPs))
		if e != nil {
			return s, e
		}
		for rows.Next() {
			var p planner.Anchor
			var lat, lon sql.NullString
			if e = rows.Scan(&p.Name, &lat, &lon); e != nil {
				break
			}
			p.Kind = "zip_centroid"
			p.Latitude, _ = strconv.ParseFloat(lat.String, 64)
			p.Longitude, _ = strconv.ParseFloat(lon.String, 64)
			if lat.Valid && lon.Valid && validPlannerAnchor(p) {
				s.ZIPCentroids = append(s.ZIPCentroids, p)
			}
		}
		if e == nil {
			e = rows.Err()
		}
		rows.Close()
		if e != nil {
			return s, e
		}
	}
	if len(s.Anchors) == 0 {
		s.Warnings = append(s.Warnings, "No usable target or requested-market anchor coordinates were found. Distance-to-anchor model inputs remain unknown; no radius limit is implied.")
	}
	if _, e = planner.MarketQuotas(c, s.RequestedMarkets); e != nil {
		return s, plannerProblem(e.Error())
	}
	if (len(c.Tiers) > 0 || c.UnitsPerAnchor > 0) && len(s.Anchors) == 0 {
		return s, plannerProblem("Proximity tiers and per-anchor limits need usable location or market anchors.")
	}
	if e = plannerAudience(ctx, tx, &s); e != nil {
		return s, e
	}
	s.BaselineBoards, e = plannerBaselineBoards(ctx, tx, s.SourceID, s.Current, false)
	if e != nil {
		return s, e
	}
	s.BaselineVersion = 1
	s.QuotePolicyVersion = planner.QuotePolicyVersion
	s.Fingerprint = planner.Hash(s)
	return s, nil
}
func validPlannerAnchor(a planner.Anchor) bool {
	b := planner.Candidate{Board: models.MediaBoard{Latitude: &a.Latitude, Longitude: &a.Longitude}}
	return planner.Coordinates(b)
}
func defaultPlannerCriteria(p models.Campaign) planner.Criteria {
	periods := "1"
	if p.StartDate != nil && p.EndDate != nil {
		a, e := time.Parse("2006-01-02", *p.StartDate)
		b, f := time.Parse("2006-01-02", *p.EndDate)
		if e == nil && f == nil && b.After(a) {
			days := b.Sub(a).Hours()/24 + 1
			if days > 28 {
				periods = strconv.FormatFloat(days/28, 'f', 4, 64)
			}
		}
	}
	return planner.Criteria{Engine: "signal", Budget: planner.CanonicalBudget(p.Budget), Periods: periods, Units: 10, AnchorMode: "auto", ZIPMode: "prefer", ZIPs: []string{}, Counties: []string{}, BorderMiles: 2, Strategy: "balanced"}
}
