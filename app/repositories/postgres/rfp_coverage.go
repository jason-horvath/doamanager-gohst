package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"gohst/app/models"
	"gohst/app/services"
	"time"
)

type RFPCoverage struct{ db *sql.DB }

func NewRFPCoverage(db *sql.DB) *RFPCoverage { return &RFPCoverage{db} }

// This query counts physical boards once. Draft tables never participate.
const coverageCTE = `WITH cohort AS MATERIALIZED(
 SELECT coalesce((z.data->>'companyId')::bigint,0) company_id,(z.data->>'queueRows')::bigint queue_rows FROM rfp_coverage.source z JOIN rfp_coverage.import imp ON imp.snapshot_id=z.snapshot_id WHERE z.source_table='rfp_queue_cohort' AND (z.data->>'proposalId')::bigint=$1
 UNION ALL SELECT company_id,0 FROM rfp.requests WHERE campaign_id=$1 AND native
), vendors AS MATERIALIZED(SELECT company_id,sum(queue_rows)::bigint queue_rows FROM cohort GROUP BY company_id),
 answers AS MATERIALIZED(SELECT DISTINCT ON(unit_id) unit_id,available,origin,evidence_id FROM(
 SELECT unit_id,coalesce(available,0) available,'source'::text origin,id evidence_id,0 priority FROM readmodel.rfp_availability a JOIN legacy.current_snapshot cs ON cs.snapshot_id=a.snapshot_id WHERE a.campaign_id=$1 AND a.row_status=1
 UNION ALL SELECT l.unit_id,l.available,'submission',s.id,1 FROM rfp.submission_lines l JOIN rfp.submissions s ON s.id=l.submission_id JOIN rfp.requests q ON q.id=s.request_id WHERE q.campaign_id=$1
 ) x ORDER BY unit_id,priority DESC,evidence_id DESC),
 scope AS MATERIALIZED(SELECT b.id,b.company_id,b.unit_number,b.market,b.media_type,concat_ws(' - ',nullif(b.name,''),nullif(b.address,''),nullif(b.city,''),nullif(b.state,''),nullif(b.postal_code,'')) address,b.latitude,b.longitude,coalesce(i.market_id,0) market_id,coalesce(i.cbsa_id,0) cbsa_id,
 coalesce(a.available,0) available,coalesce(a.origin,'') origin,coalesce(a.evidence_id,0) evidence_id
 FROM readmodel.inventory b JOIN legacy.current_snapshot cs ON cs.snapshot_id=b.snapshot_id
 JOIN readmodel.rfp_inventory_rules i ON i.snapshot_id=b.snapshot_id AND i.unit_id=b.id
 JOIN readmodel.effective_rfp_campaign_rules p ON p.snapshot_id=b.snapshot_id AND p.campaign_id=$1
 JOIN vendors v ON v.company_id=b.company_id JOIN crm.companies co ON co.id=b.company_id AND co.type_id=3 AND co.business_status=1 AND NOT co.is_deleted
 LEFT JOIN legacy.records cr ON cr.snapshot_id=b.snapshot_id AND cr.source_table='company' AND cr.source_id=co.legacy_id
 LEFT JOIN answers a ON a.unit_id=b.id
 WHERE b.row_status=1 AND(b.status=1 OR a.unit_id IS NOT NULL)
 AND(NOT EXISTS(SELECT 1 FROM readmodel.effective_campaign_markets m WHERE m.snapshot_id=b.snapshot_id AND m.campaign_id=$1) OR EXISTS(SELECT 1 FROM readmodel.effective_campaign_markets m WHERE m.snapshot_id=b.snapshot_id AND m.campaign_id=$1 AND(m.market_id=i.market_id OR m.market_id=i.cbsa_id)))
 AND(cardinality(p.format_ids)=0 OR i.type_id=ANY(p.format_ids))
 AND(p.strength NOT IN('A','B','C') OR i.strength='' OR p.strength='A' AND i.strength='A' OR p.strength='B' AND i.strength IN('A','B') OR p.strength='C' AND i.strength IN('A','B','C'))
 AND(NOT p.discount_agency OR coalesce(cr.data->>'discountAgency','0')='1')
 AND NOT EXISTS(SELECT 1 FROM readmodel.effective_campaign_blacklist x WHERE x.snapshot_id=b.snapshot_id AND x.campaign_id=$1 AND x.unit_id=b.id)
), summary AS(SELECT v.company_id,coalesce(c.name,'Unknown vendor #'||v.company_id::text) name,v.queue_rows,coalesce(q.native,false) native,coalesce(q.state,'unpublished') request_state,coalesce(q.id,0) request_id,
 (EXISTS(SELECT 1 FROM rfp.submissions s WHERE s.request_id=q.id AND s.outcome='declined') AND (SELECT outcome FROM rfp.submissions s WHERE s.request_id=q.id ORDER BY s.id DESC LIMIT 1)='declined') declined,
 (SELECT count(*) FROM answers a JOIN readmodel.inventory b ON b.id=a.unit_id JOIN legacy.current_snapshot cs ON cs.snapshot_id=b.snapshot_id WHERE b.company_id=v.company_id AND a.available IN(1,2)) response_boards,
 count(sc.id) boards,count(sc.id) FILTER(WHERE sc.available=1) yes,count(sc.id) FILTER(WHERE sc.available=2) no,count(sc.id) FILTER(WHERE sc.available NOT IN(1,2)) unanswered,count(sc.id) FILTER(WHERE sc.available NOT IN(1,2) AND sc.origin<>'') unknown,
 (EXISTS(SELECT 1 FROM rfp.submissions s WHERE s.request_id=q.id) OR EXISTS(SELECT 1 FROM answers a JOIN readmodel.inventory b ON b.id=a.unit_id JOIN legacy.current_snapshot cs ON cs.snapshot_id=b.snapshot_id WHERE b.company_id=v.company_id AND a.available IN(1,2))) responded
 FROM vendors v LEFT JOIN crm.companies c ON c.id=v.company_id LEFT JOIN rfp.requests q ON q.campaign_id=$1 AND q.company_id=v.company_id LEFT JOIN scope sc ON sc.company_id=v.company_id AND($3::bigint=0 OR (sc.market_id=$3 OR sc.cbsa_id=$3))
 GROUP BY v.company_id,c.name,v.queue_rows,q.id,q.native,q.state)
`
const coverageVendorWhere = ` WHERE ($2::bigint=0 OR company_id=$2) AND name ILIKE $4 AND($5='all' OR $5='waiting' AND(NOT responded OR unanswered>0) OR $5='answered' AND responded OR $5='yes' AND yes>0 OR $5='no' AND no>0 OR $5='unknown' AND unknown>0)`
const coverageBoardWhere = ` WHERE ($2::bigint=0 OR sc.company_id=$2) AND($3::bigint=0 OR (sc.market_id=$3 OR sc.cbsa_id=$3)) AND concat_ws(' ',sc.unit_number,sc.id::text,sc.market,sc.address,c.name) ILIKE $4 AND($5='all' OR $5='waiting' AND sc.available NOT IN(1,2) OR $5='answered' AND sc.available IN(1,2) OR $5='yes' AND sc.available=1 OR $5='no' AND sc.available=2 OR $5='unknown' AND sc.available NOT IN(1,2) AND sc.origin<>'')`

