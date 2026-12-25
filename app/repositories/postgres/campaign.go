package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"gohst/app/models"
	"strings"
	"time"
)

type Campaigns struct{ db *sql.DB }

func NewCampaigns(db *sql.DB) *Campaigns { return &Campaigns{db: db} }

const campaignColumns = `p.id,p.name,p.title,coalesce(p.agency_id,0),coalesce(agency.name,''),coalesce(p.client_id,0),coalesce(client.name,''),coalesce(p.product_id,0),coalesce(product.name,''),coalesce(p.owner_id,0),coalesce(owner.name,''),coalesce(p.csr_id,0),coalesce(csr.name,''),coalesce(p.contact_id,0),coalesce(p.team_id,0),coalesce(p.plant_id,0),coalesce(p.stage_id,0),coalesce(stage.label,'Status '||p.stage_id::text,''),coalesce(p.job_stage_id,0),coalesce(job.label,''),coalesce(p.row_status,0),coalesce(p.version,0),p.start_raw,p.end_raw,p.start_date::text,p.end_date::text,coalesce((SELECT to_char(d.vendor_due,'YYYY-MM-DD HH24:MI:SS') FROM rfp.campaign_settings d WHERE d.campaign_id=p.id),p.due_raw),coalesce((SELECT to_char(d.client_due,'YYYY-MM-DD HH24:MI:SS') FROM rfp.campaign_settings d WHERE d.campaign_id=p.id),p.client_due_raw),p.created_raw,p.budget,coalesce(p.agency_approval,0),coalesce(p.hide_from_vendors,0)`
const campaignFrom = `readmodel.effective_campaigns p
 LEFT JOIN directory_companies agency ON agency.id=p.agency_id
 LEFT JOIN directory_companies client ON client.id=p.client_id
 LEFT JOIN readmodel.effective_campaign_products product ON product.snapshot_id=p.snapshot_id AND product.id=p.product_id
 LEFT JOIN readmodel.campaign_people owner ON owner.snapshot_id=p.snapshot_id AND owner.id=p.owner_id
 LEFT JOIN readmodel.campaign_people csr ON csr.snapshot_id=p.snapshot_id AND csr.id=p.csr_id
 LEFT JOIN readmodel.campaign_stages stage ON stage.snapshot_id=p.snapshot_id AND stage.kind='campaign' AND stage.id=p.stage_id
 LEFT JOIN readmodel.campaign_stages job ON job.snapshot_id=p.snapshot_id AND job.kind='job' AND job.id=p.job_stage_id`

