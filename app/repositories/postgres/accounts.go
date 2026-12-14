package postgres

import (
	"context"
	"database/sql"
	"gohst/app/models"
)

type Accounts struct{ db *sql.DB }

func NewAccounts(db *sql.DB) *Accounts { return &Accounts{db: db} }

const accountColumns = `SELECT u.id, u.firstname, u.lastname, u.email, u.password_hash, r.name, u.active, u.auth_version
 FROM users u JOIN roles r ON r.id = u.role_id `

func (r *Accounts) FindByEmail(ctx context.Context, email string) (models.StaffAccount, error) {
	return scanAccount(r.db.QueryRowContext(ctx, accountColumns+`WHERE lower(trim(u.email)) = $1`, email))
}
func (r *Accounts) FindByID(ctx context.Context, id int64) (models.StaffAccount, error) {
	return scanAccount(r.db.QueryRowContext(ctx, accountColumns+`WHERE u.id = $1`, id))
}
func scanAccount(row *sql.Row) (models.StaffAccount, error) {
	var a models.StaffAccount
	err := row.Scan(&a.ID, &a.FirstName, &a.LastName, &a.Email, &a.PasswordHash, &a.Role, &a.Active, &a.AuthVersion)
	return a, err
}
