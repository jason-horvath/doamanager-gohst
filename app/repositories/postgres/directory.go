package postgres

import (
	"context"
	"database/sql"
	"fmt"
	"gohst/app/models"
	"strings"
	"time"
)

type Directory struct{ db *sql.DB }

func NewDirectory(db *sql.DB) *Directory { return &Directory{db: db} }
func (r *Directory) Stats(ctx context.Context) (models.DirectoryStats, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var stats models.DirectoryStats
	err := r.db.QueryRowContext(ctx, `SELECT
 (SELECT count(*) FROM directory_companies WHERE status=1 AND row_status=1),
 (SELECT count(*) FROM directory_companies WHERE type_id=3 AND status=1 AND row_status=1),
 (SELECT count(*) FROM directory_contacts WHERE status=1 AND row_status=1),
 (SELECT count(*) FROM directory_inventory WHERE status=1 AND row_status=1),
 (SELECT s.captured_at FROM legacy.snapshots s JOIN legacy.current_snapshot c ON c.snapshot_id=s.id)`).Scan(&stats.Companies, &stats.Vendors, &stats.Contacts, &stats.Inventory, &stats.CapturedAt)
	return stats, err
}
func literalSearch(value string) string {
	return "%" + strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`).Replace(value) + "%"
}
func directoryWhere(f models.DirectoryFilter, kind string) (string, []any) {
	terms := []string{"true"}
	args := []any{}
	add := func(expression string, value any) {
		args = append(args, value)
		terms = append(terms, fmt.Sprintf(expression, len(args)))
	}
	if f.Status == "active" {
		terms = append(terms, "d.status=1")
	} else if f.Status == "inactive" {
		terms = append(terms, "d.status<>1")
	}
	if f.RecordState == "current" {
		terms = append(terms, "d.row_status=1")
	} else if f.RecordState == "deleted" {
		terms = append(terms, "d.row_status<>1")
	}
	if f.Query != "" {
		switch kind {
		case "company":
			add("concat_ws(' ',d.name,d.email,d.city,d.id::text) ILIKE $%d", literalSearch(f.Query))
		case "contact":
			add("concat_ws(' ',d.first_name,d.last_name,d.email,c.name,d.id::text) ILIKE $%d", literalSearch(f.Query))
		default:
			add("concat_ws(' ',d.unit_number,d.name,d.address,d.city,d.market,c.name,d.id::text) ILIKE $%d", literalSearch(f.Query))
		}
	}
	if f.CompanyID > 0 && kind != "company" {
		add("d.company_id=$%d", f.CompanyID)
	}
	if f.State != "" && kind != "contact" {
		add("d.state=$%d", f.State)
	}
	if f.TypeID > 0 && kind == "company" {
		add("d.type_id=$%d", f.TypeID)
	}
	return strings.Join(terms, " AND "), args
}

type scanner interface{ Scan(...any) error }

func scanCompany(row scanner) (models.Company, error) {
	var c models.Company
	err := row.Scan(&c.ID, &c.Name, &c.TypeID, &c.Email, &c.Phone, &c.Address, &c.City, &c.State, &c.PostalCode, &c.Status, &c.RowStatus, &c.Address2, &c.StateID, &c.InternalNote, &c.Revision, &c.IsDeleted, &c.DeletedAt, &c.UpdatedAt, &c.BillingAddress, &c.BillingCity, &c.BillingStateID, &c.BillingState, &c.BillingPostalCode, &c.BillingEmail, &c.BillingPhone)
	return c, err
}
func scanContact(row scanner) (models.Contact, error) {
	var c models.Contact
	err := row.Scan(&c.ID, &c.CompanyID, &c.CompanyName, &c.FirstName, &c.LastName, &c.Title, &c.Email, &c.Phone, &c.Status, &c.RowStatus, &c.OfficePhone, &c.MobilePhone, &c.HomePhone, &c.FaxPhone, &c.Address, &c.Address2, &c.City, &c.State, &c.StateID, &c.PostalCode, &c.InternalNote, &c.Revision, &c.IsDeleted, &c.DeletedAt, &c.UpdatedAt, &c.ResponsibilityText, &c.Responsibilities.Availability, &c.Responsibilities.Production, &c.Responsibilities.Contracts, &c.Responsibilities.Billing, &c.Responsibilities.POP, &c.Responsibilities.Programmatic, &c.Responsibilities.LegacyPOPValue)
	return c, err
}
func scanUnit(row scanner) (models.InventoryUnit, error) {
	var u models.InventoryUnit
	err := row.Scan(&u.ID, &u.CompanyID, &u.CompanyName, &u.UnitNumber, &u.Name, &u.Address, &u.City, &u.State, &u.PostalCode, &u.MediaType, &u.Market, &u.CBSA, &u.Latitude, &u.Longitude, &u.Height, &u.Width, &u.Description, &u.Status, &u.RowStatus)
	return u, err
}

const companyColumns = "d.id,d.name,d.type_id,d.email,d.phone,d.address,d.city,d.state,d.postal_code,d.status,d.row_status,d.address2,d.state_id,d.internal_note,d.revision,d.is_deleted,d.deleted_at,d.updated_at,d.billing_address,d.billing_city,d.billing_state_id,d.billing_state,d.billing_postal_code,d.billing_email,d.billing_phone"
const contactColumns = "d.id,d.company_id,coalesce(c.name,''),d.first_name,d.last_name,d.title,d.email,d.phone,d.status,d.row_status,d.office_phone,d.mobile_phone,d.home_phone,d.fax_phone,d.address,d.address2,d.city,d.state,d.state_id,d.postal_code,d.internal_note,d.revision,d.is_deleted,d.deleted_at,d.updated_at,d.responsibility_text,d.availability,d.production,d.contracts,d.billing,d.pop,d.programmatic,d.legacy_pop_value"
const unitColumns = "d.id,d.company_id,coalesce(c.name,''),d.unit_number,d.name,d.address,d.city,d.state,d.postal_code,d.media_type,d.market,d.cbsa,d.latitude::text,d.longitude::text,d.height::text,d.width::text,d.description,d.status,d.row_status"
const contactFrom = "directory_contacts d LEFT JOIN directory_companies c ON c.id=d.company_id"
const unitFrom = "directory_inventory d LEFT JOIN directory_companies c ON c.id=d.company_id"

func listDirectory[T any](ctx context.Context, db *sql.DB, f models.DirectoryFilter, kind, columns, from, order string, scan func(scanner) (T, error)) (models.DirectoryList[T], error) {
	result := models.DirectoryList[T]{Items: []T{}, Filter: f}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	tx, err := beginTrackedTx(ctx, db, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true}, nil, "directory.go.listDirectory")
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	where, args := directoryWhere(f, kind)
	if err = tx.QueryRowContext(ctx, "SELECT count(*) FROM "+from+" WHERE "+where, args...).Scan(&result.Total); err != nil {
		return result, err
	}
	args = append(args, f.PageSize, (f.Page-1)*f.PageSize)
	query := "SELECT " + columns + " FROM " + from + " WHERE " + where + " ORDER BY " + order + fmt.Sprintf(" LIMIT $%d OFFSET $%d", len(args)-1, len(args))
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return result, err
	}
	for rows.Next() {
		item, err := scan(rows)
		if err != nil {
			rows.Close()
			return result, err
		}
		result.Items = append(result.Items, item)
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
func (r *Directory) Companies(ctx context.Context, f models.DirectoryFilter) (models.DirectoryList[models.Company], error) {
	return listDirectory(ctx, r.db, f, "company", companyColumns, "directory_companies d", "lower(d.name),d.id", scanCompany)
}
func (r *Directory) Contacts(ctx context.Context, f models.DirectoryFilter) (models.DirectoryList[models.Contact], error) {
	return listDirectory(ctx, r.db, f, "contact", contactColumns, contactFrom, "lower(d.last_name),lower(d.first_name),d.id", scanContact)
}
func (r *Directory) Inventory(ctx context.Context, f models.DirectoryFilter) (models.DirectoryList[models.InventoryUnit], error) {
	return listDirectory(ctx, r.db, f, "inventory", unitColumns, unitFrom, "lower(d.unit_number),d.id", scanUnit)
}
func (r *Directory) Company(ctx context.Context, id int64) (models.Company, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return scanCompany(r.db.QueryRowContext(ctx, "SELECT "+companyColumns+" FROM directory_companies d WHERE d.id=$1", id))
}
func (r *Directory) Contact(ctx context.Context, id int64) (models.Contact, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return scanContact(r.db.QueryRowContext(ctx, "SELECT "+contactColumns+" FROM "+contactFrom+" WHERE d.id=$1", id))
}
func (r *Directory) Unit(ctx context.Context, id int64) (models.InventoryUnit, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return scanUnit(r.db.QueryRowContext(ctx, "SELECT "+unitColumns+" FROM "+unitFrom+" WHERE d.id=$1", id))
}