func scanCampaign(row scanner) (models.Campaign, error) {
	var c models.Campaign
	err := row.Scan(&c.ID, &c.Name, &c.Title, &c.AgencyID, &c.AgencyName, &c.ClientID, &c.ClientName, &c.ProductID, &c.ProductName, &c.OwnerID, &c.OwnerName, &c.CSRID, &c.CSRName, &c.ContactID, &c.TeamID, &c.PlantID, &c.StageID, &c.StageName, &c.JobStageID, &c.JobStageName, &c.RowStatus, &c.Version, &c.StartRaw, &c.EndRaw, &c.StartDate, &c.EndDate, &c.DueRaw, &c.ClientDueRaw, &c.CreatedRaw, &c.Budget, &c.AgencyApproval, &c.HideFromVendors)
	return c, err
}
func campaignSnapshot(ctx context.Context, tx *sql.Tx) (int64, *time.Time, error) {
	var id int64
	var captured *time.Time
	err := tx.QueryRowContext(ctx, `SELECT s.id,s.captured_at FROM legacy.snapshots s JOIN legacy.current_snapshot c ON c.snapshot_id=s.id`).Scan(&id, &captured)
	if err == sql.ErrNoRows {
		return 0, nil, nil
	}
	return id, captured, err
}
func (r *Campaigns) List(ctx context.Context, f models.CampaignFilter) (models.CampaignIndex, error) {
	result := models.CampaignIndex{Items: []models.Campaign{}, Stages: []models.CampaignStage{}, Filter: f}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	tx, err := beginTrackedTx(ctx, r.db, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead}, nil, "campaign.go.List")
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	snapshot, _, err := campaignSnapshot(ctx, tx)
	if err != nil {
		return result, err
	}
	args := []any{snapshot}
	terms := []string{"p.snapshot_id=$1"}
	add := func(expression string, value any) {
		args = append(args, value)
		terms = append(terms, fmt.Sprintf(expression, len(args)))
	}
	if f.RecordState == "current" {
		terms = append(terms, "p.row_status=1")
	} else if f.RecordState == "deleted" {
		terms = append(terms, "p.row_status<>1")
	}
	if f.StageID > 0 {
		add("p.stage_id=$%d", f.StageID)
	}
	if f.CompanyID > 0 {
		args = append(args, f.CompanyID)
		terms = append(terms, fmt.Sprintf("(p.agency_id=$%d OR p.client_id=$%d)", len(args), len(args)))
	}
	if f.Query != "" {
		add("concat_ws(' ',p.id::text,p.name,p.title,agency.name,client.name,product.name) ILIKE $%d", literalSearch(f.Query))
	}
	where := strings.Join(terms, " AND ")
	if err = tx.QueryRowContext(ctx, "SELECT count(*) FROM "+campaignFrom+" WHERE "+where, args...).Scan(&result.Total); err != nil {
		return result, err
	}
	args = append(args, f.PageSize, (f.Page-1)*f.PageSize)
	rows, err := tx.QueryContext(ctx, "SELECT "+campaignColumns+" FROM "+campaignFrom+" WHERE "+where+" ORDER BY p.id DESC"+fmt.Sprintf(" LIMIT $%d OFFSET $%d", len(args)-1, len(args)), args...)
	if err != nil {
		return result, err
	}
	for rows.Next() {
		item, e := scanCampaign(rows)
		if e != nil {
			rows.Close()
			return result, e
		}
		result.Items = append(result.Items, item)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return result, err
	}
	stages, err := tx.QueryContext(ctx, "SELECT id,label FROM readmodel.campaign_stages WHERE snapshot_id=$1 AND kind='campaign' ORDER BY id", snapshot)
	if err != nil {
		return result, err
	}
	for stages.Next() {
		var stage models.CampaignStage
		if err = stages.Scan(&stage.ID, &stage.Label); err != nil {
			stages.Close()
			return result, err
		}
		result.Stages = append(result.Stages, stage)
	}
	err = stages.Err()
	stages.Close()
	if err != nil {
		return result, err
	}
	if err = tx.Commit(); err != nil {
		return result, err
	}
	return result, nil
}
func (r *Campaigns) Workspace(ctx context.Context, id int64, q models.CampaignSectionQuery) (models.CampaignWorkspace, error) {
	result := models.CampaignWorkspace{Query: q, Brief: map[string]string{}}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	tx, err := beginTrackedTx(ctx, r.db, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead}, nil, "campaign.go.Workspace")
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	snapshot, captured, err := campaignSnapshot(ctx, tx)
	if err != nil {
		return result, err
	}
	result.CapturedAt = captured
	result.Campaign, err = scanCampaign(tx.QueryRowContext(ctx, "SELECT "+campaignColumns+" FROM "+campaignFrom+" WHERE p.snapshot_id=$1 AND p.id=$2", snapshot, id))
	if err != nil {
		return result, err
	}
	var brief []byte
	if err = tx.QueryRowContext(ctx, "SELECT b.content,b.revision,b.updated_at FROM campaign.briefs b JOIN readmodel.effective_campaigns p ON p.id=b.campaign_id WHERE p.snapshot_id=$1 AND p.id=$2", snapshot, id).Scan(&brief, &result.BriefRevision, &result.BriefUpdatedAt); err != nil {
		return result, err
	}
	// Null source text is empty text; never project source credential/private keys.
	var text map[string]*string
	if err = json.Unmarshal(brief, &text); err != nil {
		return result, err
	}
	for key, value := range text {
		if value != nil {
			result.Brief[key] = *value
		}
	}
	if err = tx.QueryRowContext(ctx, `SELECT
 (SELECT count(*) FROM readmodel.effective_campaign_media WHERE snapshot_id=$1 AND campaign_id=$2 AND status=1 AND row_status=1),
 (SELECT count(*) FROM readmodel.effective_campaign_media WHERE snapshot_id=$1 AND campaign_id=$2 AND status=2 AND row_status=1),
 (SELECT count(*) FROM readmodel.effective_campaign_media WHERE snapshot_id=$1 AND campaign_id=$2 AND row_status<>1),
 (SELECT count(*) FROM readmodel.effective_campaign_flights WHERE snapshot_id=$1 AND campaign_id=$2 AND row_status=1),
 (SELECT count(*) FROM readmodel.effective_campaign_blacklist WHERE snapshot_id=$1 AND campaign_id=$2)`, snapshot, id).Scan(&result.Counts.Selected, &result.Counts.Removed, &result.Counts.Deleted, &result.Counts.Flights, &result.Counts.Exclusions); err != nil {
		return result, err
	}
	if err = tx.QueryRowContext(ctx, `SELECT count(DISTINCT b.source_id) FROM readmodel.effective_campaign_media m JOIN inventory.effective b ON b.snapshot_id=m.snapshot_id AND b.source_id=m.unit_id WHERE m.snapshot_id=$1 AND m.campaign_id=$2 AND m.status=1 AND m.row_status=1 AND b.data->>'rowStatus'='1' AND coalesce((b.data->>'imageId')::bigint,0)=0`, snapshot, id).Scan(&result.Counts.MissingImages); err != nil {
		return result, err
	}
	result.Context, err = campaignContext(ctx, tx, snapshot, id)
	if err != nil {
		return result, err
	}
	if err = campaignMarketContext(ctx, tx, snapshot, id, &result); err != nil {
		return result, err
	}
	switch q.Section {
	case "flights":
		section, err := campaignFlights(ctx, tx, snapshot, id, q)
		if err != nil {
			return result, err
		}
		result.Flights = &section
	case "media":
		section, err := campaignMedia(ctx, tx, snapshot, id, q)
		if err != nil {
			return result, err
		}
		result.Media = &section
	case "exclusions":
		section, err := campaignExclusions(ctx, tx, snapshot, id, q)
		if err != nil {
			return result, err
		}
		result.Exclusions = &section
	}
	if err = tx.Commit(); err != nil {
		return result, err
	}
	return result, nil
}
func campaignSection[T any](ctx context.Context, tx *sql.Tx, snapshot, id int64, q models.CampaignSectionQuery, from, columns, conditions, order string, search []string, scan func(scanner) (T, error)) (models.CampaignSection[T], error) {
	result := models.CampaignSection[T]{Items: []T{}}
	args := []any{snapshot, id}
	where := "d.snapshot_id=$1 AND d.campaign_id=$2" + conditions
	if q.MarketID != nil {
		args = append(args, *q.MarketID)
		where += fmt.Sprintf(" AND coalesce(unit_market.market_id,0)=$%d", len(args))
	}
	if q.Query != "" && len(search) > 0 {
		args = append(args, literalSearch(q.Query))
		where += fmt.Sprintf(" AND concat_ws(' ',%s) ILIKE $%d", strings.Join(search, ","), len(args))
	}
	if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM "+from+" WHERE "+where, args...).Scan(&result.Total); err != nil {
		return result, err
	}
	args = append(args, q.PageSize, (q.Page-1)*q.PageSize)
	rows, err := tx.QueryContext(ctx, "SELECT "+columns+" FROM "+from+" WHERE "+where+" ORDER BY "+order+fmt.Sprintf(" LIMIT $%d OFFSET $%d", len(args)-1, len(args)), args...)
	if err != nil {
		return result, err
	}
	defer rows.Close()
	for rows.Next() {
		item, err := scan(rows)
		if err != nil {
			return result, err
		}
		result.Items = append(result.Items, item)
	}
	return result, rows.Err()
}
func campaignFlights(ctx context.Context, tx *sql.Tx, snapshot, id int64, q models.CampaignSectionQuery) (models.CampaignSection[models.CampaignFlight], error) {
	where := ""
	if q.State == "current" {
		where = " AND d.row_status=1"
	} else if q.State == "deleted" {
		where = " AND d.row_status<>1"
	}
	return campaignSection(ctx, tx, snapshot, id, q, "readmodel.effective_campaign_flights d", "d.id,d.campaign_id,d.start_raw,d.end_raw,d.start_date::text,d.end_date::text,d.periods::text,coalesce(d.is_billable,0),coalesce(d.row_status,0)", where, "d.start_date NULLS LAST,d.id", []string{"d.id::text", "d.start_raw", "d.end_raw"}, func(row scanner) (models.CampaignFlight, error) {
		var f models.CampaignFlight
		err := row.Scan(&f.ID, &f.CampaignID, &f.StartRaw, &f.EndRaw, &f.StartDate, &f.EndDate, &f.Periods, &f.IsBillable, &f.RowStatus)
		return f, err
	})
}

