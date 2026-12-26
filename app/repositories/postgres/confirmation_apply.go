package postgres

import (
	"context"
	"database/sql"
	"github.com/lib/pq"
	"gohst/app/confirmation"
	"gohst/app/models"
	"gohst/app/services"
	"time"
)

func confirmationPublish(ctx context.Context, tx *sql.Tx, a models.StaffProfile, label string, c, v int64, cmd confirmation.Command, rows []confirmation.Row) (int64, error) {
	var id int64
	e := tx.QueryRowContext(ctx, `INSERT INTO confirmation.requests(campaign_id,company_id,kind,action,reason,message,response_due,hold_until,actor_id,actor_label)VALUES($1,$2,$3,$4,$5,$6,$7::timestamp,nullif($8,'')::date,$9,$10)RETURNING id`, c, v, cmd.Kind, cmd.Action, cmd.Reason, cmd.Message, cmd.ResponseDue, cmd.HoldUntil, a.ID, label).Scan(&id)
	if e != nil {
		return id, e
	}
	items := []map[string]any{}
	for _, row := range rows {
		items = append(items, map[string]any{"id": row.Question.TargetID, "unit_id": row.Question.UnitID, "generation": row.Generation + 1, "question": row.Question})
	}
	if _, e = tx.ExecContext(ctx, `INSERT INTO confirmation.items(request_id,target_id,generation,question)SELECT $1,id,generation,question FROM jsonb_to_recordset($2)AS x(id bigint,generation integer,question jsonb)`, id, confirmationJSON(items)); e != nil {
		return id, e
	}
	if _, e = tx.ExecContext(ctx, `INSERT INTO confirmation.targets(campaign_id,company_id,kind,target_id,unit_id,generation,request_id,state)SELECT $1,$2,$3,id,unit_id,generation,$4,'pending'FROM jsonb_to_recordset($5)AS x(id bigint,unit_id bigint,generation integer)ON CONFLICT(campaign_id,kind,target_id)DO UPDATE SET company_id=excluded.company_id,unit_id=excluded.unit_id,generation=excluded.generation,request_id=excluded.request_id,state='pending',response='{}',answered_by=NULL,answered_contact=NULL,answered_at=NULL,revision=confirmation.targets.revision+1`, c, v, cmd.Kind, id, confirmationJSON(items)); e != nil {
		return id, e
	}
	if len(cmd.Contacts) > 0 {
		path := "/portal/companies/" + confirmationID(v) + "/campaigns/" + confirmationID(c) + "/confirmations?kind=" + cmd.Kind
		if _, e = tx.ExecContext(ctx, `INSERT INTO confirmation.outbox(request_id,campaign_id,company_id,contact_id,email,name,subject,payload)SELECT $1,$9,$10,id,email,concat_ws(' ',first_name,last_name),$3,jsonb_build_object('portal_path',$4::text,'request_id',$1::bigint,'message',$5::text,'rows',$6::jsonb,'response_due',$7::text,'hold_until',$8::text)FROM crm.contacts WHERE id=ANY($2)`, id, pq.Array(cmd.Contacts), confirmation.NoticeSubject(cmd.Kind, cmd.Subject), path, cmd.Message, confirmationJSON(items), cmd.ResponseDue, cmd.HoldUntil, c, v); e != nil {
			return id, e
		}
	}
	return id, nil
}
func confirmationRespond(ctx context.Context, tx *sql.Tx, a models.StaffProfile, label string, contact, c, v int64, cmd confirmation.Command, rows []confirmation.Row, answers map[int64]confirmation.Answer) error {
	payload := []map[string]any{}
	for _, row := range rows {
		payload = append(payload, map[string]any{"id": row.Question.TargetID, "request_id": row.RequestID, "generation": row.Generation, "revision": row.Revision, "state": answers[row.Question.TargetID].State, "answer": answers[row.Question.TargetID]})
	}
	raw := confirmationJSON(payload)
	if _, e := tx.ExecContext(ctx, `INSERT INTO confirmation.responses(request_id,target_id,generation,actor_id,actor_label,contact_id,spec_document_id,spec_file_id,answer)SELECT request_id,id,generation,$2,$3,$4,nullif((answer->>'spec_document_id')::bigint,0),nullif((answer->>'spec_file_id')::bigint,0),answer FROM jsonb_to_recordset($1)AS x(id bigint,request_id bigint,generation integer,answer jsonb)`, raw, a.ID, label, contact); e != nil {
		return e
	}
	var count int
	e := tx.QueryRowContext(ctx, `WITH changed AS(UPDATE confirmation.targets t SET state=x.state,response=x.answer,answered_by=$2,answered_contact=$3,answered_at=clock_timestamp(),revision=t.revision+1 FROM jsonb_to_recordset($1)AS x(id bigint,generation integer,revision bigint,state text,answer jsonb)WHERE t.campaign_id=$4 AND t.company_id=$5 AND t.kind=$6 AND t.target_id=x.id AND t.generation=x.generation AND t.revision=x.revision RETURNING 1)SELECT count(*)FROM changed`, raw, a.ID, contact, c, v, cmd.Kind).Scan(&count)
	if e == nil && count != len(rows) {
		return services.ErrConflict
	}
	return e
}
func confirmationWithdrawLegacy(ctx context.Context, tx *sql.Tx, a models.StaffProfile, label string, c, v int64, cmd confirmation.Command, rows []confirmation.Row) error {
	legacy := []confirmation.Row{}
	for _, row := range rows {
		if row.RequestID == 0 {
			legacy = append(legacy, row)
		}
	}
	if len(legacy) == 0 {
		return nil
	}
	baseline := cmd
	baseline.Action = "reset"
	baseline.Message = "Historical response baseline retained during withdrawal"
	baseline.Contacts = nil
	baseline.ResponseDue = time.Now().In(confirmationLocation()).Format("2006-01-02 15:04:05")
	baseline.HoldUntil = time.Now().In(confirmationLocation()).Format("2006-01-02")
	id, e := confirmationPublish(ctx, tx, a, label, c, v, baseline, legacy)
	if e != nil {
		return e
	}
	_, e = tx.ExecContext(ctx, `UPDATE confirmation.targets SET state='withdrawn',revision=revision+1 WHERE request_id=$1`, id)
	return e
}
func confirmationApplyFlightState(ctx context.Context, tx *sql.Tx, a models.StaffProfile, c int64, cmd confirmation.Command, rows []confirmation.Row, answers map[int64]confirmation.Answer) error {
	payload := []map[string]any{}
	for _, row := range rows {
		patch := map[string]any{"onHold": 0, "holdReason": "", "primaryHoldExpiresAt": nil}
		if cmd.Action == "respond" || cmd.Action == "details" {
			answer := answers[row.Question.TargetID]
			status := map[string]int{"accepted": 1, "declined": 2, "backup": 3}[answer.State]
			patch["onHold"] = status
			patch["holdReason"] = answer.Reason
			if answer.BackupUntil != "" {
				patch["primaryHoldExpiresAt"] = answer.BackupUntil
			}
			if answer.State == "accepted" || answer.State == "backup" {
				patch["holdProductionDetails"] = answer
			}
		}
		payload = append(payload, map[string]any{"id": row.Question.TargetID, "patch": patch})
	}
	_, e := tx.ExecContext(ctx, `WITH input AS(SELECT * FROM jsonb_to_recordset($1)AS x(id bigint,patch jsonb)),old AS MATERIALIZED(SELECT f.id,f.data before,x.patch FROM flights.records f JOIN input x ON x.id=f.id WHERE f.campaign_id=$2 AND f.kind='assignment'AND NOT f.is_deleted AND f.data IS DISTINCT FROM f.data||x.patch),changed AS(UPDATE flights.records f SET data=f.data||old.patch,revision=f.revision+1,updated_by=$3,updated_at=clock_timestamp()FROM old WHERE f.kind='assignment'AND f.id=old.id AND f.campaign_id=$2 RETURNING f.id,f.data,f.revision,old.before)INSERT INTO flights.audit(campaign_id,kind,record_id,revision,action,actor_id,before_state,after_state)SELECT $2,'assignment',id,revision,$4,$3,jsonb_build_object('data',before,'deleted',false),jsonb_build_object('data',data,'deleted',false) FROM changed`, confirmationJSON(payload), c, a.ID, "hold_"+cmd.Action)
	return e
}
