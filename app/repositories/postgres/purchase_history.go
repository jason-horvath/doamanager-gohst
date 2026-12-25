package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"github.com/lib/pq"
	"gohst/app/media"
	"gohst/app/models"
	"gohst/app/planner"
	"gohst/app/purchases"
	"gohst/app/services"
	"math/big"
	"sort"
	"strconv"
	"strings"
	"time"
)

type PurchaseHistory struct{ db *sql.DB }

func NewPurchaseHistory(db *sql.DB) *PurchaseHistory { return &PurchaseHistory{db} }
func (r *PurchaseHistory) Inspect(ctx context.Context, a models.StaffProfile, c int64, q purchases.Query) (purchases.Report, error) {
	out := purchases.Report{RunID: q.RunID, Policy: purchases.PolicyVersion, Items: []purchases.Entry{}, Years: []purchases.Year{}, Warnings: []string{}, Page: q.Page}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	tx, e := beginTrackedTx(ctx, r.db, &sql.TxOptions{Isolation: sql.LevelRepeatableRead}, a, "purchases.Inspect")
	if e != nil {
		return out, e
	}
	defer tx.Rollback()
	out.Campaign, e = mediaAccess(ctx, tx, a, c, false)
	if e != nil {
		return out, e
	}
	out.AgencyID = out.Campaign.AgencyID
	out.ClientID = out.Campaign.ClientID
	out.Agency = out.Campaign.AgencyName
	out.Client = out.Campaign.ClientName
	var flightSnapshot sql.NullInt64
	e = tx.QueryRowContext(ctx, `SELECT snapshot_id,clock_timestamp(),(SELECT snapshot_id FROM flights.import) FROM legacy.current_snapshot`).Scan(&out.SourceID, &out.ObservedAt, &flightSnapshot)
	if e != nil {
		return out, e
	}
	out.FlightsImported = flightSnapshot.Valid
	out.Board, e = readMediaBoard(ctx, tx, q.BoardID)
	if e != nil && e != sql.ErrNoRows {
		return out, e
	}
	found := e == nil
	currentInventoryActive := found && out.Board.Active
	if q.RunID > 0 {
		job, err := plannerRunSummary(ctx, tx, c, q.RunID)
		if err != nil {
			return out, err
		}
		if job.State != "ready" {
			return out, services.ErrConflict
		}
		var header []byte
		var member bool
		e = tx.QueryRowContext(ctx, `SELECT jsonb_build_object('campaign',jsonb_build_object('agency_id',payload->'campaign'->'agency_id','client_id',payload->'campaign'->'client_id','agency_name',payload->'campaign'->'agency_name','client_name',payload->'campaign'->'client_name'),'purchase_history_version',payload->'purchase_history_version'),EXISTS(SELECT 1 FROM planner.cards WHERE run_id=$1 AND board_id=$2) OR EXISTS(SELECT 1 FROM jsonb_array_elements(CASE WHEN jsonb_typeof(payload->'current')='array' THEN payload->'current' ELSE '[]'::jsonb END)x WHERE(x->>'unit_id')::bigint=$2) FROM planner.runs WHERE id=$1`, q.RunID, q.BoardID).Scan(&header, &member)
		if e != nil {
			return out, e
		}
		if !member {
			return out, services.ErrNotFound
		}
		var snapshot planner.Snapshot
		if e = json.Unmarshal(header, &snapshot); e != nil {
			return out, e
		}
		out.AgencyID = snapshot.Campaign.AgencyID
		out.ClientID = snapshot.Campaign.ClientID
		out.Agency = snapshot.Campaign.AgencyName
		out.Client = snapshot.Campaign.ClientName
		out.FrozenPolicy = snapshot.PurchaseHistoryVersion
		var board, quote []byte
		frozen := purchases.Counts{}
		e = tx.QueryRowContext(ctx, `SELECT data->'board',(data->>'previous_agency')::bigint,(data->>'previous_client')::bigint,jsonb_build_object('origin',data->'quote'->'origin','id',data->'quote'->'id','available',data->'quote'->'available','rate',data->'quote'->'rate','spots',data->'quote'->'spots','start',data->'quote'->'start','end',data->'quote'->'end') FROM planner.cards WHERE run_id=$1 AND board_id=$2`, q.RunID, q.BoardID).Scan(&board, &frozen.Agency, &frozen.Client, &quote)
		if e != nil && e != sql.ErrNoRows {
			return out, e
		}
		if e == nil {
			out.Frozen = &frozen
			if !found {
				if e = json.Unmarshal(board, &out.Board); e != nil {
					return out, e
				}
				found = true
			}
			if string(quote) != "null" {
				out.FrozenQuote = &models.MediaQuote{}
				if e = json.Unmarshal(quote, out.FrozenQuote); e != nil {
					return out, e
				}
				if out.FrozenQuote.Origin == "" && out.FrozenQuote.ID == 0 {
					out.FrozenQuote = nil
				}
			}
		}
		if out.AgencyID != out.Campaign.AgencyID || out.ClientID != out.Campaign.ClientID {
			out.Warnings = append(out.Warnings, "Campaign parties changed after this run. This inspector uses its captured agency/client; open campaign purchase history for current parties.")
		}
		if out.FrozenPolicy < purchases.PolicyVersion {
			out.Warnings = append(out.Warnings, "This run used an older purchase definition. Frozen counts are retained; create a fresh run for corrected selected won-Media history.")
		}
	}
	if !found {
		var member bool
		e = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM readmodel.effective_campaign_media WHERE snapshot_id=$1 AND campaign_id=$2 AND unit_id=$3)`, out.SourceID, c, q.BoardID).Scan(&member)
		if e != nil {
			return out, e
		}
		if !member && q.RunID == 0 {
			return out, services.ErrNotFound
		}
		out.Board = models.MediaBoard{ID: q.BoardID, Number: strconv.FormatInt(q.BoardID, 10)}
	}
	counts, e := purchaseCampaignCounts(ctx, tx, out.SourceID, c, out.AgencyID, out.ClientID, []int64{q.BoardID})
	if e != nil {
		return out, e
	}
	out.Counts = counts[q.BoardID]
	out.Scope = q.Scope
	agencyIDs, clientIDs := []int64{}, []int64{}
	if out.AgencyID > 0 {
		agencyIDs = append(agencyIDs, out.AgencyID)
	}
	if out.ClientID > 0 {
		clientIDs = append(clientIDs, out.ClientID)
	}
	if q.Scope == "siblings" {
		out.Family, e = purchaseFamily(ctx, tx, out.AgencyID, out.ClientID, q)
		if e != nil {
			return out, e
		}
		out.Warnings = append(out.Warnings, out.Family.Warnings...)
		out.NeedsChoice = (q.Party != "client" && out.Family.Agency.NeedsChoice) || (q.Party != "agency" && out.Family.Client.NeedsChoice)
		if out.NeedsChoice {
			out.Warnings = append(out.Warnings, "Choose an unambiguous parent group for each relevant party. No partial sibling history is displayed.")
			out.Fingerprint = planner.Hash([]any{out.SourceID, c, q.BoardID, q.RunID, out.Family})
			return out, nil
		}
		agencyIDs = out.Family.Agency.IDs
		clientIDs = out.Family.Client.IDs
		groups, err := purchaseGroupCounts(ctx, tx, out.SourceID, c, agencyIDs, clientIDs, []int64{q.BoardID})
		if err != nil {
			return out, err
		}
		value := groups[q.BoardID]
		if out.Family.Agency.NeedsChoice {
			value.Agency = nil
			value.LastAgencyStart = nil
		}
		if out.Family.Client.NeedsChoice {
			value.Client = nil
			value.LastClientStart = nil
		}
		if out.Family.Agency.NeedsChoice || out.Family.Client.NeedsChoice {
			value.Campaigns = nil
			value.Entries = nil
		}
		out.FamilyCounts = &value
	}

	rows, e := tx.QueryContext(ctx, `SELECT m.id,p.id,p.name,coalesce(ag.name,''),coalesce(cl.name,''),(coalesce(p.agency_id=ANY($4),false)),(coalesce(p.client_id=ANY($5),false)),($9>0 AND coalesce(p.agency_id,0)=$9),($10>0 AND coalesce(p.client_id,0)=$10),p.start_date::text,p.end_date::text,coalesce(stage.label,'Status '||p.stage_id::text),coalesce(m.status,0),(coalesce(m.row_status,0)<>1),coalesce(p.row_status,0)<>1,coalesce((p.stage_id=2 AND p.row_status=1 AND m.status=1 AND m.row_status=1),false),n.id IS NOT NULL,coalesce(n.revision,0),m.spots,m.client_rate::text,m.vendor_quote::text,m.production::text,m.install::text,n.updated_at,coalesce(editor.firstname||' '||editor.lastname,'')
 FROM readmodel.effective_campaign_media m JOIN readmodel.effective_campaigns p ON p.snapshot_id=m.snapshot_id AND p.id=m.campaign_id LEFT JOIN campaign_media.entries n ON n.id=m.id LEFT JOIN users editor ON editor.id=n.updated_by LEFT JOIN crm.companies ag ON ag.id=p.agency_id LEFT JOIN crm.companies cl ON cl.id=p.client_id LEFT JOIN readmodel.campaign_stages stage ON stage.snapshot_id=p.snapshot_id AND stage.kind='campaign' AND stage.id=p.stage_id
 WHERE m.snapshot_id=$1 AND m.campaign_id<>$2 AND m.unit_id=$3 AND(p.agency_id=ANY($4) OR p.client_id=ANY($5))
 AND($6='' OR p.start_date>=nullif($6,'')::date) AND($7='' OR p.start_date<=nullif($7,'')::date)
 AND($8='either' OR $8='client' AND p.client_id=ANY($5) OR $8='agency' AND p.agency_id=ANY($4) OR $8='both' AND p.agency_id=ANY($4) AND p.client_id=ANY($5))
 ORDER BY m.id LIMIT 10001`, out.SourceID, c, q.BoardID, pq.Array(agencyIDs), pq.Array(clientIDs), q.From, q.To, q.Party, out.AgencyID, out.ClientID)
	if e != nil {
		return out, e
	}
	all := []purchases.Entry{}
	campaignIDs := []int64{}
	seenCampaign := map[int64]bool{}
	for rows.Next() {
		v := purchases.Entry{}
		if e = rows.Scan(&v.ID, &v.CampaignID, &v.Campaign, &v.Agency, &v.Client, &v.AgencyMatch, &v.ClientMatch, &v.ExactAgencyMatch, &v.ExactClientMatch, &v.Start, &v.End, &v.Stage, &v.Status, &v.Deleted, &v.CampaignDeleted, &v.Qualified, &v.Native, &v.Revision, &v.Spots, &v.ClientRate, &v.VendorRate, &v.Production, &v.Installation, &v.UpdatedAt, &v.UpdatedBy); e != nil {
			break
		}
		all = append(all, v)
		if !seenCampaign[v.CampaignID] {
			seenCampaign[v.CampaignID] = true
			campaignIDs = append(campaignIDs, v.CampaignID)
		}
	}
	if e == nil {
		e = rows.Err()
	}
	rows.Close()
	if e != nil {
		return out, e
	}
	if len(all) > purchases.MaxRows {
		return out, plannerProblem("More than 10,000 past Media entries match. Choose an agency/client or narrower campaign-start dates for complete history.")
	}
	stamps := map[int64]string{}
	assignments := map[int64]int64{}
	if out.FlightsImported && len(campaignIDs) > 0 {
		rows, e = tx.QueryContext(ctx, `SELECT f.campaign_id,count(*) FILTER(WHERE NOT f.is_deleted AND NOT coalesce(parent.is_deleted,false)),md5(string_agg(f.id::text||':'||f.revision::text||':'||f.is_deleted::text||':'||coalesce(parent.is_deleted,false)::text,'|' ORDER BY f.id)) FROM flights.records f LEFT JOIN flights.records parent ON parent.kind='flight' AND parent.id=f.flight_id WHERE f.kind='assignment' AND(f.data->>'billboardId')::bigint=$1 AND f.campaign_id=ANY($2) GROUP BY f.campaign_id`, q.BoardID, pq.Array(campaignIDs))
		if e != nil {
			return out, e
		}
		for rows.Next() {
			var id, n int64
			var stamp string
			if e = rows.Scan(&id, &n, &stamp); e != nil {
				break
			}
			assignments[id] = n
			stamps[id] = stamp
		}
		if e == nil {
			e = rows.Err()
		}
		rows.Close()
		if e != nil {
			return out, e
		}
	}
	clients, vendors := []*string{}, []*string{}
	years := map[string][]purchases.Entry{}
	for i := range all {
		v := &all[i]
		if out.FlightsImported {
			n := assignments[v.CampaignID]
			v.Assignments = &n
		}
		if v.Start == nil {
			out.UnknownDates++
		}
		if v.Qualified {
			out.QualifiedEntries++
			clients = append(clients, v.ClientRate)
			vendors = append(vendors, v.VendorRate)
			year := "Unknown"
			if v.Start != nil {
				year = (*v.Start)[:4]
			}
			years[year] = append(years[year], *v)
		} else {
			out.ContextEntries++
		}
	}
	out.ScopeEntries = len(all)
	out.ClientRates = purchases.Rates(clients)
	out.VendorRates = purchases.Rates(vendors)
	yearKeys := []string{}
	for y := range years {
		yearKeys = append(yearKeys, y)
	}
	sort.Slice(yearKeys, func(i, j int) bool {
		if yearKeys[i] == "Unknown" {
			return false
		}
		if yearKeys[j] == "Unknown" {
			return true
		}
		return yearKeys[i] > yearKeys[j]
	})
	for _, y := range yearKeys {
		values := years[y]
		unique := map[int64]bool{}
		client, vendor := []*string{}, []*string{}
		for _, v := range values {
			unique[v.CampaignID] = true
			client = append(client, v.ClientRate)
			vendor = append(vendor, v.VendorRate)
		}
		out.Years = append(out.Years, purchases.Year{Year: y, Campaigns: len(unique), Entries: len(values), Client: purchases.Rates(client), Vendor: purchases.Rates(vendor)})
	}
	var quote models.MediaQuote
	var hidden, generated bool
	var requestState string
	e = tx.QueryRowContext(ctx, mediaQuotesCTE+` SELECT origin,id,available,rate,start_date,end_date,hidden,generated,coalesce((SELECT state FROM rfp.requests WHERE campaign_id=$1 AND company_id=$3),'') FROM quotes WHERE unit_id=$2`, c, q.BoardID, out.Board.VendorID).Scan(&quote.Origin, &quote.ID, &quote.Available, &quote.Rate, &quote.Start, &quote.End, &hidden, &generated, &requestState)
	if e != nil && e != sql.ErrNoRows {
		return out, e
	}
	if e == nil {
		from, until := "", ""
		if out.Campaign.StartDate != nil {
			from = *out.Campaign.StartDate
		}
		if out.Campaign.EndDate != nil {
			until = *out.Campaign.EndDate
		}
		state := planner.DiscoveryStatus(planner.DiscoveryRow{Quote: &quote, Hidden: hidden, Generated: generated, VendorRequestState: requestState}, from, until)
		if !currentInventoryActive {
			state = "inventory_unavailable"
		}
		out.Quote = &purchases.CurrentQuote{Origin: quote.Origin, ID: quote.ID, Rate: quote.Rate, Status: state}
		if state == "available" && out.VendorRates.Median != nil {
			median := media.Zero(*out.VendorRates.Median)
			if median.Sign() > 0 {
				delta := new(big.Rat).Sub(media.Zero(quote.Rate), median)
				delta.Quo(delta, median)
				delta.Mul(delta, big.NewRat(100, 1))
				text := delta.FloatString(2)
				out.VendorDifference = &text
			}
		}
	}
	out.Fingerprint = planner.Hash([]any{out.SourceID, c, q.BoardID, q.RunID, out.AgencyID, out.ClientID, out.Campaign.AgencyID, out.Campaign.ClientID, flightSnapshot.Int64, q.From, q.To, q.Party, q.Scope, q.RelationshipState, out.Family, out.Board, all, stamps, out.Quote, out.Counts})
	if q.Fingerprint != "" && q.Fingerprint != out.Fingerprint {
		return out, services.ErrConflict
	}
	sort.Slice(all, func(i, j int) bool {
		a, b := all[i], all[j]
		if q.Sort == "client_rate" || q.Sort == "vendor_rate" {
			x, y := a.ClientRate, b.ClientRate
			if q.Sort == "vendor_rate" {
				x, y = a.VendorRate, b.VendorRate
			}
			if x == nil && y != nil {
				return false
			}
			if x != nil && y == nil {
				return true
			}
			if x != nil && y != nil {
				cmp := media.Zero(*x).Cmp(media.Zero(*y))
				if cmp != 0 {
					return cmp > 0
				}
			}
		}
		if a.Start == nil && b.Start != nil {
			return false
		}
		if a.Start != nil && b.Start == nil {
			return true
		}
		if a.Start != nil && b.Start != nil && *a.Start != *b.Start {
			return *a.Start > *b.Start
		}
		if a.CampaignID != b.CampaignID {
			return a.CampaignID > b.CampaignID
		}
		return a.ID > b.ID
	})
	for _, v := range all {
		if q.State == "qualified" && !v.Qualified || q.State == "context" && v.Qualified {
			continue
		}
		if q.Search != "" && !strings.Contains(strings.ToLower(fmt.Sprint(v.CampaignID)+" "+v.Campaign+" "+v.Agency+" "+v.Client), strings.ToLower(q.Search)) {
			continue
		}
		if out.Total >= (q.Page-1)*25 && len(out.Items) < 25 {
			out.Items = append(out.Items, v)
		}
		out.Total++
	}
	if !out.FlightsImported {
		out.Warnings = append(out.Warnings, "The full flight history is not imported. Purchase counts still use selected won Media; assignment evidence is unknown.")
	}
	out.Warnings = append(out.Warnings, "Assignment counts identify recorded active board-assignment rows; they do not prove valid flight setup, invoicing or delivery. Purchases count distinct other active won campaigns with selected Media. These are recorded selections, not invoice, payment or delivery proof. Benchmarks use positive recorded per-entry media rates; spots, periods and ancillary costs vary. Retained context does not establish a purchase or current availability.")
	return out, nil
}

func (r *PurchaseHistory) Page(ctx context.Context, a models.StaffProfile, c int64, page int, search, state string, board int64) (purchases.Workspace, error) {
	out := purchases.Workspace{Subjects: []purchases.Subject{}, Page: page, Search: search, State: state, BoardID: board}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	tx, e := beginTrackedTx(ctx, r.db, &sql.TxOptions{Isolation: sql.LevelRepeatableRead}, a, "purchases.Page")
	if e != nil {
		return out, e
	}
	defer tx.Rollback()
	out.Campaign, e = mediaAccess(ctx, tx, a, c, false)
	if e != nil {
		return out, e
	}
	var snapshot int64
	if e = tx.QueryRowContext(ctx, `SELECT snapshot_id FROM legacy.current_snapshot`).Scan(&snapshot); e != nil {
		return out, e
	}
	const pool = `WITH subjects AS MATERIALIZED(SELECT m.unit_id,count(*) entries,bool_or(m.row_status=1 AND m.status=1) active,min(m.line_number) line FROM readmodel.effective_campaign_media m WHERE m.snapshot_id=$1 AND m.campaign_id=$2 AND m.unit_id>0 AND($3='all' OR m.row_status=1 AND m.status=1) GROUP BY m.unit_id),matched AS MATERIALIZED(SELECT s.*,coalesce(u.unit_number,s.unit_id::text) number,coalesce(u.name,'') name,coalesce(u.market,'') market,coalesce(v.name,'') vendor FROM subjects s LEFT JOIN readmodel.inventory u ON u.snapshot_id=$1 AND u.id=s.unit_id LEFT JOIN crm.companies v ON v.id=u.company_id WHERE concat_ws(' ',s.unit_id,u.unit_number,u.name,u.market,v.name) ILIKE $4)`
	if e = tx.QueryRowContext(ctx, pool+` SELECT count(*) FROM matched`, snapshot, c, state, literalSearch(search)).Scan(&out.Total); e != nil {
		return out, e
	}
	rows, e := tx.QueryContext(ctx, pool+` SELECT unit_id,entries,active,number,name,market,vendor FROM matched ORDER BY line NULLS LAST,unit_id LIMIT 40 OFFSET $5`, snapshot, c, state, literalSearch(search), (page-1)*40)
	if e != nil {
		return out, e
	}
	ids := []int64{}
	for rows.Next() {
		v := purchases.Subject{}
		if e = rows.Scan(&v.Board.ID, &v.Entries, &v.Active, &v.Board.Number, &v.Board.Name, &v.Board.Market, &v.Board.Vendor); e != nil {
			break
		}
		ids = append(ids, v.Board.ID)
		out.Subjects = append(out.Subjects, v)
	}
	if e == nil {
		e = rows.Err()
	}
	rows.Close()
	if e != nil {
		return out, e
	}
	counts, e := purchaseCampaignCounts(ctx, tx, snapshot, c, out.Campaign.AgencyID, out.Campaign.ClientID, ids)
	if e != nil {
		return out, e
	}
	for i := range out.Subjects {
		out.Subjects[i].Counts = counts[out.Subjects[i].Board.ID]
	}
	return out, nil
}
