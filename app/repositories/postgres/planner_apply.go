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
	"gohst/app/services"
	"strconv"
	"time"
)

func (r *Planner) apply(ctx context.Context, a models.StaffProfile, c, id int64, input planner.Command) (planner.Receipt, error) {
	result := planner.Receipt{EntryIDs: []int64{}}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	tx, e := beginTrackedTx(ctx, r.db, &sql.TxOptions{Isolation: sql.LevelRepeatableRead}, a, "planner.Apply")
	if e != nil {
		return result, e
	}
	defer tx.Rollback()
	if _, e = mediaAccess(ctx, tx, a, c, true); e != nil {
		return result, e
	}
	hash := planner.Hash(input)
	var old string
	var stored []byte
	e = tx.QueryRowContext(ctx, `SELECT request_hash,result FROM planner.commands WHERE campaign_id=$1 AND actor_id=$2 AND request_key=$3`, c, a.ID, input.RequestKey).Scan(&old, &stored)
	if e == nil {
		if old != hash {
			return result, services.ErrConflict
		}
		if e = json.Unmarshal(stored, &result); e != nil {
			return result, e
		}
		result.Replayed = true
		return result, tx.Commit()
	}
	if e != sql.ErrNoRows {
		return result, e
	}
	job, e := plannerRun(ctx, tx, c, id)
	if e != nil {
		return result, e
	}
	if job.State != "ready" || job.Archived || job.Fingerprint != input.Fingerprint {
		return result, services.ErrConflict
	}
	var frozen planner.Snapshot
	if e = json.Unmarshal(job.Payload, &frozen); e != nil {
		return result, e
	}
	fresh, e := plannerInput(ctx, tx, a, c, frozen.Criteria)
	if e != nil {
		return result, e
	}
	if fresh.Fingerprint != job.Fingerprint {
		return result, services.ErrConflict
	}
	rows, e := tx.QueryContext(ctx, `SELECT data FROM planner.cards WHERE run_id=$1 ORDER BY rank,board_id`, id)
	if e != nil {
		return result, e
	}
	cards := map[int64]planner.Candidate{}
	for rows.Next() {
		var raw []byte
		var b planner.Candidate
		if e = rows.Scan(&raw); e == nil {
			e = json.Unmarshal(raw, &b)
		}
		if e != nil {
			break
		}
		cards[b.Board.ID] = b
	}
	if e == nil {
		e = rows.Err()
	}
	rows.Close()
	if e != nil {
		return result, e
	}
	wanted := map[int64]bool{}
	for _, bid := range input.BoardIDs {
		card, ok := cards[bid]
		if !ok || !card.Eligible {
			return result, plannerProblem("A chosen board is not an eligible member of this frozen run.")
		}
		wanted[bid] = true
	}
	if input.Action != "remove_invalid" {
		combined := map[int64]bool{}
		for bid := range wanted {
			combined[bid] = true
		}
		if input.Action == "add" {
			for _, entry := range fresh.Current {
				if entry.Status == 1 {
					combined[entry.UnitID] = true
				}
			}
		}
		selection := []planner.Candidate{}
		for bid := range combined {
			b, ok := cards[bid]
			if !ok || !b.Eligible {
				return result, plannerProblem("The current selection includes boards outside this eligible plan. Review Media, move invalid units to Unused, or synchronize a reviewed replacement.")
			}
			for _, entry := range fresh.Current {
				if entry.UnitID != bid {
					continue
				}
				v := mediaValues(entry.Data)
				if !media.ValidMoney(v["vendorQuote"]) || media.Zero(v["vendorQuote"]).Cmp(media.Zero(b.Quote.Rate)) != 0 || media.Zero(v["production"]).Cmp(media.Zero(b.Quote.Production)) != 0 || media.Zero(v["install"]).Cmp(media.Zero(b.Quote.Install)) != 0 || max(1, intValue(v["spots"])) != max(1, b.Quote.Spots) {
					return result, plannerProblem("An existing media entry has different saved vendor pricing or spots. Review its pricing in Media and create a fresh plan before applying.")
				}
			}
			selection = append(selection, b)
		}
		if e = planner.ValidateSelection(frozen.Criteria, selection, input.Action == "synchronize", fresh.RequestedMarkets); e != nil {
			return result, plannerProblem(e.Error())
		}
	}
	byUnit := map[int64][]planner.Entry{}
	for _, entry := range fresh.Current {
		byUnit[entry.UnitID] = append(byUnit[entry.UnitID], entry)
	}
	var line int64
	if e = tx.QueryRowContext(ctx, `SELECT coalesce(max(line_number),0) FROM readmodel.effective_campaign_media WHERE snapshot_id=$2 AND campaign_id=$1`, c, fresh.SourceID).Scan(&line); e != nil {
		return result, e
	}
	reason := fmt.Sprintf("Planner run #%d: %s", id, input.Reason)
	for _, entry := range fresh.Current {
		remove := false
		if input.Action == "synchronize" && entry.Status == 1 && !wanted[entry.UnitID] {
			remove = true
		}
		if input.Action == "remove_invalid" && entry.Status == 1 {
			card, found := cards[entry.UnitID]
			remove = !found || !card.Eligible
		}
		if remove {
			before, err := readMedia(ctx, tx, c, entry.ID)
			if err != nil {
				return result, err
			}
			after := media.Copy(before)
			after.Values["status"] = "2"
			after.Values["leaveOnMap"] = "0"
			_, changed, err := saveMedia(ctx, tx, a, before, after, "planner.remove", reason)
			if err != nil {
				return result, err
			}
			if changed {
				result.Changed++
				result.Removed++
				result.EntryIDs = append(result.EntryIDs, entry.ID)
			}
		}
	}
	if input.Action != "remove_invalid" {
		for _, bid := range input.BoardIDs {
			existing := byUnit[bid]
			if len(existing) > 1 {
				return result, plannerProblem("A chosen board has multiple active associations. Review those Media entries before planning it.")
			}
			if len(existing) == 1 {
				entry := existing[0]
				if entry.Status == 1 {
					continue
				}
				if entry.Status != 2 {
					return result, plannerProblem("A chosen board has an unsupported existing business state. Review it in Media.")
				}
				before, err := readMedia(ctx, tx, c, entry.ID)
				if err != nil {
					return result, err
				}
				after := media.Copy(before)
				after.Values["status"] = "1"
				_, changed, err := saveMedia(ctx, tx, a, before, after, "planner.restore_selection", reason)
				if err != nil {
					return result, err
				}
				if changed {
					result.Restored++
					result.Changed++
					result.EntryIDs = append(result.EntryIDs, entry.ID)
				}
				continue
			}
			b := cards[bid]
			line++
			values := map[string]string{"proposalId": strconv.FormatInt(c, 10), "billboardId": strconv.FormatInt(bid, 10), "status": "1", "rowStatus": "1", "leaveOnMap": "0", "spots": strconv.Itoa(max(1, b.Quote.Spots)), "insertionOrderId": "0", "lineNumber": strconv.FormatInt(line, 10), "selectionOrigin": "planner", "selectionRunId": strconv.FormatInt(id, 10), "selectionEvidence": b.Quote.Origin + ":" + strconv.FormatInt(b.Quote.ID, 10), "selectionFingerprint": b.Fingerprint, "selectionCapturedAt": job.CreatedAt.UTC().Format(time.RFC3339Nano)}
			for _, key := range append(media.MoneyFields, "doaProfit") {
				values[key] = "0"
			}
			values["vendorQuote"] = b.Quote.Rate
			values["production"] = b.Quote.Production
			values["install"] = b.Quote.Install
			q, _ := json.Marshal(b.Quote)
			values["selectionQuote"] = string(q)
			v := models.MediaEntry{Values: values}
			if e = media.Recalculate(&v); e != nil {
				return result, e
			}
			raw, _ := json.Marshal(values)
			var newID int64
			e = tx.QueryRowContext(ctx, `INSERT INTO campaign_media.entries(campaign_id,unit_id,data,updated_by)VALUES($1,$2,$3,$4)RETURNING id`, c, bid, string(raw), a.ID).Scan(&newID)
			if e != nil {
				return result, e
			}
			if _, e = tx.ExecContext(ctx, `INSERT INTO campaign_media.audit(campaign_id,kind,record_id,revision,action,actor_id,reason,before_state,after_state)VALUES($1,'entry',$2,1,'planner.add',$3,$4,'{}',$5)`, c, newID, a.ID, reason, string(raw)); e != nil {
				return result, e
			}
			result.Added++
			result.Changed++
			result.EntryIDs = append(result.EntryIDs, newID)
		}
	}
	beforeIDs := []int64{}
	for _, entry := range fresh.Current {
		if entry.Status == 1 {
			beforeIDs = append(beforeIDs, entry.UnitID)
		}
	}
	var afterIDs pq.Int64Array
	if e = tx.QueryRowContext(ctx, `SELECT coalesce(array_agg(unit_id ORDER BY id),'{}') FROM readmodel.effective_campaign_media WHERE campaign_id=$1 AND snapshot_id=$2 AND row_status=1 AND status=1`, c, fresh.SourceID).Scan(&afterIDs); e != nil {
		return result, e
	}
	raw, _ := json.Marshal(result)
	if _, e = tx.ExecContext(ctx, `INSERT INTO planner.commands(campaign_id,run_id,actor_id,request_key,request_hash,action,reason,result,selected_board_ids,before_board_ids,after_board_ids,input_fingerprint)VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)`, c, id, a.ID, input.RequestKey, hash, input.Action, input.Reason, string(raw), pq.Array(input.BoardIDs), pq.Array(beforeIDs), afterIDs, input.Fingerprint); e != nil {
		return result, e
	}
	return result, tx.Commit()
}
func intValue(v string) int { n, _ := strconv.Atoi(v); return n }
