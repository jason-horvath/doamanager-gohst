package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"gohst/app/grid"
	"gohst/app/models"
	"gohst/app/services"
	"net/url"
	"strconv"
	"strings"
	"time"
)

func (r *CampaignGrid) Source(ctx context.Context, a models.StaffProfile, c int64, kind string, vendor int64) (grid.Book, error) {
	var b grid.Book
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	tx, e := beginTrackedTx(ctx, r.db, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true}, a, "campaign_grid_source.go.Source")
	if e != nil {
		return b, e
	}
	defer tx.Rollback()
	// Sources run in a read-only MVCC snapshot. Account/campaign authorization is
	// checked again by Create when the frozen capture is committed.
	var authorized bool
	if a.Role != "admin" {
		return b, services.ErrForbidden
	}
	if e = tx.QueryRowContext(ctx, `SELECT u.active AND role.name='admin' AND u.auth_version=$2 FROM users u JOIN roles role ON role.id=u.role_id WHERE u.id=$1`, a.ID, a.AuthVersion).Scan(&authorized); e != nil {
		return b, e
	}
	if !authorized {
		return b, services.ErrForbidden
	}
	if _, e = flightCampaign(ctx, tx, c, false); e != nil {
		return b, e
	}
	if _, e = tx.ExecContext(ctx, `SET LOCAL jit=off;SET LOCAL join_collapse_limit=1;SET LOCAL statement_timeout='85s'`); e != nil {
		return b, e
	}
	queryKind := kind
	if kind == "vendor_inventory" {
		queryKind = "inventory"
	}
	q := grid.SourceSQL(queryKind)
	if q == "" {
		return b, services.ErrInvalidFilter
	}
	args := []any{}
	if queryKind != "inventory" {
		args = append(args, c)
	} else if vendor > 0 {
		q = strings.Replace(q, "FROM grid_source.billboard WHERE rowStatus=1", "FROM grid_source.billboard WHERE companyId=$1 AND rowStatus=1", 1)
		args = append(args, vendor)
	}
	if queryKind == "inventory" {
		if _, e = tx.ExecContext(ctx, `SET LOCAL enable_nestloop=off`); e != nil {
			return b, e
		}
	}
	rows, e := tx.QueryContext(ctx, q, args...)
	if e != nil {
		return b, e
	}
	headers, e := rows.Columns()
	if e != nil {
		rows.Close()
		return b, e
	}
	sh := grid.Sheet{Name: kind, HeaderRow: 1, Headers: headers}
	for rows.Next() {
		if len(sh.Rows) >= 100000 || (len(sh.Rows)+1)*len(headers) > 5000000 {
			rows.Close()
			return b, mediaProblem("This source exceeds the export limit. Choose a smaller vendor or campaign scope; no rows were truncated.")
		}
		v := make([]sql.NullString, len(headers))
		dest := make([]any, len(v))
		for i := range v {
			dest[i] = &v[i]
		}
		if e = rows.Scan(dest...); e != nil {
			rows.Close()
			return b, e
		}
		row := make([]string, len(v))
		for i := range row {
			row[i] = v[i].String
		}
		sh.Rows = append(sh.Rows, row)
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		return b, e
	}
	if queryKind == "proposal_media" {
		if e = gridDemoColumns(ctx, tx, c, &sh); e != nil {
			return b, e
		}
	}
	if queryKind == "proposal_spreadsheet" {
		sh, e = gridLayout(ctx, tx, c, sh)
		if e != nil {
			return b, e
		}
	}
	// Private image-store keys are never exported as public URLs. External source
	// links remain evidence; unresolved private assets are explicit warnings.
	private := map[string]bool{}
	idx := map[string]int{}
	for i, h := range sh.Headers {
		idx[h] = i
		if strings.HasPrefix(h, "__") {
			private[h] = true
		}
	}
	unresolved := 0
	collision := false
	for _, row := range sh.Rows {
		if i, ok := idx["Unit Number Collision Count"]; ok {
			n, _ := strconv.Atoi(row[i])
			collision = collision || n > 1
		}
		if i, ok := idx["Image URL"]; ok && row[i] == "" {
			for _, h := range []string{"__Image Document", "__Billboard Image", "__External Image URL"} {
				if j, exists := idx[h]; exists && safeGridURL(row[j]) {
					row[i] = row[j]
					break
				}
			}
			if row[i] == "" {
				unresolved++
			}
		}
	}
	if !collision && queryKind == "inventory" {
		for _, h := range []string{"External Unique Unit ID", "Vendor Unit Key", "Unit Number Collision Count", "Unit Number Collision Warning"} {
			private[h] = true
		}
	}
	if len(private) > 0 {
		out := grid.Sheet{Name: sh.Name, HeaderRow: 1}
		for i, h := range sh.Headers {
			if !private[h] {
				out.Headers = append(out.Headers, h)
				for j, row := range sh.Rows {
					if len(out.Rows) <= j {
						out.Rows = append(out.Rows, []string{})
					}
					out.Rows[j] = append(out.Rows[j], row[i])
				}
			}
		}
		sh = out
	}
	sh.Count = len(sh.Rows)
	b = grid.Book{Format: "database", Sheets: []grid.Sheet{sh}, Fingerprint: grid.Fingerprint(sh.Headers), Warnings: []string{}}
	if unresolved > 0 {
		b.Warnings = append(b.Warnings, fmt.Sprintf("%d image URLs are unavailable as external links. Private images remain available in the campaign workspace.", unresolved))
	}
	if collision {
		b.Warnings = append(b.Warnings, "Unit numbers collide across inventory. Use External Unique Unit ID or Vendor Unit Key for global identifiers.")
	}
	if e = tx.Commit(); e != nil {
		return b, e
	}
	return b, nil
}
func safeGridURL(s string) bool {
	u, e := url.Parse(s)
	return e == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Host != "" && u.User == nil && !strings.Contains(strings.ToLower(s), "privatekey=")
}

// Source layout rows are column-order integers, not workbook mapping templates.
func gridSourceRecords(ctx context.Context, tx *sql.Tx, table string) ([]map[string]json.RawMessage, error) {
	rows, e := tx.QueryContext(ctx, `SELECT data FROM grid_source.source r JOIN grid_source.import i ON i.snapshot_id=r.snapshot_id WHERE source_table=$1 ORDER BY source_id`, table)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := []map[string]json.RawMessage{}
	for rows.Next() {
		var raw []byte
		v := map[string]json.RawMessage{}
		if e = rows.Scan(&raw); e != nil {
			return nil, e
		}
		if e = json.Unmarshal(raw, &v); e != nil {
			return nil, e
		}
		out = append(out, v)
	}
	return out, rows.Err()
}
func gridText(v json.RawMessage) string {
	var s string
	if json.Unmarshal(v, &s) == nil {
		return s
	}
	return strings.Trim(string(v), "\"")
}