const campaignUnitJoins = ` LEFT JOIN readmodel.inventory_markets unit_market ON unit_market.snapshot_id=d.snapshot_id AND unit_market.unit_id=d.unit_id LEFT JOIN readmodel.inventory unit ON unit.snapshot_id=d.snapshot_id AND unit.id=d.unit_id LEFT JOIN directory_companies vendor ON vendor.id=unit.company_id`

func campaignMedia(ctx context.Context, tx *sql.Tx, snapshot, id int64, q models.CampaignSectionQuery) (models.CampaignSection[models.CampaignMedia], error) {
	where := ""
	switch q.State {
	case "selected":
		where = " AND d.status=1 AND d.row_status=1"
	case "removed":
		where = " AND d.status=2 AND d.row_status=1"
	case "deleted":
		where = " AND d.row_status<>1"
	}
	columns := `d.id,d.campaign_id,coalesce(d.unit_id,0),unit.id IS NOT NULL,coalesce(unit.unit_number,''),coalesce(unit.name,''),coalesce(unit.company_id,0),coalesce(vendor.name,''),coalesce(unit.media_type,''),coalesce(unit.city,''),coalesce(unit.state,''),coalesce(unit.market,''),coalesce(d.spots,0),coalesce(d.status,0),coalesce(d.row_status,0),coalesce(d.line_number,0),coalesce(d.insertion_order_id,0),d.vendor_quote::text,d.client_rate::text,d.agency_commission::text,d.agency_pay::text,d.doa_profit::text,d.install::text,d.production::text,d.client_install_cost::text,d.client_production_cost::text`
	return campaignSection(ctx, tx, snapshot, id, q, "readmodel.effective_campaign_media d"+campaignUnitJoins, columns, where, "d.line_number,d.id", []string{"d.id::text", "d.unit_id::text", "unit.unit_number", "unit.name", "unit.city", "unit.market", "vendor.name"}, func(row scanner) (models.CampaignMedia, error) {
		var m models.CampaignMedia
		err := row.Scan(&m.ID, &m.CampaignID, &m.UnitID, &m.UnitFound, &m.UnitNumber, &m.UnitName, &m.CompanyID, &m.CompanyName, &m.MediaType, &m.City, &m.State, &m.Market, &m.Spots, &m.Status, &m.RowStatus, &m.LineNumber, &m.InsertionOrderID, &m.VendorQuote, &m.ClientRate, &m.AgencyCommission, &m.AgencyPay, &m.DOAProfit, &m.Install, &m.Production, &m.ClientInstallCost, &m.ClientProductionCost)
		return m, err
	})
}
func campaignExclusions(ctx context.Context, tx *sql.Tx, snapshot, id int64, q models.CampaignSectionQuery) (models.CampaignSection[models.CampaignExclusion], error) {
	return campaignSection(ctx, tx, snapshot, id, q, "readmodel.effective_campaign_blacklist d"+campaignUnitJoins, "d.id,coalesce(d.unit_id,0),unit.id IS NOT NULL,coalesce(unit.unit_number,''),coalesce(unit.name,''),coalesce(vendor.name,'')", "", "d.id", []string{"d.unit_id::text", "unit.unit_number", "unit.name", "vendor.name"}, func(row scanner) (models.CampaignExclusion, error) {
		var e models.CampaignExclusion
		err := row.Scan(&e.ID, &e.UnitID, &e.UnitFound, &e.UnitNumber, &e.UnitName, &e.CompanyName)
		return e, err
	})
}
