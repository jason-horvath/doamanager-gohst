package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/lib/pq"
	"gohst/app/models"
	"gohst/app/production"
	"gohst/app/services"
	"strings"
	"time"
)

const productionOrderColumns = `id,campaign_id,actor_id,auth_version,snapshot,digest,state,provider_id,revision,created_at,updated_at`

func scanProductionOrder(row scanner) (models.ProductionOrder, error) {
	var o models.ProductionOrder
	var raw []byte
	e := row.Scan(&o.ID, &o.CampaignID, &o.ActorID, &o.AuthVersion, &raw, &o.Digest, &o.State, &o.ProviderID, &o.Revision, &o.CreatedAt, &o.UpdatedAt)
	if e == nil {
		o.SnapshotRaw = append([]byte{}, raw...)
		e = json.Unmarshal(raw, &o.Snapshot)
	}
	return o, e
}
func (r *Production) Order(ctx context.Context, a models.StaffProfile, c, id int64) (models.ProductionOrder, error) {
	var o models.ProductionOrder
	tx, e := beginTrackedTx(ctx, r.db, nil, a, "campaign_production.go.Order")
	if e != nil {
		return o, e
	}
	defer tx.Rollback()
	if _, e = productionAccess(ctx, tx, a, c, false); e != nil {
		return o, e
	}
	o, e = scanProductionOrder(tx.QueryRowContext(ctx, `SELECT `+productionOrderColumns+` FROM production.orders WHERE campaign_id=$1 AND id=$2`, c, id))
	if e != nil {
		return o, e
	}
	rows, e := tx.QueryContext(ctx, `SELECT report FROM production.updates WHERE order_id=$1 ORDER BY id DESC`, id)
	if e != nil {
		return o, e
	}
	for rows.Next() {
		var raw []byte
		var report models.ProductionReport
		if e = rows.Scan(&raw); e != nil {
			break
		}
		if e = json.Unmarshal(raw, &report); e != nil {
			break
		}
		o.Reports = append(o.Reports, report)
	}
	if e == nil {
		e = rows.Err()
	}
	rows.Close()
	if e != nil {
		return o, e
	}
	return o, tx.Commit()
}
func (r *Production) History(ctx context.Context, a models.StaffProfile, c int64, page, orderPage int) ([]models.ProductionEvent, int, []models.ProductionOrder, int, error) {
	out := []models.ProductionEvent{}
	orders := []models.ProductionOrder{}
	tx, e := beginTrackedTx(ctx, r.db, nil, a, "campaign_production.go.History")
	if e != nil {
		return out, 0, orders, 0, e
	}
	defer tx.Rollback()
	if _, e = productionAccess(ctx, tx, a, c, false); e != nil {
		return out, 0, orders, 0, e
	}
	var total, ot int
	if e = tx.QueryRowContext(ctx, `SELECT count(*) FROM production.events WHERE campaign_id=$1`, c).Scan(&total); e != nil {
		return out, 0, orders, 0, e
	}
	rows, e := tx.QueryContext(ctx, `SELECT ev.id,coalesce(ev.order_id,0),ev.action,concat_ws(' ',u.firstname,u.lastname),ev.data,ev.created_at FROM production.events ev JOIN users u ON u.id=ev.actor_id WHERE campaign_id=$1 ORDER BY ev.id DESC LIMIT 30 OFFSET $2`, c, (page-1)*30)
	if e != nil {
		return out, 0, orders, 0, e
	}
	for rows.Next() {
		var v models.ProductionEvent
		if e = rows.Scan(&v.ID, &v.OrderID, &v.Action, &v.Actor, &v.Data, &v.CreatedAt); e != nil {
			break
		}
		out = append(out, v)
	}
	if e == nil {
		e = rows.Err()
	}
	rows.Close()
	if e != nil {
		return out, 0, orders, 0, e
	}
	if e = tx.QueryRowContext(ctx, `SELECT count(*) FROM production.orders WHERE campaign_id=$1`, c).Scan(&ot); e != nil {
		return out, 0, orders, 0, e
	}
	rows, e = tx.QueryContext(ctx, `SELECT `+productionOrderColumns+` FROM production.orders WHERE campaign_id=$1 ORDER BY id DESC LIMIT 20 OFFSET $2`, c, (orderPage-1)*20)
	if e != nil {
		return out, 0, orders, 0, e
	}
	for rows.Next() {
		o, err := scanProductionOrder(rows)
		if err != nil {
			e = err
			break
		}
		orders = append(orders, o)
	}
	if e == nil {
		e = rows.Err()
	}
	rows.Close()
	if e != nil {
		return out, 0, orders, 0, e
	}
	return out, total, orders, ot, tx.Commit()
}
func (r *Production) Apply(ctx context.Context, a models.StaffProfile, c int64, cmd models.ProductionCommand) (models.ProductionResult, error) {
	var result models.ProductionResult
	tx, e := beginTrackedTx(ctx, r.db, nil, a, "campaign_production.go.Apply")
	if e != nil {
		return result, e
	}
	defer tx.Rollback()
	campaign, e := productionAccess(ctx, tx, a, c, true)
	if e != nil {
		return result, e
	}
	hash := production.Hash(cmd)
	var old string
	e = tx.QueryRowContext(ctx, `SELECT result_id,request_hash FROM production.receipts WHERE campaign_id=$1 AND actor_id=$2 AND request_key=$3`, c, a.ID, cmd.RequestKey).Scan(&result.ID, &old)
	if e == nil {
		if old != hash {
			return result, services.ErrConflict
		}
		result.Replayed = true
		return result, tx.Commit()
	}
	if e != sql.ErrNoRows {
		return result, e
	}
	data := any(cmd)
	var order *models.ProductionOrder
	changed := true
	if cmd.Action == "save" || cmd.Action == "shipping" || cmd.Action == "prepare" {
		d, err := productionSource(ctx, tx, a, c)
		if err != nil {
			return result, err
		}
		if !d.SourceImported {
			return result, productionFailure("Import the production lookup/source archive before editing production.")
		}
		if cmd.AllCurrent {
			if cmd.Action != "shipping" || cmd.ScopeHash != d.ScopeHash {
				return result, services.ErrConflict
			}
			cmd.Lines = nil
			for _, l := range d.Lines {
				if !l.Deleted {
					cmd.Lines = append(cmd.Lines, models.ProductionRef{Key: l.Key, Revision: l.Revision, SourceHash: l.SourceHash})
				}
			}
		} else if len(cmd.Lines) > 250 {
			return result, productionFailure("Select up to 250 placements.")
		}
		lines, err := productionSelected(d, cmd.Lines)
		if err != nil {
			return result, err
		}
		if cmd.Action == "save" || cmd.Action == "shipping" {
			if cmd.Action == "save" && len(lines) != 1 {
				return result, productionFailure("Save one detailed production plan at a time.")
			}
			if cmd.Action == "shipping" && (cmd.ShippingID == 0 && !cmd.Confirm || cmd.ShippingID != 0 && !production.Choice(d.Options, "shipping", cmd.ShippingID)) {
				return result, productionFailure("Choose an active shipping method, or explicitly confirm clearing the selected methods.")
			}
			changes := []map[string]any{}
			for _, l := range lines {
				before := l.Plan
				p := cmd.Plan
				if cmd.Action == "shipping" {
					p = l.Plan
					p.ShippingID = cmd.ShippingID
				}
				if err = production.ValidatePlan(p); err != nil {
					return result, productionFailure(err.Error())
				}
				for _, v := range []struct {
					k  string
					id int64
				}{{"printers", p.PrinterID}, {"materials", p.MaterialID}, {"shipping", p.ShippingID}} {
					if v.id != 0 && !production.Choice(d.Options, v.k, v.id) {
						return result, productionFailure("Choose current active printer, material and shipping references.")
					}
				}
				if production.Hash(before) == production.Hash(p) && (l.Revision == 0 || l.SourceHash == l.PlanSourceHash) {
					continue
				}
				if _, err = tx.ExecContext(ctx, `INSERT INTO production.plans(campaign_id,line_key,revision,source_hash,data,actor_id) VALUES($1,$2,1,$3,$4,$5) ON CONFLICT(campaign_id,line_key) DO UPDATE SET revision=production.plans.revision+1,source_hash=excluded.source_hash,data=excluded.data,actor_id=excluded.actor_id`, c, l.Key, l.SourceHash, productionJSON(p), a.ID); err != nil {
					return result, err
				}
				changes = append(changes, map[string]any{"line": l.Key, "before": before, "after": p})
			}
			data = changes
			changed = len(changes) > 0
		} else {
			if d.LegacyOrderRef != "" && d.LegacyOrderRef != "0" {
				return result, productionFailure("An original printer order is already linked to this campaign. Reconcile its historical order before preparing a new request.")
			}
			keys := []string{}
			for _, l := range lines {
				keys = append(keys, l.Key)
			}
			var overlap bool
			if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM production.orders o CROSS JOIN LATERAL jsonb_array_elements(o.snapshot->'lines') l WHERE o.campaign_id=$1 AND o.state<>'cancelled' AND l->>'key'=ANY($2::text[]))`, c, pq.Array(keys)).Scan(&overlap); err != nil {
				return result, err
			}
			if overlap {
				return result, productionFailure("One of these placements already belongs to a retained production order. Cancel its unsubmitted order before preparing a replacement; reconcile submitted orders with the printer.")
			}
			snapshot := models.ProductionSnapshot{CampaignID: c, Campaign: campaign.DisplayName(), Advertiser: campaign.ClientName, Lines: lines, CapturedAt: time.Now().UTC()}
			for _, l := range lines {
				issues := production.Issues(l, d.Options)
				if len(issues) > 0 {
					return result, productionFailure(l.Key + ": " + strings.Join(issues, "; "))
				}
				if snapshot.PrinterID == 0 {
					snapshot.PrinterID = l.Plan.PrinterID
				}
				if snapshot.PrinterID != l.Plan.PrinterID {
					return result, productionFailure("Prepare one order per printer.")
				}
			}
			snapshot.Printer = production.Label(d.Options, "printers", snapshot.PrinterID)
			snapshot.SalesContactName = campaign.OwnerName
			if e = tx.QueryRowContext(ctx, `SELECT coalesce((SELECT u.data->>'email' FROM legacy.records u JOIN legacy.current_snapshot cs ON cs.snapshot_id=u.snapshot_id WHERE u.source_table='users' AND coalesce(nullif(u.data->>'user_id','')::bigint,u.source_id)=$1 LIMIT 1),'')`, campaign.OwnerID).Scan(&snapshot.SalesContactEmail); e != nil {
				return result, e
			}

			if snapshot.Advertiser == "" {
				return result, productionFailure("The campaign requires an advertiser before production.")
			}
			digest := production.Hash(snapshot)
			e = tx.QueryRowContext(ctx, `INSERT INTO production.orders(campaign_id,actor_id,auth_version,snapshot,digest) VALUES($1,$2,$3,$4,$5) RETURNING id`, c, a.ID, a.AuthVersion, productionJSON(snapshot), digest).Scan(&result.ID)
			if e != nil {
				return result, e
			}
			data = map[string]any{"digest": digest, "line_count": len(lines), "printer": snapshot.Printer}
			order = &models.ProductionOrder{ID: result.ID}
		}
	} else {
		o, err := scanProductionOrder(tx.QueryRowContext(ctx, `SELECT `+productionOrderColumns+` FROM production.orders WHERE campaign_id=$1 AND id=$2 FOR UPDATE`, c, cmd.OrderID))
		if err != nil {
			return result, err
		}
		if o.Revision != cmd.Revision {
			return result, services.ErrConflict
		}
		result.ID = o.ID
		order = &o
		switch cmd.Action {
		case "cancel":
			if o.State != "prepared" {
				return result, services.ErrConflict
			}
			o.State = "cancelled"
		case "close-unplaced":
			if (o.State != "unknown" && o.State != "submitting") || o.ProviderID != "" || o.State == "submitting" && o.UpdatedAt.After(time.Now().Add(-2*time.Minute)) {
				return result, services.ErrConflict
			}
			if !cmd.Confirm || len(strings.TrimSpace(cmd.Reason)) < 20 {
				return result, productionFailure("Confirm with the printer that no order was created or is pending, and record the verification in at least 20 characters.")
			}
			o.State = "cancelled"
		case "submit-start":
			if o.State != "prepared" || !cmd.Confirm {
				return result, services.ErrConflict
			}
			o.State = "submitting"
		case "submit-complete", "acknowledge":
			if o.State != "prepared" && o.State != "submitting" && o.State != "unknown" {
				return result, services.ErrConflict
			}
			if strings.TrimSpace(cmd.ProviderID) == "" || len(cmd.ProviderID) > 120 || strings.ContainsAny(cmd.ProviderID, "\r\n\x00") {
				return result, productionFailure("Enter a valid external printer order reference.")
			}
			if cmd.Action == "acknowledge" && len(strings.TrimSpace(cmd.Reason)) < 5 {
				return result, productionFailure("Describe how the external order was verified (at least five characters).")
			}
			o.State = "submitted"
			o.ProviderID = cmd.ProviderID
		case "submit-unknown":
			if o.State != "submitting" {
				return result, services.ErrConflict
			}
			o.State = "unknown"
		case "report":
			if o.State != "submitted" || cmd.Report == nil {
				return result, services.ErrConflict
			}
			if err = production.ValidateReport(o, *cmd.Report); err != nil {
				return result, productionFailure(err.Error())
			}
			digest := production.Hash(cmd.Report)
			var prior bool
			if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM production.updates WHERE order_id=$1 AND digest=$2)`, o.ID, digest).Scan(&prior); err != nil {
				return result, err
			}
			if prior {
				changed = false
				break
			}
			var latest sql.NullTime
			if err = tx.QueryRowContext(ctx, `SELECT max((report->>'observed_at')::timestamptz) FROM production.updates WHERE order_id=$1`, o.ID).Scan(&latest); err != nil {
				return result, err
			}
			if latest.Valid && !cmd.Report.ObservedAt.After(latest.Time) {
				return result, productionFailure("This report is older than, or conflicts with, the most recent observation. It cannot replace current status.")
			}
			if _, err = tx.ExecContext(ctx, `INSERT INTO production.updates(order_id,actor_id,report,digest) VALUES($1,$2,$3,$4)`, o.ID, a.ID, productionJSON(cmd.Report), digest); err != nil {
				return result, err
			}
		default:
			return result, services.ErrInvalidFilter
		}
		if changed {
			if _, err = tx.ExecContext(ctx, `UPDATE production.orders SET state=$3,provider_id=$4,revision=revision+1,updated_at=clock_timestamp() WHERE campaign_id=$1 AND id=$2`, c, o.ID, o.State, o.ProviderID); err != nil {
				var pg *pq.Error
				if errors.As(err, &pg) && pg.Code == "23505" {
					return result, productionFailure("This printer reference already belongs to another retained order.")
				}
				return result, err
			}
		}
	}
	if changed {
		var oid any
		if order != nil {
			oid = order.ID
		}
		if _, e = tx.ExecContext(ctx, `INSERT INTO production.events(campaign_id,order_id,actor_id,action,data) VALUES($1,$2,$3,$4,$5)`, c, oid, a.ID, cmd.Action, productionJSON(data)); e != nil {
			return result, e
		}
		if _, e = PublishActivity(ctx, tx, models.ActivityDraft{OperationKey: fmt.Sprintf("production:%d:%d:%s", c, a.ID, cmd.RequestKey), EventType: "production_updated", Category: "operations", SubjectType: "proposal", SubjectID: c, CampaignID: c, ActorID: a.ID, Title: "Production " + cmd.Action, Summary: campaign.DisplayName(), Metadata: map[string]any{"productionOrderId": result.ID}}); e != nil {
			return result, e
		}
	}
	if _, e = tx.ExecContext(ctx, `INSERT INTO production.receipts VALUES($1,$2,$3,$4,$5)`, c, a.ID, cmd.RequestKey, hash, result.ID); e != nil {
		return result, e
	}
	return result, tx.Commit()
}
