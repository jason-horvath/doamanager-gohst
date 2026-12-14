package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/lib/pq"
	"gohst/app/models"
	"gohst/app/services"
	"strings"
)

type Audit struct{ db *sql.DB }

func NewAudit(db *sql.DB) *Audit { return &Audit{db} }
func (r *Audit) policies(ctx context.Context) ([]models.AuditPolicy, error) {
	rows, e := r.db.QueryContext(ctx, `SELECT relation,kind,soft_mode,physical_metadata,allow_remove,to_json(key_columns),enabled_at FROM record_audit.policies ORDER BY relation`)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := []models.AuditPolicy{}
	for rows.Next() {
		var p models.AuditPolicy
		var keys []byte
		if e = rows.Scan(&p.Relation, &p.Kind, &p.SoftMode, &p.PhysicalMetadata, &p.AllowRemove, &keys, &p.EnabledAt); e != nil {
			return nil, e
		}
		if e = json.Unmarshal(keys, &p.Keys); e != nil {
			return nil, e
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

const auditEventColumns = `id,relation,record_key,action,actor_id,actor_kind,actor_label,requested_by,request_id,operation,campaign_id,to_json(changed_fields),before_state,after_state,occurred_at`

func scanRecordAuditEvent(row interface{ Scan(...any) error }) (models.RecordAuditEvent, error) {
	var e models.RecordAuditEvent
	var fields []byte
	err := row.Scan(&e.ID, &e.Relation, &e.Key, &e.Action, &e.ActorID, &e.ActorKind, &e.ActorLabel, &e.RequestedBy, &e.RequestID, &e.Operation, &e.CampaignID, &fields, &e.Before, &e.After, &e.OccurredAt)
	if err == nil {
		err = json.Unmarshal(fields, &e.Fields)
	}
	return e, err
}
func (r *Audit) Event(ctx context.Context, id int64) (models.RecordAuditEvent, error) {
	return scanRecordAuditEvent(r.db.QueryRowContext(ctx, `SELECT `+auditEventColumns+` FROM record_audit.events WHERE id=$1`, id))
}
func (r *Audit) List(ctx context.Context, f models.AuditFilter) (models.AuditPage, error) {
	p := models.AuditPage{Filter: f, Events: []models.RecordAuditEvent{}, Actions: []models.AuditAction{}}
	var e error
	p.Policies, e = r.policies(ctx)
	if e != nil {
		return p, e
	}
	users, ue := r.db.QueryContext(ctx, `SELECT id,trim(concat_ws(' ',firstname,lastname)) FROM users ORDER BY lower(lastname),lower(firstname),id`)
	if ue != nil {
		return p, ue
	}
	p.Users = []models.AuditUser{}
	for users.Next() {
		var u models.AuditUser
		if ue = users.Scan(&u.ID, &u.Name); ue != nil {
			users.Close()
			return p, ue
		}
		p.Users = append(p.Users, u)
	}
	ue = users.Err()
	users.Close()
	if ue != nil {
		return p, ue
	}
	if f.Relation != "" {
		var policy *models.AuditPolicy
		for i := range p.Policies {
			if p.Policies[i].Relation == f.Relation {
				policy = &p.Policies[i]
				break
			}
		}
		if policy == nil {
			return p, services.ErrInvalidFilter
		}
		if len(f.Key) > 0 {
			var key map[string]json.RawMessage
			json.Unmarshal(f.Key, &key)
			if len(key) != len(policy.Keys) {
				return p, services.ErrInvalidFilter
			}
			for _, k := range policy.Keys {
				if _, ok := key[k]; !ok {
					return p, services.ErrInvalidFilter
				}
			}
			f.Key, e = r.normalizedKey(ctx, *policy, f.Key)
			if e != nil {
				return p, e
			}
			p.Filter.Key = f.Key
			p.Metadata, e = r.metadata(ctx, *policy, f.Key)
			if e != nil {
				return p, e
			}
		}
	}
	if f.DocumentID > 0 && len(p.Metadata) == 0 {
		for _, policy := range p.Policies {
			if policy.Relation == "documents.records" {
				p.Metadata, e = r.metadata(ctx, policy, json.RawMessage(fmt.Sprintf(`{"id":%d}`, f.DocumentID)))
				if e != nil {
					return p, e
				}
				break
			}
		}
	}
	args := []any{}
	where := []string{"true"}
	add := func(clause string, value any) {
		args = append(args, value)
		where = append(where, fmt.Sprintf(clause, len(args)))
	}
	if f.DocumentID > 0 {
		args = append(args, f.DocumentID)
		n := len(args)
		if f.View == "changes" {
			where = append(where, fmt.Sprintf("((relation='documents.records' AND record_key=jsonb_build_object('id',$%d::bigint)) OR (relation IN('documents.links','documents.files','documents.library_changes') AND coalesce(after_state->>'document_id',before_state->>'document_id')=$%d::bigint::text))", n, n))
		} else {
			where = append(where, fmt.Sprintf("resource_type='documents' AND resource_id=$%d::bigint::text", n))
		}
	}
	if f.BeforeID > 0 {
		add("id<$%d", f.BeforeID)
	}
	if f.ActorID > 0 {
		if f.View == "changes" {
			args = append(args, f.ActorID)
			n := len(args)
			where = append(where, fmt.Sprintf("(actor_id=$%d OR requested_by=$%d)", n, n))
		} else {
			add("actor_id=$%d", f.ActorID)
		}
	}
	if f.CampaignID > 0 {
		if f.View == "changes" {
			add("EXISTS(SELECT 1 FROM record_audit.event_campaigns ec WHERE ec.event_id=record_audit.events.id AND ec.campaign_id=$%d)", f.CampaignID)
		} else {
			add("campaign_id=$%d", f.CampaignID)
		}
	}
	if f.Action != "" {
		add("action=$%d", f.Action)
	}
	if f.RequestID != "" {
		add("request_id=$%d", f.RequestID)
	}
	if f.From != nil {
		add("occurred_at>=$%d", *f.From)
	}
	if f.Until != nil {
		add("occurred_at<$%d", *f.Until)
	}
	if f.View == "changes" {
		if f.Relation != "" {
			add("relation=$%d", f.Relation)
		}
		if len(f.Key) > 0 {
			add("record_key=$%d::jsonb", string(f.Key))
		}
		rows, err := r.db.QueryContext(ctx, `SELECT `+auditEventColumns+` FROM record_audit.events WHERE `+strings.Join(where, " AND ")+` ORDER BY id DESC LIMIT 51`, args...)
		if err != nil {
			return p, err
		}
		defer rows.Close()
		for rows.Next() {
			v, err := scanRecordAuditEvent(rows)
			if err != nil {
				return p, err
			}
			p.Events = append(p.Events, v)
		}
		if err = rows.Err(); err != nil {
			return p, err
		}
		if len(p.Events) > 50 {
			p.HasMore = true
			p.Events = p.Events[:50]
		}
		if len(p.Events) > 0 {
			p.NextID = p.Events[len(p.Events)-1].ID
		}
	} else {
		rows, err := r.db.QueryContext(ctx, `SELECT id,actor_id,actor_kind,actor_label,request_id,action,method,route,resource_type,resource_id,campaign_id,status,occurred_at FROM record_audit.actions WHERE `+strings.Join(where, " AND ")+` ORDER BY id DESC LIMIT 51`, args...)
		if err != nil {
			return p, err
		}
		defer rows.Close()
		for rows.Next() {
			var a models.AuditAction
			if err = rows.Scan(&a.ID, &a.ActorID, &a.ActorKind, &a.ActorLabel, &a.RequestID, &a.Action, &a.Method, &a.Route, &a.ResourceType, &a.ResourceID, &a.CampaignID, &a.Status, &a.OccurredAt); err != nil {
				return p, err
			}
			p.Actions = append(p.Actions, a)
		}
		if err = rows.Err(); err != nil {
			return p, err
		}
		if len(p.Actions) > 50 {
			p.HasMore = true
			p.Actions = p.Actions[:50]
		}
		if len(p.Actions) > 0 {
			p.NextID = p.Actions[len(p.Actions)-1].ID
		}
	}
	return p, nil
}
func quoteAudit(s string) string { return `"` + strings.ReplaceAll(s, `"`, `""`) + `"` }
func (r *Audit) metadata(ctx context.Context, p models.AuditPolicy, key json.RawMessage) (json.RawMessage, error) {
	var raw json.RawMessage
	e := r.db.QueryRowContext(ctx, `SELECT to_jsonb(r) FROM record_audit.records r WHERE relation=$1 AND record_key=$2::jsonb`, p.Relation, string(key)).Scan(&raw)
	if e == nil {
		return raw, nil
	}
	if e != sql.ErrNoRows {
		return nil, e
	}
	// Only identifiers read from the registered policy/catalog are used in SQL.
	parts := strings.Split(p.Relation, ".")
	if len(parts) != 2 {
		return nil, services.ErrInvalidFilter
	}
	rel := quoteAudit(parts[0]) + "." + quoteAudit(parts[1])
	rows, e := r.db.QueryContext(ctx, `SELECT attname FROM pg_attribute WHERE attrelid=$1::regclass AND NOT attisdropped AND attnum>0`, p.Relation)
	if e != nil {
		return nil, e
	}
	columns := map[string]bool{}
	for rows.Next() {
		var c string
		if e = rows.Scan(&c); e != nil {
			rows.Close()
			return nil, e
		}
		columns[c] = true
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		return nil, e
	}
	fields := []string{}
	for _, c := range []string{"created_at", "created_by", "updated_at", "updated_by", "deleted_at", "deleted_by"} {
		v := "NULL"
		if columns[c] {
			v = "t." + quoteAudit(c)
		}
		fields = append(fields, "'"+c+"',"+v)
	}
	del := "false"
	if p.SoftMode == "is_deleted" {
		del = "t.is_deleted"
	} else if p.SoftMode == "data_row_status" {
		del = "coalesce(t.data->>'rowStatus'<>'1',false)"
	}
	fields = append(fields, "'is_deleted',"+del, "'baseline',true", "'tracking_enabled_at',$2::timestamptz")
	predicate := []string{}
	for _, k := range p.Keys {
		q := quoteAudit(k)
		predicate = append(predicate, "t."+q+"=k."+q)
	}
	e = r.db.QueryRowContext(ctx, `SELECT jsonb_build_object(`+strings.Join(fields, ",")+`) FROM `+rel+` t CROSS JOIN jsonb_populate_record(NULL::`+rel+`,$1::jsonb) k WHERE `+strings.Join(predicate, " AND "), string(key), p.EnabledAt).Scan(&raw)
	if e == sql.ErrNoRows {
		return json.RawMessage(`{"record_missing":true}`), nil
	}
	var pgerr *pq.Error
	if errors.As(e, &pgerr) && strings.HasPrefix(string(pgerr.Code), "22") {
		return nil, services.ErrInvalidFilter
	}
	return raw, e
}
func (r *Audit) RecordAction(ctx context.Context, a models.AuditAction) error {
	_, e := r.db.ExecContext(ctx, `INSERT INTO record_audit.actions(actor_id,actor_kind,actor_label,request_id,action,method,route,resource_type,resource_id,campaign_id,status) VALUES($1,$2,coalesce((SELECT nullif(trim(concat_ws(' ',firstname,lastname)),'') FROM users WHERE id=$1),$3),$4,$5,$6,$7,$8,$9,$10,$11)`, a.ActorID, a.ActorKind, a.ActorLabel, a.RequestID, a.Action, a.Method, a.Route, a.ResourceType, a.ResourceID, a.CampaignID, a.Status)
	return e
}

func (r *Audit) normalizedKey(ctx context.Context, p models.AuditPolicy, key json.RawMessage) (json.RawMessage, error) {
	parts := strings.Split(p.Relation, ".")
	if len(parts) != 2 {
		return nil, services.ErrInvalidFilter
	}
	rel := quoteAudit(parts[0]) + "." + quoteAudit(parts[1])
	var raw json.RawMessage
	e := r.db.QueryRowContext(ctx, `SELECT record_audit.key(to_jsonb(k),$2::text[]) FROM jsonb_populate_record(NULL::`+rel+`,$1::jsonb) k`, string(key), pq.Array(p.Keys)).Scan(&raw)
	var pgerr *pq.Error
	if errors.As(e, &pgerr) && strings.HasPrefix(string(pgerr.Code), "22") {
		return nil, services.ErrInvalidFilter
	}
	return raw, e
}
