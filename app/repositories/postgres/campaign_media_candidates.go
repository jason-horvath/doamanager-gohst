package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"github.com/lib/pq"
	"gohst/app/media"
	"gohst/app/models"
	"log/slog"
	"strconv"
	"strings"
	"time"
)

const mediaBoardJoins = ` FROM readmodel.inventory unit JOIN legacy.current_snapshot cs ON cs.snapshot_id=unit.snapshot_id JOIN crm.companies vendor ON vendor.id=unit.company_id LEFT JOIN inventory.effective raw_board ON raw_board.snapshot_id=unit.snapshot_id AND raw_board.source_table='billboard' AND raw_board.source_id=unit.id LEFT JOIN legacy.records vendor_raw ON vendor_raw.snapshot_id=unit.snapshot_id AND vendor_raw.source_table='company' AND vendor_raw.source_id=vendor.id LEFT JOIN readmodel.inventory_markets im ON im.snapshot_id=unit.snapshot_id AND im.unit_id=unit.id LEFT JOIN readmodel.rfp_inventory_rules inventory_rule ON inventory_rule.snapshot_id=unit.snapshot_id AND inventory_rule.unit_id=unit.id `
const mediaBoardCols = `unit.id,coalesce(unit.unit_number,''),coalesce(unit.name,''),vendor.id,vendor.name,coalesce(im.market_id,0),coalesce(unit.market,''),coalesce(unit.media_type,''),coalesce(unit.city,''),coalesce(unit.state,''),coalesce(unit.postal_code,''),coalesce((unit.row_status=1 AND unit.status=1 AND NOT vendor.is_deleted AND vendor.business_status=1 AND vendor.type_id=3),false),unit.latitude,unit.longitude,coalesce(raw_board.data,'{}'),coalesce(vendor_raw.data->>'photoFee','0')='1'`

func scanMediaBoard(row scanner) (models.MediaBoard, error) {
	var b models.MediaBoard
	var raw []byte
	e := row.Scan(&b.ID, &b.Number, &b.Name, &b.VendorID, &b.Vendor, &b.MarketID, &b.Market, &b.Format, &b.City, &b.State, &b.ZIP, &b.Active, &b.Latitude, &b.Longitude, &raw, &b.PhotoFee)
	if e != nil {
		return b, e
	}
	fillMediaBoard(&b, raw)
	return b, nil
}
func fillMediaBoard(b *models.MediaBoard, raw []byte) {
	v := mediaValues(raw)
	b.Found = true
	b.County = v["county"]
	b.ImageID, _ = strconv.ParseInt(v["imageId"], 10, 64)
	b.Width = v["width"]
	b.Height = v["height"]
	b.AdWidth = v["adWidth"]
	b.AdHeight = v["adHeight"]
	b.Digital = media.Zero(b.AdWidth).Sign() > 0 || media.Zero(b.AdHeight).Sign() > 0
}
func readMediaBoard(ctx context.Context, tx *sql.Tx, id int64) (models.MediaBoard, error) {
	return scanMediaBoard(tx.QueryRowContext(ctx, `SELECT `+mediaBoardCols+mediaBoardJoins+` WHERE unit.id=$1`, id))
}

const mediaQuotesCTE = `WITH native_quote_flags AS MATERIALIZED(SELECT s.id,rfp.quote_forced_flags(s.lines) flags FROM rfp.requests request JOIN rfp.submissions s ON s.request_id=request.id WHERE request.campaign_id=$1),base_quotes AS MATERIALIZED(SELECT DISTINCT ON(unit_id) * FROM(
 SELECT a.unit_id,'source'::text origin,a.id,coalesce(a.available,0) available,coalesce(a.four_week_rate,0)::text rate,coalesce(a.production,0)::text production,coalesce(a.installation,0)::text installation,coalesce(a.spots,0) spots,coalesce(a.start_raw,'') start_date,coalesce(a.end_raw,'') end_date,coalesce(a.notes,'') notes,0 priority,coalesce(raw.data->>'forcedProduction','0')='1' forced_production,coalesce(raw.data->>'hidden','0')='1' hidden,coalesce(a.notes,'')='ai_generated' generated
 FROM readmodel.rfp_availability a JOIN legacy.current_snapshot cs ON cs.snapshot_id=a.snapshot_id LEFT JOIN legacy.records raw ON raw.snapshot_id=a.snapshot_id AND raw.source_table='availability' AND raw.source_id=a.id WHERE a.campaign_id=$1 AND a.row_status=1
 UNION ALL SELECT l.unit_id,'submission',l.submission_id,l.available,l.four_week_rate::text,l.production::text,l.installation::text,l.spots,coalesce(l.start_date::text,''),coalesce(l.end_date::text,''),l.notes,1,coalesce(flags.flags->>l.unit_id::text,'false')='true',false hidden,false generated
 FROM rfp.submission_lines l JOIN rfp.submissions s ON s.id=l.submission_id JOIN native_quote_flags flags ON flags.id=s.id JOIN rfp.requests q ON q.id=s.request_id WHERE q.campaign_id=$1
  ) all_quotes ORDER BY unit_id,priority DESC,id DESC),quotes AS MATERIALIZED(
 SELECT q.unit_id,q.origin,q.id,coalesce(reconfirmation.available,q.available)available,q.rate,q.production,q.installation,q.spots,q.start_date,q.end_date,q.notes,q.priority,q.forced_production,q.hidden,q.generated
 FROM base_quotes q LEFT JOIN confirmation.availability($1)reconfirmation ON reconfirmation.unit_id=q.unit_id) `

