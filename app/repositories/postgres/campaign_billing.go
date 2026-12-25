package postgres

import (
	"context"
	"database/sql"
	"gohst/app/billing"
	"gohst/app/models"
	"gohst/app/services"
	"strconv"
	"time"
)

type CampaignBilling struct{ db *sql.DB }

func NewCampaignBilling(db *sql.DB) *CampaignBilling { return &CampaignBilling{db} }
func (r *CampaignBilling) Input(ctx context.Context, a models.StaffProfile, campaign, flight int64) (models.BillingInput, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	out := models.BillingInput{}
	tx, e := beginTrackedTx(ctx, r.db, &sql.TxOptions{Isolation: sql.LevelRepeatableRead}, a, "campaign.billing.input")
	if e != nil {
		return out, e
	}
	defer tx.Rollback()
	result, err := campaignBillingInputTx(ctx, tx, a, campaign, flight)
	if err != nil {
		return out, err
	}
	return result, tx.Commit()
}

// Shared transaction keeps preparation, input edits and export fingerprints coherent.
func campaignBillingInputTx(ctx context.Context, tx *sql.Tx, a models.StaffProfile, campaign, flight int64) (models.BillingInput, error) {
	out := models.BillingInput{}
	var e error
	if e = libraryAccess(ctx, tx, a); e != nil {
		return out, e
	}
	out.Campaign, e = flightCampaign(ctx, tx, campaign, false)
	if e != nil {
		return out, e
	}
	in := &out.Source
	in.CampaignID = campaign
	in.Stage = out.Campaign.StageID
	in.JobStage = out.Campaign.JobStageID
	var base, fs, cs sql.NullInt64
	if e = tx.QueryRowContext(ctx, `SELECT s.snapshot_id,(SELECT snapshot_id FROM flights.import),(SELECT snapshot_id FROM contracts.import),coalesce((r.data->>'billingTypeId')::int,0),coalesce((r.data->>'billingTime')::int,0),(SELECT x.imported_at FROM flights.snapshots x JOIN flights.import i ON i.snapshot_id=x.id),(SELECT x.imported_at FROM contracts.snapshots x JOIN contracts.import i ON i.snapshot_id=x.id) FROM legacy.current_snapshot s JOIN campaign.effective r ON r.snapshot_id=s.snapshot_id AND r.source_table='proposal' AND r.source_id=$1`, campaign).Scan(&base, &fs, &cs, &in.BillingType, &in.BillingTime, &out.FlightImportedAt, &out.ContractImportedAt); e != nil {
		return out, e
	}
	in.Snapshots = []int64{base.Int64, fs.Int64, cs.Int64}
	if e = tx.QueryRowContext(ctx, `SELECT count(*) FROM flights.records WHERE campaign_id=$1 AND is_deleted AND kind IN('flight','assignment')`, campaign).Scan(&in.Deleted); e != nil {
		return out, e
	}
	rows, e := tx.QueryContext(ctx, `SELECT `+flightColumns+` FROM flights.records WHERE campaign_id=$1 AND kind='flight' AND NOT is_deleted ORDER BY id LIMIT 20001`, campaign)
	if e != nil {
		return out, e
	}
	flightExists := flight == 0
	for rows.Next() {
		f, err := flightRecord(rows)
		if err != nil {
			e = err
			break
		}
		out.FlightOptions = append(out.FlightOptions, models.FlightOption{Value: strconv.FormatInt(f.ID, 10), Label: f.Name()})
		if flight == 0 || flight == f.ID {
			in.Flights = append(in.Flights, billing.Flight{ID: f.ID, Revision: f.Revision, Start: f.Value("startDate"), End: f.Value("endDate"), Periods: f.Value("periods"), Billable: f.Value("isBillable") == "1"})
			flightExists = true
		}
	}
	if e == nil {
		e = rows.Err()
	}
	rows.Close()
	if e != nil {
		return out, e
	}
	if len(out.FlightOptions) > 20000 {
		return out, services.ErrInvalidFilter
	}
	if !flightExists {
		return out, sql.ErrNoRows
	}
	// All selected occurrences are fetched once. Eligibility is existence, never a
	// multiplicative join onto the financial placement rows.
	selected := map[int64][]int64{}
	rows, e = tx.QueryContext(ctx, `SELECT m.unit_id,m.id FROM readmodel.effective_campaign_media m JOIN legacy.current_snapshot s ON s.snapshot_id=m.snapshot_id WHERE m.snapshot_id=$2 AND m.campaign_id=$1 AND m.status=1 AND m.row_status=1 AND m.unit_id>0 ORDER BY m.id`, campaign, base.Int64)
	if e != nil {
		return out, e
	}
	for rows.Next() {
		var board, id int64
		if e = rows.Scan(&board, &id); e != nil {
			break
		}
		selected[board] = append(selected[board], id)
	}
	if e == nil {
		e = rows.Err()
	}
	rows.Close()
	if e != nil {
		return out, e
	}
	boardNames := map[int64]billing.Line{}
	rows, e = tx.QueryContext(ctx, `SELECT b.source_id,coalesce(b.data->>'unitNumber',''),coalesce(nullif(b.data->>'companyId','')::bigint,0),coalesce(c.name,''),coalesce(nullif(b.data->>'marketId','')::bigint,0),coalesce(nullif(m.short_name,''),m.name,''),coalesce(t.data->>'isDigital',b.data->>'isDigital','') FROM inventory.effective b JOIN legacy.current_snapshot s ON s.snapshot_id=b.snapshot_id LEFT JOIN legacy.records t ON t.snapshot_id=b.snapshot_id AND t.source_table='lu_advertisingtype' AND t.source_id=nullif(b.data->>'typeId','')::bigint LEFT JOIN crm.companies c ON c.id=nullif(b.data->>'companyId','')::bigint LEFT JOIN readmodel.markets m ON m.snapshot_id=b.snapshot_id AND m.id=nullif(b.data->>'marketId','')::bigint WHERE b.source_table='billboard' AND b.source_id IN(SELECT coalesce(nullif(data->>'billboardId','')::bigint,0) FROM flights.records WHERE campaign_id=$1 AND kind='assignment' AND NOT is_deleted)`, campaign)
	if e != nil {
		return out, e
	}
	for rows.Next() {
		var l billing.Line
		if e = rows.Scan(&l.BoardID, &l.Unit, &l.VendorID, &l.Vendor, &l.MarketID, &l.Market, &l.Digital); e != nil {
			break
		}
		boardNames[l.BoardID] = l
	}
	if e == nil {
		e = rows.Err()
	}
	rows.Close()
	if e != nil {
		return out, e
	}
	rows, e = tx.QueryContext(ctx, `SELECT `+flightColumns+` FROM flights.records WHERE campaign_id=$1 AND kind='assignment' AND NOT is_deleted AND ($2::bigint=0 OR flight_id=$2) ORDER BY id LIMIT 20001`, campaign, flight)
	if e != nil {
		return out, e
	}
	for rows.Next() {
		f, err := flightRecord(rows)
		if err != nil {
			e = err
			break
		}
		l := boardNames[f.Int("billboardId")]
		l.Kind = "assignment"
		l.ID = f.ID
		l.Revision = f.Revision
		l.FlightID = f.FlightID
		l.BoardID = f.Int("billboardId")
		l.Selected = len(selected[l.BoardID]) > 0
		l.MediaIDs = selected[l.BoardID]
		l.VendorRate = f.Value("vendorPeriodCost")
		l.VendorSpots = f.Value("vendorSpots")
		l.VendorInstall = f.Value("vendorInstallCost")
		l.VendorProduction = f.Value("vendorProductionCost")
		l.Rate = f.Value("periodCost")
		l.Spots = f.Value("clientSpots")
		l.Install = f.Value("installCost")
		l.Production = f.Value("productionCost")
		l.PeriodType = f.Value("periodTypeId")
		l.Quantity = f.Value("quantity")
		in.Lines = append(in.Lines, l)
	}
	if e == nil {
		e = rows.Err()
	}
	rows.Close()
	if e != nil {
		return out, e
	}
	if len(in.Lines) > 20000 {
		return out, services.ErrInvalidFilter
	}
	if flight == 0 {
		rows, e = tx.QueryContext(ctx, `SELECT r.id,r.revision,r.data,r.party_id,coalesce(c.name,''),coalesce(nullif(m.short_name,''),m.name,'') FROM contracts.records r LEFT JOIN crm.companies c ON c.id=r.party_id LEFT JOIN legacy.current_snapshot s ON true LEFT JOIN readmodel.markets m ON m.snapshot_id=s.snapshot_id AND m.id=nullif(r.data->>'marketId','')::bigint WHERE r.campaign_id=$1 AND r.kind='line' AND NOT r.is_deleted ORDER BY r.id LIMIT 5001`, campaign)
		if e != nil {
			return out, e
		}
		count := 0
		for rows.Next() {
			var l billing.Line
			var raw []byte
			if e = rows.Scan(&l.ID, &l.Revision, &raw, &l.VendorID, &l.Vendor, &l.Market); e != nil {
				break
			}
			v := contractValues(raw)
			l.Kind = "line"
			l.VendorRate = v["periodCost"]
			l.VendorSpots = "1"
			l.VendorInstall = "0"
			l.VendorProduction = "0"
			l.Rate = v["clientPeriodCost"]
			l.Spots = "1"
			l.Install = "0"
			l.Production = "0"
			l.Start = v["startDate"]
			l.End = v["endDate"]
			l.Periods = v["periods"]
			l.Unit = v["unitNumber"]
			l.Description = v["description"]
			l.Quantity = v["quantity"]
			l.MarketID, _ = strconv.ParseInt(v["marketId"], 10, 64)
			in.Lines = append(in.Lines, l)
			count++
		}
		if e == nil {
			e = rows.Err()
		}
		rows.Close()
		if e != nil {
			return out, e
		}
		if count > 5000 {
			return out, services.ErrInvalidFilter
		}
	}
	return out, nil
}
