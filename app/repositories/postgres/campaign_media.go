package postgres

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"gohst/app/media"
	"gohst/app/models"
	"gohst/app/services"
	"strconv"
	"strings"
	"time"
)

type CampaignMedia struct{ db *sql.DB }

func NewCampaignMedia(db *sql.DB) *CampaignMedia { return &CampaignMedia{db} }
func mediaProblem(v string) error {
	return &services.ValidationError{Fields: map[string]string{"_form": v}}
}
func mediaHash(v any) string {
	raw, _ := json.Marshal(v)
	h := sha256.Sum256(raw)
	return hex.EncodeToString(h[:])
}
func mediaValues(raw []byte) map[string]string { return contractValues(raw) }
func mediaAccess(ctx context.Context, tx *sql.Tx, a models.StaffProfile, id int64, write bool) (models.Campaign, error) {
	p, _, e := documentAccess(ctx, tx, a, id, 0, write)
	return p, e
}
func mediaSettings(ctx context.Context, tx *sql.Tx, p models.Campaign) (models.MediaSettings, error) {
	s := models.MediaSettings{PhotoFee: "118", MinimumDiscount: "0"}
	var raw, agency []byte
	e := tx.QueryRowContext(ctx, `SELECT r.data,coalesce(c.data,'{}') FROM campaign.effective r JOIN legacy.current_snapshot cs ON cs.snapshot_id=r.snapshot_id LEFT JOIN legacy.records c ON c.snapshot_id=r.snapshot_id AND c.source_table='company' AND c.source_id=$2 WHERE r.source_table='proposal' AND r.source_id=$1`, p.ID, p.AgencyID).Scan(&raw, &agency)
	if e != nil {
		return s, e
	}
	v, c := mediaValues(raw), mediaValues(agency)
	if media.ValidMoney(v["photoFee"]) {
		s.PhotoFee = v["photoFee"]
	}
	if media.ValidMoney(c["minimumDiscount"]) {
		s.MinimumDiscount = c["minimumDiscount"]
	}
	s.Fingerprint = mediaHash([]string{s.PhotoFee, s.MinimumDiscount})
	return s, nil
}

const mediaJoins = ` FROM readmodel.effective_campaign_media m JOIN legacy.current_snapshot cs ON cs.snapshot_id=m.snapshot_id
 LEFT JOIN campaign_media.entries n ON n.id=m.id LEFT JOIN legacy.records original ON original.snapshot_id=m.snapshot_id AND original.source_table='proposal_billboard' AND original.source_id=m.id
 LEFT JOIN readmodel.inventory unit ON unit.snapshot_id=m.snapshot_id AND unit.id=m.unit_id
 LEFT JOIN inventory.effective raw_board ON raw_board.snapshot_id=m.snapshot_id AND raw_board.source_table='billboard' AND raw_board.source_id=m.unit_id
 LEFT JOIN crm.companies vendor ON vendor.id=unit.company_id
 LEFT JOIN readmodel.inventory_markets im ON im.snapshot_id=m.snapshot_id AND im.unit_id=m.unit_id
 LEFT JOIN campaign.briefs brief ON brief.campaign_id=m.campaign_id LEFT JOIN readmodel.effective_campaign_context cx ON cx.snapshot_id=m.snapshot_id AND cx.campaign_id=m.campaign_id `
const mediaCols = `m.id,m.campaign_id,coalesce(m.unit_id,0),coalesce(n.revision,0),coalesce(n.data,original.data,'{}'),CASE WHEN n.id IS NULL THEN original.data ELSE n.source_data END,m.snapshot_id,(n.id IS NOT NULL AND n.source_data IS NULL),coalesce(unit.unit_number,''),coalesce(unit.name,''),coalesce(unit.company_id,0),coalesce(vendor.name,''),coalesce(im.market_id,0),coalesce(unit.market,''),coalesce(unit.media_type,''),coalesce(unit.city,''),coalesce(unit.state,''),coalesce(unit.postal_code,''),unit.id IS NOT NULL,coalesce(unit.row_status=1 AND unit.status=1,false),unit.latitude,unit.longitude,coalesce(raw_board.data,'{}'),coalesce((SELECT t.data->>'isDigital' FROM legacy.records t WHERE t.snapshot_id=m.snapshot_id AND t.source_table='lu_advertisingtype' AND t.source_id=(raw_board.data->>'typeId')::bigint),'0')='1',coalesce((SELECT c.data->>'photoFee' FROM legacy.records c WHERE c.snapshot_id=m.snapshot_id AND c.source_table='company' AND c.source_id=unit.company_id),'0')='1',
 (SELECT count(*) FROM flights.records f WHERE f.kind='assignment' AND f.campaign_id=m.campaign_id AND NOT f.is_deleted AND (f.data->>'billboardId')::bigint=m.unit_id)`

