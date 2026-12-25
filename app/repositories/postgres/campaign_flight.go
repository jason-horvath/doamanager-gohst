package postgres

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"gohst/app/models"
	"gohst/app/services"
	"math/big"
	"strconv"
	"strings"
	"time"

	"github.com/lib/pq"
)

type Flights struct{ db *sql.DB }

func NewFlights(db *sql.DB) *Flights { return &Flights{db} }

const flightColumns = `kind,id,legacy_id,campaign_id,flight_id,creative_id,data,is_deleted,deleted_at,revision`

func flightRecord(row scanner) (models.FlightRecord, error) {
	var r models.FlightRecord
	e := row.Scan(&r.Kind, &r.ID, &r.LegacyID, &r.CampaignID, &r.FlightID, &r.CreativeID, &r.Data, &r.Deleted, &r.DeletedAt, &r.Revision)
	if e != nil {
		return r, e
	}
	var raw map[string]json.RawMessage
	if e = json.Unmarshal(r.Data, &raw); e != nil {
		return r, e
	}
	r.Values = map[string]string{}
	for k, v := range raw {
		if string(v) == "null" {
			continue
		}
		var s string
		if json.Unmarshal(v, &s) == nil {
			r.Values[k] = s
		} else {
			r.Values[k] = string(v)
		}
	}
	return r, nil
}
func readFlight(ctx context.Context, tx *sql.Tx, campaign int64, kind string, id int64) (models.FlightRecord, error) {
	return flightRecord(tx.QueryRowContext(ctx, "SELECT "+flightColumns+" FROM flights.records WHERE campaign_id=$1 AND kind=$2 AND id=$3", campaign, kind, id))
}
func flightCampaign(ctx context.Context, tx *sql.Tx, id int64, write bool) (models.Campaign, error) {
	if write {
		if _, e := tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(617230421,$1::integer)", id); e != nil {
			return models.Campaign{}, e
		}
	}
	c, e := scanCampaign(tx.QueryRowContext(ctx, "SELECT "+campaignColumns+" FROM "+campaignFrom+" JOIN legacy.current_snapshot current ON current.snapshot_id=p.snapshot_id WHERE p.id=$1", id))
	if e != nil {
		return c, e
	}
	if write && c.RowStatus != 1 {
		return c, services.ErrDeleted
	}
	return c, nil
}
func (r *Flights) List(ctx context.Context, campaign, flight int64, state, q string, page int) (models.CampaignFlights, error) {
	d := models.CampaignFlights{Items: []models.FlightRecord{}, Records: []models.FlightRecord{}, Media: []models.CampaignMedia{}, Options: map[string][]models.FlightOption{}, State: state, Query: q, Page: page, History: models.AuditHistory{Items: []models.AuditEvent{}, Page: page, PageSize: 50}}
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	tx, e := beginTrackedTx(ctx, r.db, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead}, nil, "campaign_flight.go.List")
	if e != nil {
		return d, e
	}
	defer tx.Rollback()
	d.DetailID = flight
	d.Campaign, e = flightCampaign(ctx, tx, campaign, false)
	if e != nil {
		return d, e
	}
	e = tx.QueryRowContext(ctx, `SELECT s.imported_at FROM flights.snapshots s JOIN flights.import i ON i.snapshot_id=s.id`).Scan(&d.ImportedAt)
	if e != nil && e != sql.ErrNoRows {
		return d, e
	}
	if e = tx.QueryRowContext(ctx, `SELECT coalesce((data->>'billingTypeId')::int,1) FROM campaign.effective r JOIN legacy.current_snapshot s ON s.snapshot_id=r.snapshot_id WHERE source_table='proposal' AND source_id=$1`, campaign).Scan(&d.BillingType); e != nil {
		return d, e
	}
	where := `campaign_id=$1 AND kind='flight' AND ($2::bigint=0 OR id=$2) AND ($3='all' OR is_deleted=($3='deleted')) AND ($4='' OR concat_ws(' ',id::text,data->>'startDate',data->>'endDate') ILIKE $5)`
	args := []any{campaign, flight, state, q, literalSearch(q)}
	if e = tx.QueryRowContext(ctx, "SELECT count(*) FROM flights.records WHERE "+where, args...).Scan(&d.Total); e != nil {
		return d, e
	}
	args = append(args, (page-1)*25)
	rows, e := tx.QueryContext(ctx, "SELECT "+flightColumns+" FROM flights.records WHERE "+where+" ORDER BY data->>'startDate',id LIMIT 25 OFFSET $6", args...)
	if e != nil {
		return d, e
	}
	for rows.Next() {
		v, err := flightRecord(rows)
		if err != nil {
			rows.Close()
			return d, err
		}
		d.Items = append(d.Items, v)
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		return d, e
	}
	if flight > 0 && len(d.Items) == 0 {
		return d, sql.ErrNoRows
	}
	ids := []int64{}
	for _, f := range d.Items {
		ids = append(ids, f.ID)
	}
	rows, e = tx.QueryContext(ctx, "SELECT "+flightColumns+" FROM flights.records WHERE campaign_id=$1 AND kind<>'flight' AND flight_id=ANY($2) AND ($3='all' OR is_deleted=($3='deleted')) ORDER BY kind,id", campaign, pq.Array(ids), state)
	if e != nil {
		return d, e
	}
	for rows.Next() {
		v, err := flightRecord(rows)
		if err != nil {
			rows.Close()
			return d, err
		}
		d.Records = append(d.Records, v)
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		return d, e
	}
	if flight > 0 {
		// Use the same Media projection as campaign browsing, keeping duplicate entries.
		snapshot, _, err := campaignSnapshot(ctx, tx)
		if err != nil {
			return d, err
		}
		section, err := campaignMedia(ctx, tx, snapshot, campaign, models.CampaignSectionQuery{State: "selected", Page: 1, PageSize: 10000})
		if err != nil {
			return d, err
		}
		d.Media = section.Items
	}
	rows, e = tx.QueryContext(ctx, `SELECT source_table,source_id,coalesce(data->>'content',data->>'connectionName','') FROM flights.source r JOIN flights.import i ON i.snapshot_id=r.snapshot_id WHERE source_table IN('lu_periodtypes','lu_dynamicContentType','lu_font','lu_alignment','lu_overflow','data_connection') AND coalesce(data->>'rowStatus','1')='1' ORDER BY source_table,source_id`)
	if e != nil {
		return d, e
	}
	keys := map[string]string{"lu_font": "font", "lu_alignment": "alignment", "lu_overflow": "overflow", "data_connection": "connection", "lu_periodtypes": "periodTypeId", "lu_dynamicContentType": "contentTypeId"}
	for rows.Next() {
		var table string
		var id int64
		var label string
		if e = rows.Scan(&table, &id, &label); e != nil {
			rows.Close()
			return d, e
		}
		d.Options[keys[table]] = append(d.Options[keys[table]], models.FlightOption{Value: strconv.FormatInt(id, 10), Label: label})
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		return d, e
	}
	if flight > 0 {
		d.Boards, e = flightBoards(ctx, tx, campaign, d.Media, d.Records)
		if e != nil {
			return d, e
		}
	}
	if flight > 0 {
		d.FileVersions, e = flightFileVersions(ctx, tx, campaign, flight)
		if e != nil {
			return d, e
		}
		d.Conflicts, e = flightConflicts(ctx, tx, campaign, flight)
		if e != nil {
			return d, e
		}
	}
	d.History, e = flightHistory(ctx, tx, campaign, 1)
	if e != nil {
		return d, e
	}
	return d, tx.Commit()
}
func flightHistory(ctx context.Context, tx *sql.Tx, campaign int64, page int) (models.AuditHistory, error) {
	h := models.AuditHistory{Items: []models.AuditEvent{}, Page: page, PageSize: 50}
	e := tx.QueryRowContext(ctx, "SELECT count(*) FROM flights.audit WHERE campaign_id=$1", campaign).Scan(&h.Total)
	if e != nil {
		return h, e
	}
	rows, e := tx.QueryContext(ctx, `SELECT a.id,a.revision,a.action||' '||a.kind||' #'||a.record_id,a.actor_id,concat_ws(' ',u.firstname,u.lastname),a.created_at,a.before_state,a.after_state FROM flights.audit a JOIN users u ON u.id=a.actor_id WHERE campaign_id=$1 ORDER BY a.id DESC LIMIT 50 OFFSET $2`, campaign, (page-1)*50)
	if e != nil {
		return h, e
	}
	defer rows.Close()
	for rows.Next() {
		var v models.AuditEvent
		if e = rows.Scan(&v.ID, &v.Revision, &v.Action, &v.ActorID, &v.ActorName, &v.CreatedAt, &v.Before, &v.After); e != nil {
			return h, e
		}
		v.Before = flightPublicAudit(v.Before)
		v.After = flightPublicAudit(v.After)
		h.Items = append(h.Items, v)
	}
	return h, rows.Err()
}
func flightAudit(ctx context.Context, tx *sql.Tx, actor int64, action string, before, after models.FlightRecord) error {
	// Audit preserves exact protected source fields; it is never used as a file URL.
	old, _ := json.Marshal(map[string]any{"data": json.RawMessage(before.Data), "deleted": before.Deleted})
	if before.ID == 0 {
		old = []byte(`{}`)
	}
	now, _ := json.Marshal(map[string]any{"data": json.RawMessage(after.Data), "deleted": after.Deleted})
	var id int64
	e := tx.QueryRowContext(ctx, `INSERT INTO flights.audit(campaign_id,kind,record_id,revision,action,actor_id,before_state,after_state) VALUES($1,$2,$3,$4,$5,$6,$7,$8) RETURNING id`, after.CampaignID, after.Kind, after.ID, after.Revision, action, actor, string(old), string(now)).Scan(&id)
	if e != nil {
		return e
	}
	_, e = tx.ExecContext(ctx, `INSERT INTO flights.integration_intents(audit_id,campaign_id) VALUES($1,$2)`, id, after.CampaignID)
	return e
}
func flightProblem(message string) error {
	return &services.ValidationError{Fields: map[string]string{"_form": message}}
}
func initialFlightData(kind string) map[string]any {
	d := map[string]any{"rowStatus": 1}
	switch kind {
	case "flight":
		d["isBillable"] = "1"
		d["imagesPerPage"] = "1"
		d["billboardsPerPage"] = "1"
	case "creative":
		d["creativeName"] = ""
		d["isDynamic"] = "0"
		d["runtimePercent"] = "0"
		d["contentGroupId"] = "0"
	case "assignment":
		for _, f := range models.FlightFields(kind) {
			if f.Type == "text" || f.Type == "date" || f.Type == "select" {
				continue
			}
			d[f.Key] = "0"
		}
		for _, k := range []string{"allDays", "allDay", "displayZeroMediaCost", "quantity", "spots", "clientSpots", "vendorSpots", "percentage"} {
			d[k] = "1"
		}
		d["periodTypeId"] = "2"
		d["chartingColor"] = ""
	case "dynamic":
		d["contentTypeId"] = "1"
		d["fontSize"] = "24"
		d["fontColor"] = "000000"
		d["height"] = "80"
		d["width"] = "200"
		d["xCoord"] = "0"
		d["yCoord"] = "0"
		d["bold"] = "0"
		d["italic"] = "0"
		d["dateFormat"] = "DD Days, HH Hours"
	}
	return d
}
func (r *Flights) Change(ctx context.Context, campaign int64, kind string, id, actor int64, action string, c models.FlightChange) (models.FlightRecord, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	tx, e := beginTrackedTx(ctx, r.db, nil, actor, "campaign_flight.go.Change")
	if e != nil {
		return models.FlightRecord{}, e
	}
	defer tx.Rollback()
	if _, e = flightCampaign(ctx, tx, campaign, true); e != nil {
		return models.FlightRecord{}, e
	}
	var old models.FlightRecord
	data := initialFlightData(kind)
	changed := map[string]string{}
	if action == "created" {
		existing, err := flightRecord(tx.QueryRowContext(ctx, "SELECT "+flightColumns+" FROM flights.records WHERE kind=$1 AND request_key=$2", kind, c.RequestKey))
		if err == nil {
			if existing.CampaignID != campaign || existing.Deleted || kind != "flight" && (existing.FlightID != c.FlightID || c.CreativeID > 0 && existing.CreativeID != c.CreativeID) || c.MediaID > 0 && existing.Int("proposalBillboardId") != c.MediaID {
				return old, services.ErrConflict
			}
			for k, v := range c.Fields {
				if !sameFlightField(kind, k, strings.TrimSpace(v), existing.Value(k)) {
					return old, services.ErrConflict
				}
			}
			if c.AssetID > 0 && c.AssetID != existing.Int("assetId") {
				var matches bool
				if e = tx.QueryRowContext(ctx, `SELECT a.digest=b.digest FROM flights.assets a JOIN flights.assets b ON b.campaign_id=a.campaign_id WHERE a.id=$1 AND b.id=$2 AND a.campaign_id=$3`, c.AssetID, existing.Int("assetId"), campaign).Scan(&matches); e != nil || !matches {
					return old, services.ErrConflict
				}
			}

			return existing, nil
		}
		if err != sql.ErrNoRows {
			return old, err
		}
	} else {
		old, e = readFlight(ctx, tx, campaign, kind, id)
		if e != nil {
			return old, e
		}
		if old.FlightID != c.FlightID && c.FlightID > 0 {
			return old, services.ErrNotFound
		}
		if old.Revision != c.Revision {
			return old, services.ErrConflict
		}
		if old.Deleted && action != "restored" {
			return old, services.ErrDeleted
		}
		if !old.Deleted && action == "restored" {
			return old, services.ErrConflict
		}
		data = map[string]any{}
		decoder := json.NewDecoder(bytes.NewReader(old.Data))
		decoder.UseNumber()
		if e = decoder.Decode(&data); e != nil {
			return old, e
		}
	}
	if action == "created" || action == "updated" {
		for k, v := range c.Fields {
			if old.ID == 0 || !sameFlightField(kind, k, v, old.Value(k)) {
				changed[k] = strings.TrimSpace(v)
			}
		}
		if e = services.ValidateFlightFields(kind, changed); e != nil {
			return old, e
		}
		for k, v := range changed {
			data[k] = v
		}
	}
	flight, creative := old.FlightID, old.CreativeID
	if action == "created" {
		flight, creative = c.FlightID, c.CreativeID
		if kind == "flight" {
			flight = 0
			creative = 0
			data["proposalId"] = campaign
		} else {
			parent, err := readFlight(ctx, tx, campaign, "flight", flight)
			if err != nil {
				return old, err
			}
			if parent.Deleted {
				return old, services.ErrDeleted
			}
			data["flightDateId"] = flight
			if kind == "assignment" || kind == "dynamic" || kind == "variant" {
				cr, err := readFlight(ctx, tx, campaign, "creative", creative)
				if err != nil {
					return old, err
				}
				if cr.Deleted || cr.FlightID != flight {
					return old, services.ErrConflict
				}
				data["creativeId"] = creative
			}
			if kind == "assignment" {
				var board int64
				var client, vendor, install, production, cinstall, cproduction sql.NullString
				var spots int
				err := tx.QueryRowContext(ctx, `SELECT unit_id,coalesce(spots,1),client_rate::text,vendor_quote::text,install::text,production::text,client_install_cost::text,client_production_cost::text FROM readmodel.effective_campaign_media m JOIN legacy.current_snapshot s ON s.snapshot_id=m.snapshot_id WHERE id=$1 AND campaign_id=$2 AND row_status=1 AND status=1`, c.MediaID, campaign).Scan(&board, &spots, &client, &vendor, &install, &production, &cinstall, &cproduction)
				if err != nil {
					return old, err
				}
				// Each source Media occurrence is explicit. Duplicate legacy assignments
				// remain; accidental duplicate new placements are rejected.
				var duplicate bool
				if e = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM flights.records WHERE kind='assignment' AND campaign_id=$1 AND creative_id=$2 AND NOT is_deleted AND (data->>'proposalBillboardId')::bigint=$3)`, campaign, creative, c.MediaID).Scan(&duplicate); e != nil {
					return old, e
				}
				if duplicate {
					return old, flightProblem("This Media entry is already assigned to this creative.")
				}
				var billingType int
				if e = tx.QueryRowContext(ctx, `SELECT coalesce((data->>'billingTypeId')::int,1) FROM campaign.effective r JOIN legacy.current_snapshot s ON s.snapshot_id=r.snapshot_id WHERE source_table='proposal' AND source_id=$1`, campaign).Scan(&billingType); e != nil {
					return old, e
				}
				if billingType == 3 {
					data["periodTypeId"] = "1"
				} else {
					data["periodTypeId"] = nil
				}
				data["proposalId"] = campaign
				data["billboardId"] = board
				data["proposalBillboardId"] = c.MediaID
				data["startDate"] = parent.Value("startDate")
				data["endDate"] = parent.Value("endDate")
				data["spots"] = strconv.Itoa(spots)
				defaults := map[string]sql.NullString{"periodCost": client, "vendorPeriodCost": vendor, "vendorInstallCost": install, "vendorProductionCost": production, "productionCost": production, "installCost": install}
				if cproduction.Valid && cproduction.String != "0.00" {
					defaults["productionCost"] = cproduction
				}
				if cinstall.Valid && cinstall.String != "0.00" {
					defaults["installCost"] = cinstall
				}
				var charged bool
				if e = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM flights.records a JOIN flights.records c ON c.kind='creative' AND c.id=a.creative_id AND NOT c.is_deleted WHERE a.kind='assignment' AND a.campaign_id=$1 AND a.flight_id=$2 AND NOT a.is_deleted AND (a.data->>'billboardId')::bigint=$3)`, campaign, flight, board).Scan(&charged); e != nil {
					return old, e
				}
				if charged {
					for k := range defaults {
						defaults[k] = sql.NullString{String: "0", Valid: true}
					}
					if cproduction.Valid && cproduction.String != "0.00" {
						defaults["productionCost"] = cproduction
					}
					if cinstall.Valid && cinstall.String != "0.00" {
						defaults["installCost"] = cinstall
					}
				}
				var digital bool
				if e = tx.QueryRowContext(ctx, `SELECT coalesce((t.data->>'isDigital')::int,0)=1 FROM inventory.effective b JOIN legacy.current_snapshot s ON s.snapshot_id=b.snapshot_id LEFT JOIN legacy.records t ON t.snapshot_id=b.snapshot_id AND t.source_table='lu_advertisingtype' AND t.source_id=(b.data->>'typeId')::bigint WHERE b.source_table='billboard' AND b.source_id=$1`, board).Scan(&digital); e != nil {
					return old, e
				}
				spotValue := "1"
				if digital {
					spotValue = strconv.Itoa(spots)
					if charged {
						spotValue = "0"
					}
				}
				data["clientSpots"] = spotValue
				data["vendorSpots"] = spotValue
				for k, v := range defaults {
					if _, ok := c.Fields[k]; !ok {
						if v.Valid {
							data[k] = v.String
						} else {
							data[k] = "0"
						}
					}
				}
				for k, v := range c.Fields {
					data[k] = v
				}
			}
		}
	}
	// An active parent is required for every child mutation, including restores.
	if kind != "flight" {
		parent, err := readFlight(ctx, tx, campaign, "flight", flight)
		if err != nil {
			return old, err
		}
		if parent.Deleted {
			return old, services.ErrDeleted
		}
	}
	if (kind == "assignment" || kind == "dynamic" || kind == "variant") && action != "deleted" {
		cr, err := readFlight(ctx, tx, campaign, "creative", creative)
		if err != nil {
			return old, err
		}
		if cr.Deleted || cr.FlightID != flight {
			return old, services.ErrConflict
		}
	}
	if action == "created" || action == "updated" {
		if e = validateFlightRelations(ctx, tx, campaign, kind, flight, data, changed, action == "created"); e != nil {
			return old, e
		}
		if kind == "flight" && (old.ID == 0 || flightFieldChanged(changed, "startDate") || flightFieldChanged(changed, "endDate")) {
			start, end := flightString(data, "startDate"), flightString(data, "endDate")
			var billing int
			if e = tx.QueryRowContext(ctx, `SELECT coalesce((data->>'billingTypeId')::int,1) FROM campaign.effective r JOIN legacy.current_snapshot s ON s.snapshot_id=r.snapshot_id WHERE source_table='proposal' AND source_id=$1`, campaign).Scan(&billing); e != nil {
				return old, e
			}
			periods, err := services.FlightPeriods(start, end, billing)
			if err != nil {
				return old, flightProblem("Choose a valid start and end date, with the end on or after the start.")
			}
			data["periods"] = periods
		}
		if c.AssetID > 0 {
			if kind != "creative" && kind != "variant" {
				return old, services.ErrInvalidFilter
			}
			var exists bool
			if e = tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM flights.assets WHERE id=$1 AND campaign_id=$2)", c.AssetID, campaign).Scan(&exists); e != nil {
				return old, e
			}
			if !exists {
				return old, services.ErrNotFound
			}
			data["assetId"] = c.AssetID
			var assetMIME, assetName string
			var assetWidth, assetHeight int
			if e = tx.QueryRowContext(ctx, "SELECT mime,name,width,height FROM flights.assets WHERE id=$1 AND campaign_id=$2", c.AssetID, campaign).Scan(&assetMIME, &assetName, &assetWidth, &assetHeight); e != nil {
				return old, e
			}
			data["assetMIME"] = assetMIME
			data["assetName"] = assetName
			data["pixelWidth"] = assetWidth
			data["pixelHeight"] = assetHeight
		}
		if kind == "variant" && old.ID == 0 && c.AssetID == 0 {
			return old, flightProblem("Upload a sized creative file before saving.")
		}
	}
	if action == "deleted" {
		var locked bool
		switch kind {
		case "assignment":
			locked = old.Int("documentId") > 0
		case "creative":
			e = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM flights.records WHERE kind='assignment' AND campaign_id=$1 AND creative_id=$2 AND NOT is_deleted)`, campaign, id).Scan(&locked)
		case "flight":
			e = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM flights.records WHERE kind='assignment' AND campaign_id=$1 AND flight_id=$2 AND NOT is_deleted)`, campaign, id).Scan(&locked)
		case "group":
			e = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM flights.records WHERE kind='creative' AND campaign_id=$1 AND NOT is_deleted AND (data->>'contentGroupId')::bigint=$2)`, campaign, id).Scan(&locked)
		}
		if e != nil {
			return old, e
		}
		if locked {
			return old, flightProblem("Remove active assignments or group membership first. An assignment with uploaded POP cannot be removed.")
		}
	}
	if action == "updated" && len(changed) == 0 && c.AssetID == 0 {
		return old, nil
	}
	encoded, e := json.Marshal(data)
	if e != nil {
		return old, e
	}
	var result models.FlightRecord
	if action == "created" {
		result, e = flightRecord(tx.QueryRowContext(ctx, "INSERT INTO flights.records(kind,campaign_id,flight_id,creative_id,data,updated_by,updated_at,request_key) VALUES($1,$2,$3,$4,$5,$6,clock_timestamp(),$7) RETURNING "+flightColumns, kind, campaign, flight, creative, string(encoded), actor, c.RequestKey))
		if e == nil && kind == "flight" {
			_, e = tx.ExecContext(ctx, "UPDATE flights.records SET flight_id=id WHERE kind='flight' AND id=$1", result.ID)
			result.FlightID = result.ID
		}
	} else {
		if string(encoded) == string(old.Data) && action == "updated" {
			return old, nil
		}
		result, e = flightRecord(tx.QueryRowContext(ctx, "UPDATE flights.records SET data=$1,is_deleted=$2,deleted_at=CASE WHEN $2 THEN clock_timestamp() ELSE NULL END,revision=revision+1,updated_by=$3,updated_at=clock_timestamp() WHERE kind=$4 AND id=$5 AND campaign_id=$6 RETURNING "+flightColumns, string(encoded), action == "deleted", actor, kind, id, campaign))
	}
	if e != nil {
		return old, e
	}
	if e = flightAudit(ctx, tx, actor, action, old, result); e != nil {
		return old, e
	}
	if e = tx.Commit(); e != nil {
		return old, e
	}
	return result, nil
}
func flightString(data map[string]any, k string) string {
	v := data[k]
	if v == nil {
		return ""
	}
	return fmt.Sprint(v)
}
func validateFlightRelations(ctx context.Context, tx *sql.Tx, campaign int64, kind string, flight int64, data map[string]any, changed map[string]string, created bool) error {
	if kind == "group" && strings.TrimSpace(flightString(data, "contentGroupName")) == "" {
		return flightProblem("Enter a content group name.")
	}
	if kind == "creative" {
		if _, changedGroup := changed["contentGroupId"]; changedGroup || created {
			v := flightString(data, "contentGroupId")
			if v != "" && v != "0" {
				id, _ := strconv.ParseInt(v, 10, 64)
				g, e := readFlight(ctx, tx, campaign, "group", id)
				if e != nil {
					return e
				}
				if g.Deleted || g.FlightID != flight {
					return services.ErrConflict
				}
			}
		}
	}
	if kind == "assignment" && (created || flightFieldChanged(changed, "startDate") || flightFieldChanged(changed, "endDate")) {
		s, t := flightString(data, "startDate"), flightString(data, "endDate")
		if len(s) < 10 || len(t) < 10 || t[:10] < s[:10] {
			return flightProblem("Set a valid assignment schedule with the end on or after the start.")
		}
	}
	if kind == "variant" {
		for _, k := range []string{"height", "width"} {
			v := flightString(data, k)
			if !regexpFlightPositive(v) {
				return flightProblem("Enter positive height and width.")
			}
		}
	}
	if kind == "dynamic" {
		for _, pair := range []struct{ k, t string }{{"fontId", "lu_font"}, {"alignmentId", "lu_alignment"}, {"overflowId", "lu_overflow"}, {"connectionId", "data_connection"}} {
			if _, ok := changed[pair.k]; !ok && !created {
				continue
			}
			v := flightString(data, pair.k)
			if v == "" || v == "0" {
				continue
			}
			var found bool
			if e := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM flights.source r JOIN flights.import i ON i.snapshot_id=r.snapshot_id WHERE source_table=$1 AND source_id=$2 AND coalesce(data->>'rowStatus','1')='1')`, pair.t, v).Scan(&found); e != nil {
				return e
			}
			if !found {
				return flightProblem("Choose an available content setting.")
			}
		}
		if flightString(data, "contentTypeId") == "3" && (flightString(data, "connectionId") == "" || flightString(data, "connectionId") == "0") {
			return flightProblem("A data content area needs an available connection.")
		}
	}
	return nil
}
func regexpFlightPositive(s string) bool {
	v, ok := new(big.Rat).SetString(s)
	return ok && v.Sign() > 0
}

