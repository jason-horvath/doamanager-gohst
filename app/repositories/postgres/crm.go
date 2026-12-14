package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"gohst/app/models"
	"gohst/app/services"
	"time"
)

type CRM struct{ db *sql.DB }

func NewCRM(db *sql.DB) *CRM { return &CRM{db: db} }

type crmTransaction struct{ tx *sql.Tx }

func (r *CRM) InTransaction(ctx context.Context, work func(context.Context, services.CRMTransaction) error) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	tx, err := beginTrackedTx(ctx, r.db, nil, nil, "crm.go.InTransaction")
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, "SET LOCAL lock_timeout='5s'"); err != nil {
		return err
	}
	if err = work(ctx, &crmTransaction{tx}); err != nil {
		return err
	}
	return tx.Commit()
}
func (t *crmTransaction) CompanyForUpdate(ctx context.Context, id int64) (models.Company, error) {
	var locked int64
	if err := t.tx.QueryRowContext(ctx, "SELECT id FROM crm.companies WHERE id=$1 FOR UPDATE", id).Scan(&locked); err != nil {
		return models.Company{}, err
	}
	return scanCompany(t.tx.QueryRowContext(ctx, "SELECT "+companyColumns+" FROM directory_companies d WHERE d.id=$1", id))
}
func (t *crmTransaction) ContactForUpdate(ctx context.Context, id int64) (models.Contact, error) {
	var locked int64
	if err := t.tx.QueryRowContext(ctx, "SELECT id FROM crm.contacts WHERE id=$1 FOR UPDATE", id).Scan(&locked); err != nil {
		return models.Contact{}, err
	}
	return scanContact(t.tx.QueryRowContext(ctx, "SELECT "+contactColumns+" FROM "+contactFrom+" WHERE d.id=$1", id))
}
func (t *crmTransaction) StateExists(ctx context.Context, id int64) (bool, error) {
	var exists bool
	err := t.tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM crm.states WHERE id=$1)", id).Scan(&exists)
	return exists, err
}
func (t *crmTransaction) SaveCompany(ctx context.Context, c models.Company, expected, actor int64) (models.Company, error) {
	result, err := t.tx.ExecContext(ctx, `UPDATE crm.companies SET name=$1,email=$2,phone=$3,internal_note=$4,is_deleted=$5,deleted_at=$6,
 deletion_origin=CASE WHEN $5 THEN CASE WHEN is_deleted THEN deletion_origin ELSE 'application' END ELSE NULL END,
 revision=$7,updated_at=$8,updated_by=$9 WHERE id=$10 AND revision=$11`, c.Name, c.Email, c.Phone, c.InternalNote, c.IsDeleted, c.DeletedAt, c.Revision, c.UpdatedAt, actor, c.ID, expected)
	if err != nil {
		return c, err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return c, err
	}
	if n != 1 {
		return c, services.ErrConflict
	}
	_, err = t.tx.ExecContext(ctx, `UPDATE crm.company_addresses SET address1=$1,address2=$2,city=$3,state_id=NULLIF($4,0),postal_code=$5 WHERE company_id=$6 AND kind='primary'`, c.Address, c.Address2, c.City, c.StateID, c.PostalCode, c.ID)
	if err != nil {
		return c, err
	}

	_, err = t.tx.ExecContext(ctx, `UPDATE crm.company_addresses SET address1=$1,city=$2,state_id=NULLIF($3,0),postal_code=$4 WHERE company_id=$5 AND kind='billing'`, c.BillingAddress, c.BillingCity, c.BillingStateID, c.BillingPostalCode, c.ID)
	if err != nil {
		return c, err
	}
	_, err = t.tx.ExecContext(ctx, `UPDATE crm.company_billing SET email=$1,phone=$2 WHERE company_id=$3`, c.BillingEmail, c.BillingPhone, c.ID)
	if err != nil {
		return c, err
	}
	return scanCompany(t.tx.QueryRowContext(ctx, "SELECT "+companyColumns+" FROM directory_companies d WHERE d.id=$1", c.ID))
}
func (t *crmTransaction) SaveContact(ctx context.Context, c models.Contact, expected, actor int64) (models.Contact, error) {
	result, err := t.tx.ExecContext(ctx, `UPDATE crm.contacts SET first_name=$1,last_name=$2,title=$3,email=$4,office_phone=$5,mobile_phone=$6,home_phone=$7,fax_phone=$8,internal_note=$9,is_deleted=$10,deleted_at=$11,
 deletion_origin=CASE WHEN $10 THEN CASE WHEN is_deleted THEN deletion_origin ELSE 'application' END ELSE NULL END,
 revision=$12,updated_at=$13,updated_by=$14 WHERE id=$15 AND revision=$16`, c.FirstName, c.LastName, c.Title, c.Email, c.OfficePhone, c.MobilePhone, c.HomePhone, c.FaxPhone, c.InternalNote, c.IsDeleted, c.DeletedAt, c.Revision, c.UpdatedAt, actor, c.ID, expected)
	if err != nil {
		return c, err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return c, err
	}
	if n != 1 {
		return c, services.ErrConflict
	}
	_, err = t.tx.ExecContext(ctx, `UPDATE crm.contact_addresses SET address1=$1,address2=$2,city=$3,state_id=NULLIF($4,0),postal_code=$5 WHERE contact_id=$6`, c.Address, c.Address2, c.City, c.StateID, c.PostalCode, c.ID)
	if err != nil {
		return c, err
	}

	_, err = t.tx.ExecContext(ctx, "UPDATE crm.contact_business_notes SET responsibilities=$1 WHERE contact_id=$2", c.ResponsibilityText, c.ID)
	if err != nil {
		return c, err
	}
	for key, enabled := range map[string]bool{"availability": c.Responsibilities.Availability, "production": c.Responsibilities.Production, "contracts": c.Responsibilities.Contracts, "billing": c.Responsibilities.Billing, "pop": c.Responsibilities.POP, "programmatic": c.Responsibilities.Programmatic} {
		_, err = t.tx.ExecContext(ctx, "UPDATE crm.contact_responsibilities SET enabled=$1 WHERE contact_id=$2 AND responsibility_key=$3", enabled, c.ID, key)
		if err != nil {
			return c, err
		}
	}
	return scanContact(t.tx.QueryRowContext(ctx, "SELECT "+contactColumns+" FROM "+contactFrom+" WHERE d.id=$1", c.ID))
}
func (t *crmTransaction) AppendAudit(ctx context.Context, kind string, id, revision int64, action string, actor int64, before, after json.RawMessage) error {
	_, err := t.tx.ExecContext(ctx, "INSERT INTO crm.audit_events(entity_type,entity_id,revision,action,actor_id,before_state,after_state) VALUES($1,$2,$3,$4,$5,$6,$7)", kind, id, revision, action, actor, string(before), string(after))
	return err
}
func (r *CRM) States(ctx context.Context) ([]models.StateOption, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	result := []models.StateOption{}
	rows, err := r.db.QueryContext(ctx, "SELECT id,name,code FROM crm.states ORDER BY name,id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var s models.StateOption
		if err = rows.Scan(&s.ID, &s.Name, &s.Code); err != nil {
			return nil, err
		}
		result = append(result, s)
	}
	return result, rows.Err()
}
func (r *CRM) History(ctx context.Context, kind string, id int64, page int) (models.AuditHistory, error) {
	result := models.AuditHistory{Items: []models.AuditEvent{}, Page: page, PageSize: 50}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	tx, err := beginTrackedTx(ctx, r.db, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead}, nil, "crm.go.History")
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	table := "crm.companies"
	if kind == "contact" {
		table = "crm.contacts"
	}
	var exists bool
	if err = tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM "+table+" WHERE id=$1)", id).Scan(&exists); err != nil {
		return result, err
	}
	if !exists {
		return result, services.ErrNotFound
	}
	if err = tx.QueryRowContext(ctx, "SELECT count(*) FROM crm.audit_events WHERE entity_type=$1 AND entity_id=$2", kind, id).Scan(&result.Total); err != nil {
		return result, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT e.id,e.revision,e.action,e.actor_id,concat_ws(' ',u.firstname,u.lastname),e.created_at,e.before_state,e.after_state FROM crm.audit_events e JOIN users u ON u.id=e.actor_id WHERE e.entity_type=$1 AND e.entity_id=$2 ORDER BY e.id DESC LIMIT 50 OFFSET $3`, kind, id, (page-1)*50)
	if err != nil {
		return result, err
	}
	for rows.Next() {
		var e models.AuditEvent
		if err = rows.Scan(&e.ID, &e.Revision, &e.Action, &e.ActorID, &e.ActorName, &e.CreatedAt, &e.Before, &e.After); err != nil {
			rows.Close()
			return result, err
		}
		result.Items = append(result.Items, e)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return result, err
	}
	if err = tx.Commit(); err != nil {
		return result, err
	}
	return result, nil
}

func (t *crmTransaction) PublishActivity(ctx context.Context, draft models.ActivityDraft) error {
	_, err := PublishActivity(ctx, t.tx, draft)
	return err
}