func scanMedia(row scanner) (models.MediaEntry, error) {
	var e models.MediaEntry
	var raw, source []byte
	err := row.Scan(&e.ID, &e.CampaignID, &e.UnitID, &e.Revision, &e.Data, &source, &e.SourceSnapshot, &e.Native, &e.Board.Number, &e.Board.Name, &e.Board.VendorID, &e.Board.Vendor, &e.Board.MarketID, &e.Board.Market, &e.Board.Format, &e.Board.City, &e.Board.State, &e.Board.ZIP, &e.Board.Found, &e.Board.Active, &e.Board.Latitude, &e.Board.Longitude, &raw, &e.Board.Digital, &e.Board.PhotoFee, &e.FlightAssignments)
	if err != nil {
		return e, err
	}
	e.SourceData = source
	e.Values = mediaValues(e.Data)
	b := mediaValues(raw)
	e.Board.ID = e.UnitID
	e.Board.County = b["county"]
	e.Board.ImageID, _ = strconv.ParseInt(b["imageId"], 10, 64)
	e.Board.Height = b["height"]
	e.Board.Width = b["width"]
	e.Board.AdHeight = b["adHeight"]
	e.Board.AdWidth = b["adWidth"]

	e.Warnings = []string{}
	if e.Values["copySourceCampaignId"] != "" {
		e.Warnings = append(e.Warnings, "Copied planning prices; obtain fresh vendor availability/quote evidence before commitment.")
	}
	if !e.Board.Found {
		e.Warnings = append(e.Warnings, "The original inventory reference is unavailable; this association is retained.")
	} else if !e.Board.Active {
		e.Warnings = append(e.Warnings, "This inventory is inactive or soft deleted.")
	}
	if e.Board.ImageID <= 0 {
		e.Warnings = append(e.Warnings, "A board photo is not recorded.")
	}
	if e.Board.Digital && (media.Zero(e.Board.AdWidth).Sign() <= 0 || media.Zero(e.Board.AdHeight).Sign() <= 0) {
		e.Warnings = append(e.Warnings, "Digital artwork pixel specifications are missing.")
	}
	media.Describe(&e)
	return e, nil
}
func readMedia(ctx context.Context, tx *sql.Tx, campaign, id int64) (models.MediaEntry, error) {
	return scanMedia(tx.QueryRowContext(ctx, `SELECT `+mediaCols+mediaJoins+` WHERE m.campaign_id=$1 AND m.id=$2`, campaign, id))
}
func mediaBase(ctx context.Context, tx *sql.Tx, a models.StaffProfile, id int64, q models.MediaQuery) (models.MediaWorkspace, error) {
	d := models.MediaWorkspace{Query: q, Entries: []models.MediaEntry{}, Candidates: []models.MediaCandidate{}, Options: map[string][]models.FlightOption{}, PurchaseHistory: []models.MediaPurchase{}, History: models.AuditHistory{Items: []models.AuditEvent{}, Page: 1, PageSize: 50}}
	var e error
	if _, e = tx.ExecContext(ctx, `SET LOCAL jit=off`); e != nil {
		return d, e
	}
	d.Campaign, e = mediaAccess(ctx, tx, a, id, false)
	if e != nil {
		return d, e
	}
	d.Settings, e = mediaSettings(ctx, tx, d.Campaign)
	if e != nil {
		return d, e
	}
	e = tx.QueryRowContext(ctx, `SELECT s.captured_at FROM legacy.snapshots s JOIN legacy.current_snapshot c ON c.snapshot_id=s.id`).Scan(&d.CapturedAt)
	if e != nil {
		return d, e
	}
	e = tx.QueryRowContext(ctx, `SELECT count(*) FILTER(WHERE status=1 AND row_status=1),count(*) FILTER(WHERE status=2 AND row_status=1),count(*) FILTER(WHERE row_status<>1) FROM readmodel.effective_campaign_media m JOIN legacy.current_snapshot cs ON cs.snapshot_id=m.snapshot_id WHERE m.campaign_id=$1`, id).Scan(&d.Selected, &d.Removed, &d.Deleted)
	if e != nil {
		return d, e
	}
	e = tx.QueryRowContext(ctx, `SELECT count(*) FROM readmodel.effective_campaign_blacklist m JOIN legacy.current_snapshot cs ON cs.snapshot_id=m.snapshot_id WHERE m.campaign_id=$1`, id).Scan(&d.Exclusions)
	if e != nil {
		return d, e
	}
	if q.Page == 0 {
		return d, nil
	}
	// Options are compact and use canonical company names.
	for key, query := range map[string]string{
		"vendors": `SELECT DISTINCT v.id::text,v.name FROM crm.companies v WHERE v.type_id=3 AND(v.id IN(SELECT unit.company_id FROM readmodel.effective_campaign_media m JOIN legacy.current_snapshot cs ON cs.snapshot_id=m.snapshot_id JOIN readmodel.inventory unit ON unit.snapshot_id=m.snapshot_id AND unit.id=m.unit_id WHERE m.campaign_id=$1) OR NOT v.is_deleted AND v.business_status=1) ORDER BY 2,1`,
		"markets": `SELECT DISTINCT mk.id::text,coalesce(nullif(mk.short_name,''),mk.name) FROM readmodel.markets mk JOIN legacy.current_snapshot cs ON cs.snapshot_id=mk.snapshot_id WHERE $1::bigint>0 ORDER BY 2,1`,
		"formats": `SELECT source_id::text,data->>'content' FROM legacy.records r JOIN legacy.current_snapshot cs ON cs.snapshot_id=r.snapshot_id WHERE source_table='lu_advertisingtype' AND $1::bigint>0 ORDER BY 2,1`} {
		rows, err := tx.QueryContext(ctx, query, id)
		if err != nil {
			return d, err
		}
		options := []models.FlightOption{}
		for rows.Next() {
			var o models.FlightOption
			if err = rows.Scan(&o.Value, &o.Label); err != nil {
				break
			}
			options = append(options, o)
		}
		if err == nil {
			err = rows.Err()
		}
		rows.Close()
		if err != nil {
			return d, err
		}
		d.Options[key] = options
	}
	return d, nil
}
func mediaFilter(q models.MediaQuery) (string, []any) {
	args := []any{}
	where := ""
	add := func(expr string, value any) {
		args = append(args, value)
		where += " AND " + fmt.Sprintf(expr, len(args)+1)
	}
	switch q.State {
	case "selected":
		where += " AND m.status=1 AND m.row_status=1"
	case "removed":
		where += " AND m.status=2 AND m.row_status=1"
	case "deleted":
		where += " AND m.row_status<>1"
	}
	if q.MarketID != nil {
		add("coalesce(im.market_id,0)=$%d", *q.MarketID)
	}
	if q.VendorID > 0 {
		add("unit.company_id=$%d", q.VendorID)
	}
	if q.FormatID > 0 {
		add("(raw_board.data->>'typeId')::bigint=$%d", q.FormatID)
	}
	if q.Query != "" {
		add("concat_ws(' ',m.id,m.unit_id,unit.unit_number,unit.name,vendor.name,unit.market,unit.city) ILIKE $%d", literalSearch(q.Query))
	}
	if q.Target == "outside_zip" {
		where += ` AND coalesce(unit.postal_code,'')<>'' AND NOT EXISTS(SELECT 1 FROM regexp_split_to_table(coalesce(brief.content->>'zipCodes',''),'[,[:space:]]+') z WHERE z=unit.postal_code)`
	}
	if q.Target == "outside_county" {
		where += ` AND coalesce(raw_board.data->>'county','')<>'' AND NOT(regexp_replace(lower(raw_board.data->>'county'),'[[:space:]]','','g')=ANY(string_to_array(regexp_replace(lower(coalesce(brief.content->>'counties','')),'[[:space:]]','','g'),',')))`
	}
	if q.Target == "outside_radius" {
		where += ` AND proximity.point(unit.latitude::text,unit.longitude::text) IS NOT NULL AND NOT EXISTS(SELECT 1 FROM locations.effective_links k JOIN locations.effective_lists l ON l.id=k.list_id AND NOT l.is_deleted JOIN readmodel.effective_campaigns owner ON owner.snapshot_id=m.snapshot_id AND owner.id=m.campaign_id WHERE k.campaign_id=m.campaign_id AND k.role='target' AND NOT k.is_deleted AND(l.scope='shared' OR l.scope='client' AND l.client_id=owner.client_id) AND EXISTS(SELECT 1 FROM locations.coverage_points target WHERE target.snapshot_id=coalesce((SELECT snapshot_id FROM rfp_coverage.import),0) AND target.list_id=l.id AND NOT target.is_deleted AND target.geog IS NOT NULL AND ST_DWithin(target.geog,proximity.point(unit.latitude::text,unit.longitude::text),nullif(cx.radius1,'')::double precision*1609.344,false)))`
	}
	return where, args
}