func sameFlightField(kind, key, a, b string) bool {
	if a == b {
		return true
	}
	for _, f := range models.FlightFields(kind) {
		if f.Key != key {
			continue
		}
		if f.Type == "date" && len(a) == 10 && len(b) >= 10 && a == b[:10] {
			return true
		}
		if f.Type == "datetime-local" && len(a) == 16 && len(b) >= 16 && a == strings.Replace(b[:16], " ", "T", 1) {
			return true
		}
	}
	return false
}

func flightPublicAudit(raw json.RawMessage) json.RawMessage {
	var x map[string]json.RawMessage
	if json.Unmarshal(raw, &x) != nil {
		return json.RawMessage(`{}`)
	}
	var data map[string]json.RawMessage
	if json.Unmarshal(x["data"], &data) == nil {
		delete(data, "privateKey")
		delete(data, "filename")
		x["data"], _ = json.Marshal(data)
	}
	out, _ := json.Marshal(x)
	return out
}

func flightFieldChanged(fields map[string]string, k string) bool { _, ok := fields[k]; return ok }

func (r *Flights) History(ctx context.Context, campaign int64, page int) (models.FlightHistory, error) {
	out := models.FlightHistory{}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	tx, e := beginTrackedTx(ctx, r.db, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead}, nil, "campaign_flight.go.History")
	if e != nil {
		return out, e
	}
	defer tx.Rollback()
	out.Campaign, e = flightCampaign(ctx, tx, campaign, false)
	if e != nil {
		return out, e
	}
	out.History, e = flightHistory(ctx, tx, campaign, page)
	if e != nil {
		return out, e
	}
	return out, tx.Commit()
}