func coverageArgs(c int64, f models.RFPCoverageFilter) []any {
	return []any{c, f.CompanyID, f.MarketID, literalSearch(f.Query), f.State}
}
func (r *RFPCoverage) begin(ctx context.Context, a models.StaffProfile, c int64) (*sql.Tx, models.Campaign, error) {
	tx, e := beginTrackedTx(ctx, r.db, &sql.TxOptions{Isolation: sql.LevelRepeatableRead}, a, "rfp_coverage.go.begin")
	if e != nil {
		return nil, models.Campaign{}, e
	}
	p, _, e := documentAccess(ctx, tx, a, c, 0, false)
	if e != nil {
		tx.Rollback()
		return nil, p, e
	}
	return tx, p, nil
}
func (r *RFPCoverage) Coverage(ctx context.Context, a models.StaffProfile, c int64, f models.RFPCoverageFilter) (models.RFPCoverage, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	d := models.RFPCoverage{Filter: f, Vendors: []models.RFPCoverageVendor{}, Boards: []models.RFPCoverageBoard{}, Markets: []models.FlightOption{}}
	tx, p, e := r.begin(ctx, a, c)
	if e != nil {
		return d, e
	}
	defer tx.Rollback()
	d.Campaign = p
	if e = tx.QueryRowContext(ctx, `SELECT (SELECT s.captured_at FROM rfp_coverage.snapshots s JOIN rfp_coverage.import i ON i.snapshot_id=s.id),(SELECT s.captured_at FROM legacy.snapshots s JOIN legacy.current_snapshot cs ON cs.snapshot_id=s.id)`).Scan(&d.ImportedAt, &d.BaseCapturedAt); e != nil {
		return d, e
	}
	args := coverageArgs(c, f)
	// Totals describe the campaign/market; searching/pagination never changes the denominator.
	totalsArgs := coverageArgs(c, models.RFPCoverageFilter{MarketID: f.MarketID, State: "all"})
	e = tx.QueryRowContext(ctx, coverageCTE+`SELECT count(*),count(*) FILTER(WHERE responded),count(*) FILTER(WHERE NOT responded),coalesce(sum(boards),0),coalesce(sum(yes),0),coalesce(sum(no),0),coalesce(sum(unanswered),0),coalesce(sum(unknown),0) FROM summary`+coverageVendorWhere, totalsArgs...).Scan(&d.Totals.Vendors, &d.Totals.Responded, &d.Totals.Waiting, &d.Totals.Boards, &d.Totals.Yes, &d.Totals.No, &d.Totals.Unanswered, &d.Totals.Unknown)
	if e != nil {
		return d, e
	}
	if f.CompanyID == 0 {
		if e = tx.QueryRowContext(ctx, coverageCTE+`SELECT count(*) FROM summary`+coverageVendorWhere, args...).Scan(&d.Total); e != nil {
			return d, e
		}
		rows, e := tx.QueryContext(ctx, coverageCTE+`SELECT company_id,name,queue_rows,native,request_state,request_id,coalesce(declined,false),response_boards,boards,yes,no,unanswered,unknown,responded FROM summary`+coverageVendorWhere+` ORDER BY unanswered DESC,lower(name),company_id LIMIT 25 OFFSET $6`, append(args, (f.Page-1)*25)...)
		if e != nil {
			return d, e
		}
		for rows.Next() {
			var v models.RFPCoverageVendor
			var responded bool
			e = rows.Scan(&v.ID, &v.Name, &v.QueueRows, &v.Native, &v.RequestState, &v.RequestID, &v.Declined, &v.ResponseBoards, &v.Counts.Boards, &v.Counts.Yes, &v.Counts.No, &v.Counts.Unanswered, &v.Counts.Unknown, &responded)
			if e != nil {
				break
			}
			if responded {
				v.Counts.Responded = 1
			}
			d.Vendors = append(d.Vendors, v)
		}
		if e == nil {
			e = rows.Err()
		}
		rows.Close()
		if e != nil {
			return d, e
		}
	} else {
		if e = tx.QueryRowContext(ctx, coverageCTE+`SELECT count(*) FROM vendors WHERE company_id=$2 AND $3::bigint>=0 AND $4::text IS NOT NULL AND $5::text IS NOT NULL`, args...).Scan(&d.Total); e != nil {
			return d, e
		}
		if d.Total == 0 {
			return d, services.ErrNotFound
		}
		var v models.RFPCoverageVendor
		var responded bool
		detailArgs := coverageArgs(c, models.RFPCoverageFilter{CompanyID: f.CompanyID, MarketID: f.MarketID, State: "all"})
		e = tx.QueryRowContext(ctx, coverageCTE+`SELECT company_id,name,queue_rows,native,request_state,request_id,coalesce(declined,false),response_boards,boards,yes,no,unanswered,unknown,responded FROM summary`+coverageVendorWhere, detailArgs...).Scan(&v.ID, &v.Name, &v.QueueRows, &v.Native, &v.RequestState, &v.RequestID, &v.Declined, &v.ResponseBoards, &v.Counts.Boards, &v.Counts.Yes, &v.Counts.No, &v.Counts.Unanswered, &v.Counts.Unknown, &responded)
		if e != nil {
			return d, e
		}
		if responded {
			v.Counts.Responded = 1
		}
		d.Vendors = append(d.Vendors, v)
		d.Boards, d.Total, e = coverageBoards(ctx, tx, c, f, 50)
		if e != nil {
			return d, e
		}
	}
	rows, e := tx.QueryContext(ctx, coverageCTE+`SELECT market_id::text,market FROM(SELECT DISTINCT market_id,market FROM scope UNION SELECT DISTINCT pm.market_id,coalesce(m.data->>'dmaShort',m.data->>'dma','Unknown market') FROM readmodel.effective_campaign_markets pm JOIN legacy.current_snapshot cs ON cs.snapshot_id=pm.snapshot_id LEFT JOIN legacy.records m ON m.snapshot_id=pm.snapshot_id AND m.source_table='lu_market' AND m.source_id=pm.market_id WHERE pm.campaign_id=$1) options WHERE $2::bigint>=0 AND $3::bigint>=0 AND $4::text IS NOT NULL AND $5::text IS NOT NULL ORDER BY market,market_id`, args...)
	if e != nil {
		return d, e
	}
	for rows.Next() {
		var o models.FlightOption
		if e = rows.Scan(&o.Value, &o.Label); e != nil {
			break
		}
		d.Markets = append(d.Markets, o)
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
func coverageBoards(ctx context.Context, tx *sql.Tx, c int64, f models.RFPCoverageFilter, size int) ([]models.RFPCoverageBoard, int64, error) {
	out := []models.RFPCoverageBoard{}
	var total int64
	args := coverageArgs(c, f)
	from := ` FROM scope sc LEFT JOIN crm.companies c ON c.id=sc.company_id` + coverageBoardWhere
	if e := tx.QueryRowContext(ctx, coverageCTE+`SELECT count(*)`+from, args...).Scan(&total); e != nil {
		return out, total, e
	}
	rows, e := tx.QueryContext(ctx, coverageCTE+`SELECT sc.id,sc.company_id,coalesce(c.name,''),sc.unit_number,sc.market_id,sc.market,sc.media_type,sc.address,sc.available,sc.origin,sc.evidence_id,sc.latitude,sc.longitude,((SELECT count(*) FROM readmodel.rfp_availability z JOIN legacy.current_snapshot s ON s.snapshot_id=z.snapshot_id WHERE z.campaign_id=$1 AND z.unit_id=sc.id)+(SELECT count(*) FROM rfp.submission_lines l JOIN rfp.submissions z ON z.id=l.submission_id JOIN rfp.requests q ON q.id=z.request_id WHERE q.campaign_id=$1 AND l.unit_id=sc.id))`+from+` ORDER BY sc.market,sc.unit_number,sc.id LIMIT $6 OFFSET $7`, append(args, size, (f.Page-1)*size)...)
	if e != nil {
		return out, total, e
	}
	defer rows.Close()
	for rows.Next() {
		var b models.RFPCoverageBoard
		if e = rows.Scan(&b.ID, &b.CompanyID, &b.Vendor, &b.Number, &b.MarketID, &b.Market, &b.Format, &b.Address, &b.Available, &b.Provenance, &b.EvidenceID, &b.Latitude, &b.Longitude, &b.HistoryRows); e != nil {
			return out, total, e
		}
		out = append(out, b)
	}
	return out, total, rows.Err()
}
func (r *RFPCoverage) Evidence(ctx context.Context, a models.StaffProfile, c, id int64, page int) (models.RFPCoverageHistory, error) {
	d := models.RFPCoverageHistory{CampaignID: c, BoardID: id, Page: page, Items: []models.RFPCoverageEvidence{}}
	tx, _, e := r.begin(ctx, a, c)
	if e != nil {
		return d, e
	}
	defer tx.Rollback()
	q := `WITH evidence AS(SELECT a.id,'source' origin,coalesce(a.created_raw,'') date,coalesce(a.row_status,0)<>1 deleted,original.data::text body,coalesce(a.available,0) available,coalesce(a.entered_rate::text,'') rate,coalesce(a.rate_type,0) rate_type,coalesce(a.production::text,'') production,coalesce(a.installation::text,'') installation,coalesce(a.spots,0) spots,coalesce(a.notes,'') notes FROM readmodel.rfp_availability a JOIN legacy.current_snapshot cs ON cs.snapshot_id=a.snapshot_id JOIN legacy.records original ON original.snapshot_id=a.snapshot_id AND original.source_table='availability' AND original.source_id=a.id WHERE a.campaign_id=$1 AND a.unit_id=$2 UNION ALL SELECT s.id,'submission',s.created_at::text,false,(to_jsonb(l)||jsonb_build_object('outcome',s.outcome))::text,l.available,l.entered_rate::text,l.rate_type,l.production::text,l.installation::text,l.spots,l.notes FROM rfp.submission_lines l JOIN rfp.submissions s ON s.id=l.submission_id JOIN rfp.requests r ON r.id=s.request_id WHERE r.campaign_id=$1 AND l.unit_id=$2) `
	if e = tx.QueryRowContext(ctx, q+`SELECT count(*) FROM evidence`, c, id).Scan(&d.Total); e != nil {
		return d, e
	}
	if d.Total == 0 {
		return d, services.ErrNotFound
	}
	rows, e := tx.QueryContext(ctx, q+`SELECT id,origin,date,deleted,body,available,rate,rate_type,production,installation,spots,notes FROM evidence ORDER BY origin DESC,id DESC LIMIT 25 OFFSET $3`, c, id, (page-1)*25)
	if e != nil {
		return d, e
	}
	for rows.Next() {
		var v models.RFPCoverageEvidence
		if e = rows.Scan(&v.ID, &v.Origin, &v.Date, &v.Deleted, &v.Body, &v.Line.Available, &v.Line.Rate, &v.Line.RateType, &v.Line.Production, &v.Line.Installation, &v.Line.Spots, &v.Line.Notes); e != nil {
			break
		}
		var pretty any
		if json.Unmarshal([]byte(v.Body), &pretty) == nil {
			b, _ := json.MarshalIndent(pretty, "", "  ")
			v.Body = string(b)
		}
		d.Items = append(d.Items, v)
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