const mediaDistanceSQL = `7917.6*asin(sqrt(least(1.0,greatest(0.0,power(sin(radians((loc.data->>'latitude')::double precision-unit.latitude)/2),2)+cos(radians(unit.latitude))*cos(radians((loc.data->>'latitude')::double precision))*power(sin(radians((loc.data->>'longitude')::double precision-unit.longitude)/2),2)))))`

func mediaTargetCheck(ctx context.Context, tx *sql.Tx, campaign int64, target string) error {
	if target == "" {
		return nil
	}
	var content []byte
	if e := tx.QueryRowContext(ctx, `SELECT b.content||jsonb_build_object('locationRadius1',cx.radius1) FROM campaign.briefs b JOIN legacy.current_snapshot cs ON true LEFT JOIN readmodel.effective_campaign_context cx ON cx.snapshot_id=cs.snapshot_id AND cx.campaign_id=b.campaign_id WHERE b.campaign_id=$1`, campaign).Scan(&content); e != nil {
		return e
	}
	v := mediaValues(content)
	if target == "outside_zip" && strings.TrimSpace(v["zipCodes"]) == "" || target == "outside_county" && strings.TrimSpace(v["counties"]) == "" || target == "outside_radius" && media.Zero(v["locationRadius1"]).Sign() <= 0 {
		return mediaProblem("This targeting filter has no campaign target configured.")
	}
	if target == "outside_radius" {
		var ready bool
		if e := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM rfp_coverage.import)`).Scan(&ready); e != nil {
			return e
		}
		if !ready {
			return mediaProblem("Import client location data before evaluating distance filters.")
		}
	}
	return nil
}
func (r *CampaignMedia) Browse(ctx context.Context, a models.StaffProfile, id int64, q models.MediaQuery) (models.MediaWorkspace, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	tx, e := beginTrackedTx(ctx, r.db, &sql.TxOptions{Isolation: sql.LevelRepeatableRead}, a, "campaign_media.go.Browse")
	if e != nil {
		return models.MediaWorkspace{}, e
	}
	defer tx.Rollback()
	d, e := mediaBase(ctx, tx, a, id, q)
	if e != nil {
		return d, e
	}
	var activeSnapshot int64
	if e = tx.QueryRowContext(ctx, `SELECT snapshot_id FROM legacy.current_snapshot`).Scan(&activeSnapshot); e != nil {
		return d, e
	}
	optionRows, err := tx.QueryContext(ctx, campaignMarketsCTE+`SELECT id,name FROM market_rows WHERE id>0 ORDER BY name,id`, activeSnapshot, id)
	if err != nil {
		return d, err
	}
	marketOptions := []models.FlightOption{}
	for optionRows.Next() {
		var id int64
		var label string
		if err = optionRows.Scan(&id, &label); err != nil {
			break
		}
		if label == "" {
			label = fmt.Sprintf("Unknown market #%d", id)
		}
		marketOptions = append(marketOptions, models.FlightOption{Value: strconv.FormatInt(id, 10), Label: label})
	}
	if err == nil {
		err = optionRows.Err()
	}
	optionRows.Close()
	if err != nil {
		return d, err
	}
	d.Options["markets"] = marketOptions
	if q.State == "excluded" {
		return r.exclusionsPage(ctx, tx, d)
	}
	if e = mediaTargetCheck(ctx, tx, id, q.Target); e != nil {
		return d, e
	}
	where, args := mediaFilter(q)
	args = append([]any{id}, args...)
	if e = tx.QueryRowContext(ctx, `SELECT count(*)`+mediaJoins+` WHERE m.campaign_id=$1`+where, args...).Scan(&d.Total); e != nil {
		return d, e
	}
	order := map[string]string{"line": "m.line_number,m.id", "unit": "unit.unit_number,m.id", "vendor": "vendor.name,unit.unit_number,m.id", "market": "unit.market,unit.unit_number,m.id", "client_rate": "m.client_rate DESC NULLS LAST,m.id", "vendor_quote": "m.vendor_quote DESC NULLS LAST,m.id"}[q.Sort]
	args = append(args, q.PageSize, (q.Page-1)*q.PageSize)
	rows, e := tx.QueryContext(ctx, `SELECT `+mediaCols+mediaJoins+` WHERE m.campaign_id=$1`+where+` ORDER BY `+order+fmt.Sprintf(" LIMIT $%d OFFSET $%d", len(args)-1, len(args)), args...)
	if e != nil {
		return d, e
	}
	for rows.Next() {
		v, err := scanMedia(rows)
		if err != nil {
			e = err
			break
		}
		d.Entries = append(d.Entries, v)
	}
	if e == nil {
		e = rows.Err()
	}
	rows.Close()
	if e != nil {
		return d, e
	}
	if q.MarketID != nil {
		var snapshot int64
		if e = tx.QueryRowContext(ctx, `SELECT snapshot_id FROM legacy.current_snapshot`).Scan(&snapshot); e != nil {
			return d, e
		}
		scope, err := scanCampaignMarket(tx.QueryRowContext(ctx, campaignMarketsCTE+`SELECT `+marketColumns+` FROM market_rows WHERE id=$3`, snapshot, id, *q.MarketID))
		if err == sql.ErrNoRows && *q.MarketID == 0 {
			scope = models.CampaignMarket{ID: 0}
		} else if err != nil {
			return d, err
		}
		d.MarketScope = &scope
	}

	if e = mediaPreviousPurchases(ctx, tx, d.Campaign, d.Entries); e != nil {
		return d, e
	}
	if e = mediaProximity(ctx, tx, id, d.Entries); e != nil {
		return d, e
	}
	mediaCompatibility(&d)
	return d, tx.Commit()
}
func (r *CampaignMedia) Detail(ctx context.Context, a models.StaffProfile, c, id int64, page, purchases int) (models.MediaWorkspace, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	tx, e := beginTrackedTx(ctx, r.db, &sql.TxOptions{Isolation: sql.LevelRepeatableRead}, a, "campaign_media.go.Detail")
	if e != nil {
		return models.MediaWorkspace{}, e
	}
	defer tx.Rollback()
	d, e := mediaBase(ctx, tx, a, c, models.MediaQuery{})
	if e != nil {
		return d, e
	}
	entry, e := readMedia(ctx, tx, c, id)
	if e != nil {
		return d, e
	}
	entryList := []models.MediaEntry{entry}
	if e = mediaPreviousPurchases(ctx, tx, d.Campaign, entryList); e != nil {
		return d, e
	}
	entry = entryList[0]
	if e = mediaEntryEvidence(ctx, tx, c, &entry); e != nil {
		return d, e
	}
	d.Detail = &entry
	d.History.Page = page
	e = tx.QueryRowContext(ctx, `SELECT count(*) FROM campaign_media.audit WHERE campaign_id=$1 AND kind='entry' AND record_id=$2`, c, id).Scan(&d.History.Total)
	if e != nil {
		return d, e
	}
	rows, e := tx.QueryContext(ctx, `SELECT a.id,a.revision,a.action,a.actor_id,concat_ws(' ',u.firstname,u.lastname),a.created_at,a.before_state,a.after_state,a.reason FROM campaign_media.audit a JOIN users u ON u.id=a.actor_id WHERE a.campaign_id=$1 AND a.kind='entry' AND a.record_id=$2 ORDER BY a.id DESC LIMIT 50 OFFSET $3`, c, id, (page-1)*50)
	if e != nil {
		return d, e
	}
	for rows.Next() {
		var v models.AuditEvent
		var reason string
		if e = rows.Scan(&v.ID, &v.Revision, &v.Action, &v.ActorID, &v.ActorName, &v.CreatedAt, &v.Before, &v.After, &reason); e != nil {
			break
		}
		v.Action += " · " + reason
		d.History.Items = append(d.History.Items, v)
	}
	if e == nil {
		e = rows.Err()
	}
	rows.Close()
	if e != nil {
		return d, e
	}
	d.PurchasePage = purchases
	const purchasesFrom = ` FROM readmodel.effective_campaign_media m JOIN legacy.current_snapshot cs ON cs.snapshot_id=m.snapshot_id JOIN readmodel.effective_campaigns p ON p.snapshot_id=m.snapshot_id AND p.id=m.campaign_id LEFT JOIN crm.companies ag ON ag.id=p.agency_id LEFT JOIN crm.companies cl ON cl.id=p.client_id WHERE m.unit_id=$1 AND p.stage_id=2 AND m.status=1 AND(p.agency_id=$2 AND $2>0 OR p.client_id=$3 AND $3>0)`
	if e = tx.QueryRowContext(ctx, `SELECT count(*)`+purchasesFrom+` AND p.id<>$4`, entry.UnitID, d.Campaign.AgencyID, d.Campaign.ClientID, d.Campaign.ID).Scan(&d.PurchaseTotal); e != nil {
		return d, e
	}
	rows, e = tx.QueryContext(ctx, `SELECT m.id,p.id,p.name,coalesce(ag.name,''),coalesce(cl.name,''),coalesce(m.client_rate::text,''),coalesce(m.vendor_quote::text,''),coalesce(cx.submitted_raw,''),(m.row_status<>1 OR p.row_status<>1)`+strings.Replace(purchasesFrom, " WHERE", ` LEFT JOIN readmodel.effective_campaign_context cx ON cx.snapshot_id=p.snapshot_id AND cx.campaign_id=p.id WHERE`, 1)+` AND p.id<>$5 ORDER BY cx.submitted_raw DESC NULLS LAST,m.id DESC LIMIT 25 OFFSET $4`, entry.UnitID, d.Campaign.AgencyID, d.Campaign.ClientID, (purchases-1)*25, d.Campaign.ID)
	if e != nil {
		return d, e
	}
	for rows.Next() {
		var v models.MediaPurchase
		if e = rows.Scan(&v.EntryID, &v.CampaignID, &v.Campaign, &v.Agency, &v.Client, &v.ClientRate, &v.VendorQuote, &v.Submitted, &v.Deleted); e != nil {
			break
		}
		d.PurchaseHistory = append(d.PurchaseHistory, v)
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
func mediaChoiceIDs(choices []models.MediaChoice) []int64 {
	ids := []int64{}
	for _, c := range choices {
		ids = append(ids, c.ID)
	}
	return ids
}
func mediaPreview(ctx context.Context, tx *sql.Tx, a models.StaffProfile, c int64, cmd models.MediaCommand) (models.MediaPreview, error) {
	d := models.MediaPreview{Command: cmd, Rows: []models.MediaPreviewRow{}, Warnings: []string{}}
	var e error
	if _, e = tx.ExecContext(ctx, `SET LOCAL jit=off`); e != nil {
		return d, e
	}
	d.Campaign, e = mediaAccess(ctx, tx, a, c, false)
	if e != nil {
		return d, e
	}
	if d.Campaign.RowStatus != 1 {
		return d, services.ErrDeleted
	}
	d.Settings, e = mediaSettings(ctx, tx, d.Campaign)
	if e != nil {
		return d, e
	}
	if cmd.AgencyFingerprint != "" && cmd.AgencyFingerprint != d.Settings.Fingerprint {
		return d, services.ErrConflict
	}
	d.Command.AgencyFingerprint = d.Settings.Fingerprint
	for _, choice := range cmd.Choices {
		before, err := readMedia(ctx, tx, c, choice.ID)
		if err != nil {
			return d, err
		}
		if before.Revision != choice.Revision {
			return d, services.ErrConflict
		}
		if before.Value("rowStatus") != "1" {
			return d, services.ErrDeleted
		}
		var after models.MediaEntry
		if cmd.Action == "price" {
			if !before.Board.Found {
				return d, mediaProblem("Resolve unavailable inventory before applying automated pricing to that entry.")
			}
			after, err = media.Price(before, cmd.Pricing, d.Settings)
		} else {
			after, err = media.Manual(before, choice.Fields)
		}
		if err != nil {
			return d, mediaProblem(fmt.Sprintf("Entry #%d: %s", before.ID, err.Error()))
		}
		d.Rows = append(d.Rows, models.MediaPreviewRow{Before: before, After: after})
	}
	if cmd.Pricing.IncludeInstall || cmd.Pricing.IncludeProduction {
		d.Warnings = append(d.Warnings, "Bundled vendor costs are added to the client media rate. Separately quoted client installation/production remain as shown; review both before applying.")
	}
	if cmd.Pricing.IncludePhoto {
		d.Warnings = append(d.Warnings, "The campaign photo fee is added to every chosen row, matching the source calculator. The vendor photo-fee indicator is informational.")
	}
	return d, nil
}
func (r *CampaignMedia) Preview(ctx context.Context, a models.StaffProfile, c int64, cmd models.MediaCommand) (models.MediaPreview, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	tx, e := beginTrackedTx(ctx, r.db, &sql.TxOptions{Isolation: sql.LevelRepeatableRead}, a, "campaign_media.go.Preview")
	if e != nil {
		return models.MediaPreview{}, e
	}
	defer tx.Rollback()
	d, e := mediaPreview(ctx, tx, a, c, cmd)
	if e != nil {
		return d, e
	}
	return d, tx.Commit()
}

func mediaCompatibility(d *models.MediaWorkspace) {
	section := &models.CampaignSection[models.CampaignMedia]{Total: d.Total, Items: []models.CampaignMedia{}}
	pointer := func(s string) *string {
		if s == "" {
			return nil
		}
		return &s
	}
	for _, e := range d.Entries {
		spots, _ := strconv.Atoi(e.Value("spots"))
		status, _ := strconv.Atoi(e.Value("status"))
		row, _ := strconv.Atoi(e.Value("rowStatus"))
		line, _ := strconv.Atoi(e.Value("lineNumber"))
		io, _ := strconv.ParseInt(e.Value("insertionOrderId"), 10, 64)
		section.Items = append(section.Items, models.CampaignMedia{ID: e.ID, CampaignID: e.CampaignID, UnitID: e.UnitID, UnitFound: e.Board.Found, UnitNumber: e.Board.Number, UnitName: e.Board.Name, CompanyID: e.Board.VendorID, CompanyName: e.Board.Vendor, MediaType: e.Board.Format, Market: e.Board.Market, City: e.Board.City, State: e.Board.State, Spots: spots, Status: status, RowStatus: row, LineNumber: line, InsertionOrderID: io, VendorQuote: pointer(e.Value("vendorQuote")), ClientRate: pointer(e.Value("clientRate")), AgencyCommission: pointer(e.Value("agencyCommission")), AgencyPay: pointer(e.Value("agencyPay")), DOAProfit: pointer(e.Value("doaProfit")), Install: pointer(e.Value("install")), Production: pointer(e.Value("production")), ClientInstallCost: pointer(e.Value("clientInstallCost")), ClientProductionCost: pointer(e.Value("clientProductionCost"))})
	}
	d.Media = section
}
