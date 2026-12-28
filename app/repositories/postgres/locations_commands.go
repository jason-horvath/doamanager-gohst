package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"github.com/lib/pq"
	"gohst/app/finance"
	"gohst/app/locations"
	"gohst/app/models"
	"gohst/app/services"
	"strings"
)

func locationBaseline(ctx context.Context, tx *sql.Tx) error {
	_, e := tx.ExecContext(ctx, `SELECT set_config('record_audit.actor_kind','import',true),set_config('record_audit.actor_id','0',true)`)
	return e
}
func locationPromote(ctx context.Context, tx *sql.Tx, a models.StaffProfile, l int64) error {
	if e := locationBaseline(ctx, tx); e != nil {
		return e
	}
	_, e := tx.ExecContext(ctx, `INSERT INTO locations.lists(id,title,description,scope,client_id,category,origin,automation,is_deleted,revision,points_version,created_at,created_by,updated_at,updated_by,source_snapshot_id,source_data) SELECT id,title,description,scope,client_id,category,origin,automation,is_deleted,revision,points_version,created_at,created_by,updated_at,updated_by,source_snapshot_id,source_data FROM locations.effective_lists WHERE id=$1 ON CONFLICT(id)DO NOTHING`, l)
	if e != nil {
		return e
	}
	return locationRebind(ctx, tx, a, "locations.edit")
}
func locationPromotePoints(ctx context.Context, tx *sql.Tx, a models.StaffProfile, list int64, ids []int64) error {
	if e := locationBaseline(ctx, tx); e != nil {
		return e
	}
	_, e := tx.ExecContext(ctx, `INSERT INTO locations.points(id,list_id,name,number,address,city,state,state_id,postal,country,kind,market_id,latitude,longitude,is_deleted,revision,created_at,created_by,updated_at,updated_by,source_snapshot_id,source_data,identity_key,coordinate_origin) SELECT id,list_id,name,number,address,city,state,state_id,postal,country,kind,market_id,latitude,longitude,is_deleted,revision,created_at,created_by,updated_at,updated_by,source_snapshot_id,source_data,identity_key,coordinate_origin FROM locations.coverage_points WHERE snapshot_id=coalesce((SELECT snapshot_id FROM rfp_coverage.import),0) AND list_id=$1 AND id=ANY($2) ON CONFLICT(id)DO NOTHING`, list, pq.Array(ids))
	if e != nil {
		return e
	}
	return locationRebind(ctx, tx, a, "locations.points.edit")
}
func locationRebind(ctx context.Context, tx *sql.Tx, a models.StaffProfile, operation string) error {
	var campaign string
	if e := tx.QueryRowContext(ctx, `SELECT coalesce(current_setting('record_audit.campaign_id',true),'0')`).Scan(&campaign); e != nil {
		return e
	}
	if e := bindTrackedTx(ctx, tx, a, operation); e != nil {
		return e
	}
	_, e := tx.ExecContext(ctx, `SELECT set_config('record_audit.campaign_id',$1,true)`, campaign)
	return e
}
func locationLink(ctx context.Context, tx *sql.Tx, c, l int64, role, reason string, deleted bool) error {
	var kind string
	if e := tx.QueryRowContext(ctx, `SELECT coalesce(current_setting('record_audit.actor_kind',true),'unattributed')`).Scan(&kind); e != nil {
		return e
	}
	if _, e := tx.ExecContext(ctx, `SELECT set_config('record_audit.actor_kind','import',true)`); e != nil {
		return e
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO locations.campaign_links(campaign_id,list_id,role,is_deleted,revision,reason) SELECT campaign_id,list_id,role,is_deleted,0,'Imported association baseline' FROM locations.effective_links k WHERE k.campaign_id=$1 AND k.list_id=$2 AND k.role=$3 AND NOT EXISTS(SELECT 1 FROM locations.campaign_links n WHERE n.campaign_id=$1 AND n.list_id=$2 AND n.role=$3) ON CONFLICT DO NOTHING`, c, l, role)
	if err != nil {
		return err
	}
	if _, e := tx.ExecContext(ctx, `SELECT set_config('record_audit.actor_kind',$1,true)`, kind); e != nil {
		return e
	}

	_, e := tx.ExecContext(ctx, `INSERT INTO locations.campaign_links(campaign_id,list_id,role,reason,is_deleted) VALUES($1,$2,$3,$4,$5) ON CONFLICT(campaign_id,list_id,role) DO UPDATE SET is_deleted=excluded.is_deleted,reason=excluded.reason WHERE locations.campaign_links.is_deleted IS DISTINCT FROM excluded.is_deleted`, c, l, role, reason, deleted)
	return e
}
func locationReceipt(ctx context.Context, tx *sql.Tx, a models.StaffProfile, c int64, cmd locations.Command) (locations.Result, string, bool, error) {
	digest := finance.Hash([]any{c, cmd})
	var d string
	var raw []byte
	var result locations.Result
	// Actor/key lock serializes concurrent retries before any mutation.
	_, e := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,927))`, fmt.Sprintf("%d/%s", a.ID, cmd.RequestKey))
	if e != nil {
		return result, digest, false, e
	}
	e = tx.QueryRowContext(ctx, `SELECT digest,result FROM locations.receipts WHERE actor_id=$1 AND request_key=$2`, a.ID, cmd.RequestKey).Scan(&d, &raw)
	if e == sql.ErrNoRows {
		return result, digest, false, nil
	}
	if e != nil {
		return result, digest, false, e
	}
	if d != digest {
		return result, digest, false, mediaProblem("This request identifier was already used for a different command")
	}
	e = json.Unmarshal(raw, &result)
	return result, digest, true, e
}
func locationFinish(ctx context.Context, tx *sql.Tx, a models.StaffProfile, cmd locations.Command, digest string, r locations.Result) (locations.Result, error) {
	_, e := tx.ExecContext(ctx, `INSERT INTO locations.receipts(actor_id,request_key,digest,result,campaign_id,list_id,point_id,action,reason)VALUES($1,$2,$3,$4::jsonb,nullif(current_setting('record_audit.campaign_id',true),'')::bigint,$5,$6,$7,$8)`, a.ID, cmd.RequestKey, digest, string(locations.JSON(r)), r.ListID, r.PointID, cmd.Action, cmd.Reason)
	if e != nil {
		return r, e
	}
	return r, tx.Commit()
}
func locationLock(ctx context.Context, tx *sql.Tx, id int64) error {
	_, e := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,928))`, fmt.Sprint(id))
	return e
}
func (r *Locations) Command(ctx context.Context, a models.StaffProfile, c int64, cmd locations.Command) (locations.Result, error) {
	result := locations.Result{ListID: cmd.ListID, ImportID: cmd.ImportID}
	if cmd.Action == "edit_point" {
		result.PointID = cmd.PointID
	}
	tx, e := beginTrackedTx(ctx, r.db, nil, a, "locations."+cmd.Action)
	if e != nil {
		return result, e
	}
	defer tx.Rollback()
	campaign, e := mediaAccess(ctx, tx, a, c, true)
	if e != nil {
		return result, e
	}
	if _, e = tx.ExecContext(ctx, `SELECT set_config('record_audit.campaign_id',$1,true)`, fmt.Sprint(c)); e != nil {
		return result, e
	}
	saved, digest, replay, e := locationReceipt(ctx, tx, a, c, cmd)
	if e != nil {
		return result, e
	}
	if replay {
		return saved, tx.Commit()
	}
	if cmd.Action == "create" {
		if e = validateLocationList(campaign, cmd); e != nil {
			return result, e
		}
		var client any
		if cmd.Scope == "client" {
			client = campaign.ClientID
		}
		if e = tx.QueryRowContext(ctx, `INSERT INTO locations.lists(title,description,scope,client_id,category)VALUES($1,$2,$3,$4,$5)RETURNING id`, strings.TrimSpace(cmd.Title), strings.TrimSpace(cmd.Description), cmd.Scope, client, strings.TrimSpace(cmd.Category)).Scan(&result.ListID); e != nil {
			return result, e
		}
		if cmd.Link {
			if e = locationLink(ctx, tx, c, result.ListID, "target", cmd.Reason, false); e != nil {
				return result, e
			}
		}
		result.Changed = 1
		result.Message = "Location list created"
		return locationFinish(ctx, tx, a, cmd, digest, result)
	}
	if cmd.ListID <= 0 && cmd.Action != "unlink" {
		return result, services.ErrNotFound
	}
	if e = locationLock(ctx, tx, cmd.ListID); e != nil {
		return result, e
	}
	l, e := locationList(ctx, tx, cmd.ListID)
	if e == sql.ErrNoRows && cmd.Action == "unlink" {
		l = locations.List{ID: cmd.ListID, Title: fmt.Sprintf("Missing list reference #%d", cmd.ListID), Scope: "missing", Deleted: true}
		snapshot, err := locationSnapshot(ctx, tx)
		if err != nil {
			return result, err
		}
		l.Proof = locations.ListProof(l, snapshot)
		e = nil
	}
	if e != nil {
		return result, e
	}
	if !locationReadable(ctx, tx, l, campaign) && cmd.Action != "unlink" {
		return result, services.ErrForbidden
	}
	if cmd.Proof == "" || cmd.Proof != l.Proof {
		return result, mediaProblem("This list changed. Refresh and review the current version")
	}
	switch cmd.Action {
	case "link", "unlink":
		if e = locationCheckAssociation(ctx, tx, c, cmd); e != nil {
			return result, e
		}
		if cmd.Role != "target" && cmd.Role != "exclude" {
			return result, services.ErrInvalidFilter
		}
		if cmd.Action == "link" && (l.Deleted || !locationEligible(l, campaign)) {
			return result, mediaProblem("Only active client or shared lists can be linked")
		}
		if e = locationLink(ctx, tx, c, l.ID, cmd.Role, cmd.Reason, cmd.Action == "unlink"); e != nil {
			return result, e
		}
		result.Changed = 1
		result.Message = "Campaign list association updated"
	case "copy":
		if l.Deleted {
			return result, mediaProblem("Restore the list before copying")
		}
		if campaign.ClientID <= 0 {
			return result, mediaProblem("Assign a campaign client before creating a client copy")
		}
		title := strings.TrimSpace(cmd.Title)
		if title == "" {
			title = l.Title + " · client copy"
		}
		if len(title) > 300 {
			return result, mediaProblem("Use a shorter list title")
		}
		if e = tx.QueryRowContext(ctx, `INSERT INTO locations.lists(title,description,scope,client_id,category,origin)VALUES($1,$2,'client',$3,$4,'copy')RETURNING id`, title, l.Description, campaign.ClientID, l.Category).Scan(&result.ListID); e != nil {
			return result, e
		}
		var n int
		if e = tx.QueryRowContext(ctx, `SELECT count(*) FROM locations.coverage_points WHERE snapshot_id=coalesce((SELECT snapshot_id FROM rfp_coverage.import),0) AND list_id=$1 AND NOT is_deleted`, l.ID).Scan(&n); e != nil {
			return result, e
		}
		if n > 100000 {
			return result, mediaProblem("This list exceeds the 100,000-location copy limit")
		}
		_, e = tx.ExecContext(ctx, `INSERT INTO locations.points(list_id,name,number,address,city,state,state_id,postal,country,kind,market_id,latitude,longitude,identity_key,coordinate_origin,geocode_id)SELECT $2,name,number,address,city,state,state_id,postal,country,kind,market_id,latitude,longitude,identity_key,'copied',geocode_id FROM locations.coverage_points WHERE snapshot_id=coalesce((SELECT snapshot_id FROM rfp_coverage.import),0) AND list_id=$1 AND NOT is_deleted`, l.ID, result.ListID)
		if e != nil {
			return result, e
		}
		if cmd.Link {
			if e = locationLink(ctx, tx, c, result.ListID, "target", cmd.Reason, false); e != nil {
				return result, e
			}
		}
		if cmd.ReplaceLink {
			check := cmd
			check.Role = "target"
			if e = locationCheckAssociation(ctx, tx, c, check); e != nil {
				return result, e
			}
			if e = locationLink(ctx, tx, c, l.ID, "target", cmd.Reason, true); e != nil {
				return result, e
			}
		}
		result.Changed = n + 1
		result.Message = "Independent client copy created with active locations"
	default:
		if e = locationRequire(l, campaign, cmd); e != nil {
			return result, e
		}
		if e = locationPromote(ctx, tx, a, l.ID); e != nil {
			return result, e
		}
		switch cmd.Action {
		case "edit":
			if e = validateLocationList(campaign, cmd); e != nil {
				return result, e
			}
			var client any
			if cmd.Scope == "client" {
				client = campaign.ClientID
			}
			if cmd.Scope == "client" {
				var incompatible bool
				e = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM locations.effective_links k JOIN campaign.briefs b ON b.campaign_id=k.campaign_id LEFT JOIN readmodel.effective_campaigns p ON p.id=b.campaign_id AND p.snapshot_id=(SELECT snapshot_id FROM legacy.current_snapshot) WHERE k.list_id=$1 AND NOT k.is_deleted AND coalesce((b.content->>'clientId')::bigint,p.client_id,0)<>$2)`, l.ID, campaign.ClientID).Scan(&incompatible)
				if e != nil {
					return result, e
				}
				if incompatible {
					return result, mediaProblem("Other clients use this list. Keep it shared or create a client copy")
				}
			}
			_, e = tx.ExecContext(ctx, `UPDATE locations.lists SET title=$2,description=$3,scope=$4,client_id=$5,category=$6 WHERE id=$1`, l.ID, strings.TrimSpace(cmd.Title), strings.TrimSpace(cmd.Description), cmd.Scope, client, strings.TrimSpace(cmd.Category))
			result.Message = "List details updated"
			result.Changed = 1
		case "archive", "restore":
			_, e = tx.ExecContext(ctx, `UPDATE locations.lists SET is_deleted=$2 WHERE id=$1 AND is_deleted IS DISTINCT FROM $2`, l.ID, cmd.Action == "archive")
			result.Message = "List status updated; locations and campaign associations retained"
			result.Changed = 1
		case "add_point", "edit_point":
			if l.Deleted {
				return result, mediaProblem("Restore this list before changing locations")
			}
			p, issues := locations.NormalizePoint(cmd.Point)
			if len(issues) > 0 {
				return result, mediaProblem(strings.Join(issues, "; "))
			}
			if e = locationResolveState(ctx, tx, &p); e != nil {
				return result, e
			}
			p.ListID = l.ID
			key, err := locationIdentity(ctx, tx, p)
			if err != nil {
				return result, err
			}
			var duplicates int
			excludedID := int64(0)
			if cmd.Action == "edit_point" {
				excludedID = cmd.PointID
			}
			e = tx.QueryRowContext(ctx, `SELECT count(*) FROM locations.coverage_points WHERE snapshot_id=coalesce((SELECT snapshot_id FROM rfp_coverage.import),0) AND list_id=$1 AND NOT is_deleted AND identity_key=$2 AND id<>$3`, l.ID, key, excludedID).Scan(&duplicates)
			if e != nil {
				return result, e
			}
			if duplicates > 0 && !cmd.DuplicateAck {
				return result, mediaProblem("A location with this identity already exists. Review duplicates or explicitly keep this separate record")
			}
			args := append([]any{l.ID}, locationInput(p)...)
			args = append(args, key)
			if cmd.Action == "add_point" {
				e = tx.QueryRowContext(ctx, `INSERT INTO locations.points(list_id,name,number,address,city,state,state_id,postal,country,kind,market_id,latitude,longitude,identity_key)VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14)RETURNING id`, args...).Scan(&result.PointID)
			} else {
				old, err := locationPoint(ctx, tx, l.ID, cmd.PointID)
				if err != nil {
					return result, err
				}
				if cmd.PointProof != old.Proof || old.Deleted {
					return result, mediaProblem("Location changed or was archived; refresh before editing")
				}
				if e = locationPromotePoints(ctx, tx, a, l.ID, []int64{old.ID}); e != nil {
					return result, e
				}
				args[0] = old.ID
				origin := "manual"
				var geocodeID *int64
				if locations.SameCoordinateBasis(old, p) {
					origin = old.CoordinateOrigin
					geocodeID = old.GeocodeID
				}
				args = append(args, origin, geocodeID)
				_, e = tx.ExecContext(ctx, `UPDATE locations.points SET name=$2,number=$3,address=$4,city=$5,state=$6,state_id=$7,postal=$8,country=$9,kind=$10,market_id=$11,latitude=$12,longitude=$13,identity_key=$14,coordinate_origin=$15,geocode_id=$16 WHERE id=$1`, args...)
			}
			result.Changed = 1
			result.Message = "Location saved"
		case "archive_points", "restore_points":
			if len(cmd.Selection) == 0 {
				return result, mediaProblem("Select locations to update")
			}
			ids := []int64{}
			proofs := map[int64]string{}
			for _, s := range cmd.Selection {
				if _, ok := proofs[s.ID]; ok {
					return result, services.ErrInvalidFilter
				}
				ids = append(ids, s.ID)
				proofs[s.ID] = s.Proof
			}
			var snapshot int64
			snapshot, e = locationSnapshot(ctx, tx)
			if e != nil {
				return result, e
			}

			rows, err := tx.QueryContext(ctx, `SELECT `+locationPointJSON+` FROM locations.coverage_points p WHERE snapshot_id=coalesce((SELECT snapshot_id FROM rfp_coverage.import),0) AND list_id=$1 AND id=ANY($2)`, l.ID, pq.Array(ids))
			if err != nil {
				return result, err
			}
			n := 0
			for rows.Next() {
				var raw []byte
				var p locations.Point
				if e = rows.Scan(&raw); e != nil {
					break
				}
				if e = json.Unmarshal(raw, &p); e != nil {
					break
				}
				if proofs[p.ID] != locations.PointProof(p, snapshot) {
					e = mediaProblem("A selected location changed. Refresh and review the selection")
					break
				}
				n++
			}
			if e == nil {
				e = rows.Err()
			}
			rows.Close()
			if e != nil {
				return result, e
			}
			if n != len(ids) {
				return result, services.ErrNotFound
			}
			if e = locationPromotePoints(ctx, tx, a, l.ID, ids); e != nil {
				return result, e
			}
			res, err := tx.ExecContext(ctx, `UPDATE locations.points SET is_deleted=$2 WHERE list_id=$1 AND id=ANY($3) AND is_deleted IS DISTINCT FROM $2`, l.ID, cmd.Action == "archive_points", pq.Array(ids))
			e = err
			if e == nil {
				n, _ := res.RowsAffected()
				result.Changed = int(n)
			}
			result.Message = "Selected location statuses updated"
		case "review_import", "apply_import", "cancel_import":
			result, e = r.locationImportCommand(ctx, tx, a, c, l, cmd)
		default:
			return result, services.ErrInvalidFilter
		}
		if e != nil {
			return result, e
		}
		if result.Changed > 0 && (cmd.Action == "add_point" || cmd.Action == "edit_point" || cmd.Action == "archive_points" || cmd.Action == "restore_points" || cmd.Action == "apply_import") {
			_, e = tx.ExecContext(ctx, `UPDATE locations.lists SET points_version=points_version+1 WHERE id=$1`, l.ID)
			if e != nil {
				return result, e
			}
		}
	}
	return locationFinish(ctx, tx, a, cmd, digest, result)
}
func validateLocationList(c models.Campaign, cmd locations.Command) error {
	if strings.TrimSpace(cmd.Title) == "" || len(cmd.Title) > 300 || len(cmd.Description) > 4000 || len(cmd.Category) > 100 || !oneOfLocation(cmd.Scope, "client", "shared") {
		return mediaProblem("Supply a title, client/shared scope and reasonably sized description/category")
	}
	if cmd.Scope == "client" && c.ClientID <= 0 {
		return mediaProblem("Assign a campaign client before creating a client-owned list")
	}
	if cmd.Scope == "shared" && !cmd.SharedAck {
		return mediaProblem("Confirm the shared library scope")
	}
	return nil
}
func oneOfLocation(s string, values ...string) bool {
	for _, v := range values {
		if s == v {
			return true
		}
	}
	return false
}
