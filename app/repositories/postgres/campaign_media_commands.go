package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"gohst/app/media"
	"gohst/app/models"
	"gohst/app/services"
	"sort"
	"strconv"
	"time"
)

func mediaPatch(raw []byte, values map[string]string) ([]byte, bool, error) {
	var data map[string]json.RawMessage
	if e := json.Unmarshal(raw, &data); e != nil {
		return nil, false, e
	}
	old := mediaValues(raw)
	changed := false
	for k, v := range values {
		equal := old[k] == v
		if !equal && media.ValidMoney(old[k]) && media.ValidMoney(v) {
			equal = media.Zero(old[k]).Cmp(media.Zero(v)) == 0
		}
		if equal {
			continue
		}
		changed = true
		data[k], _ = json.Marshal(v)
	}
	after, e := json.Marshal(data)
	return after, changed, e
}
func saveMedia(ctx context.Context, tx *sql.Tx, a models.StaffProfile, before, after models.MediaEntry, action, reason string) (int64, bool, error) {
	values := map[string]string{}
	for _, key := range append([]string{"status", "rowStatus", "leaveOnMap", "spots", "lineNumber", "selectionOrigin", "selectionEvidence", "selectionFingerprint"}, append(media.MoneyFields, "doaProfit")...) {
		if v, ok := after.Values[key]; ok {
			values[key] = v
		}
	}
	raw, changed, e := mediaPatch(before.Data, values)
	if e != nil || !changed {
		return before.ID, changed, e
	}
	if before.Revision == 0 {
		_, e = tx.ExecContext(ctx, `INSERT INTO campaign_media.entries(id,campaign_id,unit_id,source_snapshot_id,source_data,data,revision,updated_by) VALUES($1,$2,$3,$4,$5,$6,1,$7)`, before.ID, before.CampaignID, before.UnitID, before.SourceSnapshot, string(before.SourceData), string(raw), a.ID)
	} else {
		var result sql.Result
		result, e = tx.ExecContext(ctx, `UPDATE campaign_media.entries SET data=$3,revision=revision+1,updated_by=$4,updated_at=clock_timestamp() WHERE campaign_id=$1 AND id=$2 AND revision=$5`, before.CampaignID, before.ID, string(raw), a.ID, before.Revision)
		if e == nil {
			n, _ := result.RowsAffected()
			if n != 1 {
				return before.ID, false, services.ErrConflict
			}
		}
	}
	if e != nil {
		return before.ID, false, e
	}
	_, e = tx.ExecContext(ctx, `INSERT INTO campaign_media.audit(campaign_id,kind,record_id,revision,action,actor_id,reason,before_state,after_state) VALUES($1,'entry',$2,$3,$4,$5,$6,$7,$8)`, before.CampaignID, before.ID, before.Revision+1, action, a.ID, reason, string(before.Data), string(raw))
	return before.ID, true, e
}
func (r *CampaignMedia) Apply(ctx context.Context, a models.StaffProfile, c int64, cmd models.MediaCommand) (models.MediaResult, error) {
	result := models.MediaResult{IDs: []int64{}}
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	tx, e := beginTrackedTx(ctx, r.db, nil, a, "campaign_media_commands.go.Apply")
	if e != nil {
		return result, e
	}
	defer tx.Rollback()
	if _, e = tx.ExecContext(ctx, `SET LOCAL jit=off`); e != nil {
		return result, e
	}
	// The same campaign command lock serializes selection with flight creation,
	// matching, contract preparation and other commercial mutations.
	p, e := mediaAccess(ctx, tx, a, c, true)
	if e != nil {
		return result, e
	}
	var sourceSnapshot int64
	if e = tx.QueryRowContext(ctx, `SELECT snapshot_id FROM legacy.current_snapshot FOR SHARE`).Scan(&sourceSnapshot); e != nil {
		return result, e
	}
	fingerprint := mediaHash(cmd)
	var stored string
	var receipt []byte
	e = tx.QueryRowContext(ctx, `SELECT fingerprint,result FROM campaign_media.receipts WHERE actor_id=$1 AND campaign_id=$2 AND request_key=$3`, a.ID, c, cmd.RequestKey).Scan(&stored, &receipt)
	if e == nil {
		if stored != fingerprint {
			return result, services.ErrConflict
		}
		if e = json.Unmarshal(receipt, &result); e != nil {
			return result, e
		}
		result.Replayed = true
		return result, tx.Commit()
	}
	if e != sql.ErrNoRows {
		return result, e
	}
	switch cmd.Action {
	case "add":
		candidates, _, err := readCandidates(ctx, tx, p, models.MediaQuery{Source: cmd.Source, Page: 1, PageSize: 250, Sort: "unit"}, mediaChoiceIDs(cmd.Choices))
		if err != nil {
			return result, err
		}
		byID := map[int64]models.MediaCandidate{}
		for _, v := range candidates {
			byID[v.Board.ID] = v
		}
		var line int64
		if e = tx.QueryRowContext(ctx, `SELECT coalesce(max(line_number),0) FROM readmodel.effective_campaign_media m JOIN legacy.current_snapshot cs ON cs.snapshot_id=m.snapshot_id WHERE m.campaign_id=$1`, c).Scan(&line); e != nil {
			return result, e
		}
		for _, choice := range cmd.Choices {
			v, found := byID[choice.ID]
			if !found {
				return result, mediaProblem("A chosen board is no longer active or has no current available quote.")
			}
			if choice.Fingerprint == "" || choice.Fingerprint != v.Fingerprint {
				return result, services.ErrConflict
			}
			if len(v.Existing) > 0 {
				return result, mediaProblem("A chosen board already has a current association. Restore its Removed entry rather than creating a duplicate.")
			}
			if v.Excluded {
				return result, mediaProblem("A chosen board is excluded from this campaign. Remove the exclusion before selecting it.")
			}
			values := map[string]string{"proposalId": strconv.FormatInt(c, 10), "billboardId": strconv.FormatInt(v.Board.ID, 10), "status": "1", "rowStatus": "1", "spots": "1", "leaveOnMap": "0", "insertionOrderId": "0"}
			for _, key := range append(media.MoneyFields, "doaProfit") {
				values[key] = "0"
			}
			values["selectionOrigin"] = cmd.Source
			values["selectionFingerprint"] = v.Fingerprint
			if cmd.UseHistory && v.HistoricRate != "" {
				values["clientRate"] = v.HistoricRate
				values["pricingHistoryEntry"] = strconv.FormatInt(v.HistoricEntry, 10)
				values["pricingHistoryCampaign"] = strconv.FormatInt(v.HistoricCampaign, 10)
				values["pricingHistoryScope"] = v.HistoricScope
			}
			if cmd.Source == "responses" {
				values["vendorQuote"] = v.Quote.Rate
				values["install"] = v.Quote.Install
				values["production"] = v.Quote.Production
				values["spots"] = strconv.Itoa(max(1, v.Quote.Spots))
				values["selectionEvidence"] = v.Quote.Origin + ":" + strconv.FormatInt(v.Quote.ID, 10)
				quoteBytes, _ := json.Marshal(v.Quote)
				values["selectionQuote"] = string(quoteBytes)
				values["selectionCapturedAt"] = time.Now().UTC().Format(time.RFC3339Nano)
			}
			line++
			values["lineNumber"] = strconv.FormatInt(line, 10)
			entry := models.MediaEntry{Values: values}
			media.Recalculate(&entry)
			raw, _ := json.Marshal(entry.Values)
			var id int64
			if e = tx.QueryRowContext(ctx, `INSERT INTO campaign_media.entries(campaign_id,unit_id,data,updated_by) VALUES($1,$2,$3,$4) RETURNING id`, c, v.Board.ID, string(raw), a.ID).Scan(&id); e != nil {
				return result, e
			}
			if _, e = tx.ExecContext(ctx, `INSERT INTO campaign_media.audit(campaign_id,kind,record_id,revision,action,actor_id,reason,before_state,after_state) VALUES($1,'entry',$2,1,'added',$3,$4,'{}',$5)`, c, id, a.ID, cmd.Reason, string(raw)); e != nil {
				return result, e
			}
			result.IDs = append(result.IDs, id)
			result.Changed++
		}
	case "price", "update":
		preview, err := mediaPreview(ctx, tx, a, c, cmd)
		if err != nil {
			return result, err
		}
		for _, v := range preview.Rows {
			id, changed, err := saveMedia(ctx, tx, a, v.Before, v.After, cmd.Action, cmd.Reason)
			if err != nil {
				return result, err
			}
			result.IDs = append(result.IDs, id)
			if changed {
				result.Changed++
			}
		}
	case "remove", "select", "delete", "restore":
		for _, choice := range cmd.Choices {
			before, err := readMedia(ctx, tx, c, choice.ID)
			if err != nil {
				return result, err
			}
			if before.Revision != choice.Revision {
				return result, services.ErrConflict
			}
			after := media.Copy(before)
			switch cmd.Action {
			case "remove":
				if before.Value("rowStatus") != "1" {
					return result, services.ErrDeleted
				}
				after.Values["status"] = "2"
				if cmd.LeaveOnMap != nil {
					after.Values["leaveOnMap"] = strconv.FormatBool(*cmd.LeaveOnMap)
					if *cmd.LeaveOnMap {
						after.Values["leaveOnMap"] = "1"
					} else {
						after.Values["leaveOnMap"] = "0"
					}
				}
			case "select":
				if before.Value("rowStatus") != "1" {
					return result, services.ErrDeleted
				}
				board, err := readMediaBoard(ctx, tx, before.UnitID)
				if err != nil || !board.Active {
					return result, mediaProblem("Restore active inventory before selecting this entry.")
				}
				var excluded bool
				if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM readmodel.effective_campaign_blacklist x JOIN legacy.current_snapshot cs ON cs.snapshot_id=x.snapshot_id WHERE x.campaign_id=$1 AND x.unit_id=$2)`, c, before.UnitID).Scan(&excluded); err != nil {
					return result, err
				}
				if excluded {
					return result, mediaProblem("Remove this board's exclusion before selecting it.")
				}
				after.Values["status"] = "1"
			case "delete":
				after.Values["rowStatus"] = "0"
			case "restore":
				after.Values["rowStatus"] = "1"
			}
			id, changed, err := saveMedia(ctx, tx, a, before, after, cmd.Action, cmd.Reason)
			if err != nil {
				return result, err
			}
			result.IDs = append(result.IDs, id)
			if changed {
				result.Changed++
			}
		}
	case "exclude", "unexclude":
		ids, count, err := mediaExclusions(ctx, tx, a, p, sourceSnapshot, cmd)
		if err != nil {
			return result, err
		}
		result.IDs = ids
		result.Changed = count
	}
	raw, _ := json.Marshal(result)
	if _, e = tx.ExecContext(ctx, `INSERT INTO campaign_media.receipts(actor_id,campaign_id,request_key,fingerprint,result) VALUES($1,$2,$3,$4,$5)`, a.ID, c, cmd.RequestKey, fingerprint, string(raw)); e != nil {
		return result, e
	}
	if result.Changed > 0 {
		if _, e = PublishActivity(ctx, tx, models.ActivityDraft{OperationKey: fmt.Sprintf("campaign-media:%d:%d:%s", c, a.ID, cmd.RequestKey), EventType: "campaign_media_changed", Category: "sales", SubjectType: "proposal", SubjectID: c, CampaignID: c, ActorID: a.ID, Title: "Campaign media updated", Summary: fmt.Sprintf("%s · %d entries · %s", p.DisplayName(), result.Changed, cmd.Action), Metadata: map[string]any{"mediaAction": cmd.Action, "mediaEntryIds": result.IDs}}); e != nil {
			return result, e
		}
	}
	return result, tx.Commit()
}
func mediaExclusions(ctx context.Context, tx *sql.Tx, a models.StaffProfile, p models.Campaign, snapshot int64, cmd models.MediaCommand) ([]int64, int, error) {
	ids := []int64{}
	count := 0
	choices := append([]models.MediaChoice{}, cmd.Choices...)
	sort.Slice(choices, func(i, j int) bool { return choices[i].ID < choices[j].ID })
	for _, choice := range choices {
		if cmd.Action == "exclude" {
			board, e := readMediaBoard(ctx, tx, choice.ID)
			if e != nil {
				return ids, count, e
			}
			if !board.Found {
				return ids, count, services.ErrNotFound
			}
			var exists bool
			if e = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM readmodel.effective_campaign_blacklist x JOIN legacy.current_snapshot cs ON cs.snapshot_id=x.snapshot_id WHERE x.campaign_id=$1 AND x.unit_id=$2)`, p.ID, choice.ID).Scan(&exists); e != nil {
				return ids, count, e
			}
			if exists {
				continue
			}
			raw, _ := json.Marshal(map[string]any{"proposalId": p.ID, "billboardId": choice.ID})
			var id int64
			if e = tx.QueryRowContext(ctx, `INSERT INTO campaign_media.exclusions(campaign_id,unit_id,data,updated_by) VALUES($1,$2,$3,$4) RETURNING id`, p.ID, choice.ID, string(raw), a.ID).Scan(&id); e != nil {
				return ids, count, e
			}
			if _, e = tx.ExecContext(ctx, `INSERT INTO campaign_media.audit(campaign_id,kind,record_id,revision,action,actor_id,reason,before_state,after_state) VALUES($1,'exclusion',$2,1,'excluded',$3,$4,'{}',$5)`, p.ID, id, a.ID, cmd.Reason, string(raw)); e != nil {
				return ids, count, e
			}
			ids = append(ids, id)
			count++
		} else {
			var raw, original []byte
			var unit, revision int64
			var overlay, deleted bool
			e := tx.QueryRowContext(ctx, `SELECT x.unit_id,coalesce(n.revision,0),coalesce(n.data,r.data),CASE WHEN n.id IS NULL THEN r.data ELSE n.source_data END,n.id IS NOT NULL,coalesce(n.is_deleted,false) FROM readmodel.effective_campaign_blacklist x JOIN legacy.current_snapshot cs ON cs.snapshot_id=x.snapshot_id LEFT JOIN campaign_media.exclusions n ON n.id=x.id LEFT JOIN legacy.records r ON r.snapshot_id=x.snapshot_id AND r.source_table='proposal_billboard_blacklist' AND r.source_id=x.id WHERE x.campaign_id=$1 AND x.id=$2`, p.ID, choice.ID).Scan(&unit, &revision, &raw, &original, &overlay, &deleted)
			if e != nil {
				return ids, count, e
			}
			if revision != choice.Revision {
				return ids, count, services.ErrConflict
			}
			if deleted {
				continue
			}
			if overlay {
				_, e = tx.ExecContext(ctx, `UPDATE campaign_media.exclusions SET is_deleted=true,revision=revision+1,updated_by=$3,updated_at=clock_timestamp() WHERE campaign_id=$1 AND id=$2`, p.ID, choice.ID, a.ID)
			} else {
				_, e = tx.ExecContext(ctx, `INSERT INTO campaign_media.exclusions(id,campaign_id,unit_id,source_snapshot_id,source_data,data,is_deleted,updated_by) VALUES($1,$2,$3,$4,$5,$5,true,$6)`, choice.ID, p.ID, unit, snapshot, string(original), a.ID)
			}
			if e != nil {
				return ids, count, e
			}
			after, _ := json.Marshal(map[string]any{"data": json.RawMessage(raw), "excluded": false})
			if _, e = tx.ExecContext(ctx, `INSERT INTO campaign_media.audit(campaign_id,kind,record_id,revision,action,actor_id,reason,before_state,after_state) VALUES($1,'exclusion',$2,$3,'unexcluded',$4,$5,$6,$7)`, p.ID, choice.ID, revision+1, a.ID, cmd.Reason, string(raw), string(after)); e != nil {
				return ids, count, e
			}
			ids = append(ids, choice.ID)
			count++
		}
	}
	return ids, count, nil
}