func candidateWhere(q models.MediaQuery) (string, []any) {
	args := []any{}
	where := ` AND unit.row_status=1 AND unit.status=1 AND vendor.type_id=3 AND vendor.business_status=1 AND NOT vendor.is_deleted`
	add := func(expr string, value any) {
		args = append(args, value)
		where += " AND " + fmt.Sprintf(expr, len(args)+1)
	}
	if q.Query != "" {
		add("concat_ws(' ',unit.id,unit.unit_number,unit.name,vendor.name,unit.market,unit.city) ILIKE $%d", literalSearch(q.Query))
	}
	if q.MarketID != nil {
		add("coalesce(im.market_id,0)=$%d", *q.MarketID)
	}
	if q.VendorID > 0 {
		add("unit.company_id=$%d", q.VendorID)
	}
	if q.FormatID > 0 {
		add("inventory_rule.type_id=$%d", q.FormatID)
	}
	if q.RequestedOnly {
		where += ` AND(NOT EXISTS(SELECT 1 FROM readmodel.effective_campaign_markets mk JOIN legacy.current_snapshot requested_snapshot ON requested_snapshot.snapshot_id=mk.snapshot_id WHERE mk.campaign_id=$1)
 OR im.market_id IN(SELECT mk.market_id FROM readmodel.effective_campaign_markets mk JOIN legacy.current_snapshot requested_snapshot ON requested_snapshot.snapshot_id=mk.snapshot_id WHERE mk.campaign_id=$1)
 OR inventory_rule.cbsa_id IN(SELECT mk.market_id FROM readmodel.effective_campaign_markets mk JOIN legacy.current_snapshot requested_snapshot ON requested_snapshot.snapshot_id=mk.snapshot_id WHERE mk.campaign_id=$1))`
	}
	if q.Source == "responses" {
		where += ` AND quote.available=1 AND quote.rate::numeric>0`
	}
	return where, args
}
func readCandidates(ctx context.Context, tx *sql.Tx, p models.Campaign, q models.MediaQuery, ids []int64) ([]models.MediaCandidate, int64, error) {
	started := time.Now()
	out := []models.MediaCandidate{}
	where, args := candidateWhere(q)
	args = append([]any{p.ID}, args...)
	if len(ids) > 0 {
		args = append(args, pq.Array(ids))
		where += fmt.Sprintf(` AND unit.id=ANY($%d)`, len(args))
	}
	joins := mediaBoardJoins + ` LEFT JOIN quotes quote ON quote.unit_id=unit.id `
	baseJoins := joins
	var total int64
	if e := tx.QueryRowContext(ctx, mediaQuotesCTE+` SELECT count(*)`+joins+` WHERE true`+where, args...).Scan(&total); e != nil {
		return out, 0, e
	}
	slog.Debug("media candidates counted", "duration", time.Since(started))
	// Price suggestions preserve provenance and are deterministic. Exact-party scope
	// matches the original helper; row deletion/status is retained, not guessed.
	cols := mediaBoardCols + `,coalesce(quote.origin,''),coalesce(quote.id,0),coalesce(quote.available,0),coalesce(quote.rate,'0'),coalesce(quote.production,'0'),coalesce(quote.installation,'0'),coalesce(quote.spots,0),coalesce(quote.start_date,''),coalesce(quote.end_date,''),coalesce(quote.notes,''),coalesce(quote.forced_production,false),
 coalesce(history.client_rate::text,''),coalesce(history.campaign_id,0),coalesce(history.id,0),coalesce(history.scope,''),
 coalesce((SELECT jsonb_agg(jsonb_build_object('id',m.id,'revision',coalesce(n.revision,0)) ORDER BY m.id) FROM readmodel.effective_campaign_media m LEFT JOIN campaign_media.entries n ON n.id=m.id WHERE m.snapshot_id=unit.snapshot_id AND m.campaign_id=$1 AND m.unit_id=unit.id AND m.row_status=1),'[]'),
 EXISTS(SELECT 1 FROM readmodel.effective_campaign_blacklist x WHERE x.snapshot_id=unit.snapshot_id AND x.campaign_id=$1 AND x.unit_id=unit.id)`
	args = append(args, p.ClientID, p.AgencyID)
	clientArg, agencyArg := len(args)-1, len(args)
	joins += fmt.Sprintf(` LEFT JOIN LATERAL(SELECT m.id,m.campaign_id,m.client_rate,CASE WHEN p.client_id=$%d AND $%d>0 THEN 'client' ELSE 'agency' END scope FROM readmodel.effective_campaign_media m JOIN readmodel.effective_campaigns p ON p.snapshot_id=m.snapshot_id AND p.id=m.campaign_id WHERE m.snapshot_id=unit.snapshot_id AND m.unit_id=unit.id AND m.campaign_id<>$1 AND m.client_rate>0 AND(p.client_id=$%d AND $%d>0 OR p.agency_id=$%d AND $%d>0) ORDER BY CASE WHEN p.client_id=$%d AND $%d>0 THEN 0 ELSE 1 END,m.id DESC LIMIT 1) history ON true `, clientArg, clientArg, clientArg, clientArg, agencyArg, agencyArg, clientArg, clientArg)
	args = append(args, q.PageSize, (q.Page-1)*q.PageSize)
	order := `vendor.name,unit.market,unit.unit_number,unit.id`
	if q.Sort == "market" {
		order = `unit.market,vendor.name,unit.unit_number,unit.id`
	}
	if q.Sort == "unit" {
		order = `unit.unit_number,unit.id`
	}
	if q.Sort == "vendor_quote" {
		order = `quote.rate::numeric DESC NULLS LAST,unit.id`
	}
	pageCTE := strings.TrimSpace(mediaQuotesCTE) + `, candidate_page AS MATERIALIZED(SELECT unit.id` + baseJoins + ` WHERE true` + where + ` ORDER BY ` + order + fmt.Sprintf(` LIMIT $%d OFFSET $%d) `, len(args)-1, len(args))
	enrichedJoins := strings.Replace(joins, " FROM readmodel.inventory unit", " FROM candidate_page selected_page JOIN readmodel.inventory unit ON unit.id=selected_page.id", 1)
	rows, e := tx.QueryContext(ctx, pageCTE+` SELECT `+cols+enrichedJoins+` ORDER BY `+order, args...)
	if e != nil {
		return out, total, e
	}
	slog.Debug("media candidates page queried", "duration", time.Since(started))
	defer rows.Close()
	for rows.Next() {
		var v models.MediaCandidate
		var raw, existing []byte
		b := &v.Board
		x := &v.Quote
		if e = rows.Scan(&b.ID, &b.Number, &b.Name, &b.VendorID, &b.Vendor, &b.MarketID, &b.Market, &b.Format, &b.City, &b.State, &b.ZIP, &b.Active, &b.Latitude, &b.Longitude, &raw, &b.PhotoFee, &x.Origin, &x.ID, &x.Available, &x.Rate, &x.Production, &x.Install, &x.Spots, &x.Start, &x.End, &x.Notes, &x.ForcedProduction, &v.HistoricRate, &v.HistoricCampaign, &v.HistoricEntry, &v.HistoricScope, &existing, &v.Excluded); e != nil {
			return out, total, e
		}
		fillMediaBoard(b, raw)
		if e = json.Unmarshal(existing, &v.Existing); e != nil {
			return out, total, e
		}
		x.Fingerprint = mediaHash(*x)
		v.Fingerprint = mediaHash(struct {
			Board        models.MediaBoard
			Quote        models.MediaQuote
			History      string
			HistoryEntry int64
			Excluded     bool
			Existing     []models.MediaChoice
		}{v.Board, v.Quote, v.HistoricRate, v.HistoricEntry, v.Excluded, v.Existing})
		out = append(out, v)
	}
	slog.Debug("media candidates page read", "duration", time.Since(started))
	return out, total, rows.Err()
}
func (r *CampaignMedia) Candidates(ctx context.Context, a models.StaffProfile, id int64, q models.MediaQuery) (models.MediaWorkspace, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	tx, e := beginTrackedTx(ctx, r.db, &sql.TxOptions{Isolation: sql.LevelRepeatableRead}, a, "campaign_media_candidates.go.Candidates")
	if e != nil {
		return models.MediaWorkspace{}, e
	}
	defer tx.Rollback()
	d, e := mediaBase(ctx, tx, a, id, q)
	if e != nil {
		return d, e
	}
	d.Candidates, d.Total, e = readCandidates(ctx, tx, d.Campaign, q, nil)
	if e != nil {
		return d, e
	}
	return d, tx.Commit()
}
func (r *CampaignMedia) exclusionsPage(ctx context.Context, tx *sql.Tx, d models.MediaWorkspace) (models.MediaWorkspace, error) {
	where := ` WHERE x.campaign_id=$1`
	args := []any{d.Campaign.ID}
	if d.Query.Query != "" {
		args = append(args, literalSearch(d.Query.Query))
		where += ` AND concat_ws(' ',x.id,x.unit_id,unit.unit_number,unit.name,vendor.name,unit.market) ILIKE $2`
	}
	joins := ` FROM readmodel.effective_campaign_blacklist x JOIN legacy.current_snapshot cs ON cs.snapshot_id=x.snapshot_id LEFT JOIN campaign_media.exclusions n ON n.id=x.id LEFT JOIN readmodel.inventory unit ON unit.snapshot_id=x.snapshot_id AND unit.id=x.unit_id LEFT JOIN crm.companies vendor ON vendor.id=unit.company_id`
	addFilter := func(expr string, v any) { args = append(args, v); where += " AND " + fmt.Sprintf(expr, len(args)) }
	if d.Query.MarketID != nil {
		addFilter("coalesce((SELECT im.market_id FROM readmodel.inventory_markets im WHERE im.snapshot_id=x.snapshot_id AND im.unit_id=x.unit_id),0)=$%d", *d.Query.MarketID)
	}
	if d.Query.VendorID > 0 {
		addFilter("unit.company_id=$%d", d.Query.VendorID)
	}
	if d.Query.FormatID > 0 {
		addFilter("(SELECT r.type_id FROM readmodel.rfp_inventory_rules r WHERE r.snapshot_id=x.snapshot_id AND r.unit_id=x.unit_id)=$%d", d.Query.FormatID)
	}

	if e := tx.QueryRowContext(ctx, `SELECT count(*)`+joins+where, args...).Scan(&d.Total); e != nil {
		return d, e
	}
	args = append(args, d.Query.PageSize, (d.Query.Page-1)*d.Query.PageSize)
	rows, e := tx.QueryContext(ctx, `SELECT x.id,x.unit_id,coalesce(n.revision,0),coalesce(unit.unit_number,''),coalesce(unit.name,''),coalesce(vendor.name,''),coalesce(unit.market,''),unit.id IS NOT NULL`+joins+where+fmt.Sprintf(` ORDER BY `+map[string]string{"line": "x.id", "unit": "unit.unit_number,x.id", "vendor": "vendor.name,x.id", "market": "unit.market,x.id"}[d.Query.Sort]+` LIMIT $%d OFFSET $%d`, len(args)-1, len(args)), args...)
	if e != nil {
		return d, e
	}
	for rows.Next() {
		v := models.MediaEntry{CampaignID: d.Campaign.ID, Values: map[string]string{"rowStatus": "1", "status": "excluded"}, Warnings: []string{}}
		if e = rows.Scan(&v.ID, &v.UnitID, &v.Revision, &v.Board.Number, &v.Board.Name, &v.Board.Vendor, &v.Board.Market, &v.Board.Found); e != nil {
			break
		}
		v.Board.ID = v.UnitID
		d.Entries = append(d.Entries, v)
	}
	if e == nil {
		e = rows.Err()
	}
	rows.Close()
	if e != nil {
		return d, e
	}
	return d, tx.Commit()
}
