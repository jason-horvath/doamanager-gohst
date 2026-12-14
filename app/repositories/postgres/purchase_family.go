package postgres

import (
	"context"
	"database/sql"
	"fmt"
	"gohst/app/purchases"
	"gohst/app/services"
)

func purchaseFamily(ctx context.Context, tx *sql.Tx, agency, client int64, q purchases.Query) (*purchases.Family, error) {
	f := &purchases.Family{Warnings: []string{}}
	if e := tx.QueryRowContext(ctx, `SELECT snapshot_id FROM financial.import`).Scan(&f.SnapshotID); e != nil {
		if e == sql.ErrNoRows {
			return nil, plannerProblem("Import verified company relationship evidence before using sibling-company history.")
		}
		return nil, e
	}
	party := func(id, chosen int64) (purchases.FamilyParty, error) {
		p := purchases.FamilyParty{ID: id, Selected: chosen, Groups: []purchases.FamilyGroup{}, IDs: []int64{}}
		if id <= 0 {
			if chosen > 0 {
				return p, services.ErrInvalidFilter
			}
			return p, nil
		}
		p.IDs = []int64{id}
		rows, e := tx.QueryContext(ctx, `SELECT DISTINCT coalesce(r.parent_id,r.parent_source_id),coalesce(parent.name,'Unresolved parent #'||r.parent_source_id::text),r.parent_id IS NULL OR r.parent_id=r.child_id OR EXISTS(SELECT 1 FROM financial.relationships reverse WHERE reverse.snapshot_id=r.snapshot_id AND reverse.parent_id=r.child_id AND reverse.child_id=r.parent_id AND($3='all' OR reverse.row_status=1)) FROM financial.relationships r LEFT JOIN crm.companies parent ON parent.id=r.parent_id WHERE r.snapshot_id=$1 AND r.child_id=$2 AND($3='all' OR r.row_status=1) ORDER BY 1 LIMIT 101`, f.SnapshotID, id, q.RelationshipState)
		if e != nil {
			return p, e
		}
		for rows.Next() {
			g := purchases.FamilyGroup{Members: []purchases.FamilyMember{}, Warnings: []string{}}
			if e = rows.Scan(&g.ID, &g.Name, &g.Blocked); e != nil {
				break
			}
			if g.Blocked {
				g.Warnings = append(g.Warnings, "Unresolved or circular parent relationship; review the source before expansion.")
			}
			p.Groups = append(p.Groups, g)
		}
		if e == nil {
			e = rows.Err()
		}
		rows.Close()
		if e != nil {
			return p, e
		}
		if len(p.Groups) > 100 {
			return p, plannerProblem("More than 100 parent groups require source relationship review.")
		}
		selected := -1
		for i, g := range p.Groups {
			if g.ID == chosen {
				selected = i
			}
		}
		if chosen > 0 && selected < 0 {
			return p, services.ErrInvalidFilter
		}
		if chosen == 0 && len(p.Groups) == 1 {
			selected = 0
			p.Selected = p.Groups[0].ID
		}
		if chosen == 0 && len(p.Groups) > 1 {
			p.NeedsChoice = true
		}
		if selected < 0 {
			return p, nil
		}
		g := &p.Groups[selected]
		rows, e = tx.QueryContext(ctx, `SELECT r.child_id,r.child_source_id,coalesce(c.name,'Unresolved company #'||r.child_source_id::text),coalesce(c.is_deleted,false),r.row_status FROM financial.relationships r LEFT JOIN crm.companies c ON c.id=r.child_id WHERE r.snapshot_id=$1 AND coalesce(r.parent_id,r.parent_source_id)=$2 AND($3='all' OR r.row_status=1) ORDER BY r.source_id LIMIT 2001`, f.SnapshotID, g.ID, q.RelationshipState)
		if e != nil {
			return p, e
		}
		seen := map[int64]bool{}
		sourceSeen := map[int64]bool{}
		n := 0
		for rows.Next() {
			var canonical, source sql.NullInt64
			var status sql.NullInt64
			m := purchases.FamilyMember{}
			if e = rows.Scan(&canonical, &source, &m.Name, &m.Deleted, &status); e != nil {
				break
			}
			n++
			m.ID = canonical.Int64
			m.SourceID = source.Int64
			m.Resolved = canonical.Valid
			if !m.Resolved {
				g.Blocked = true
				g.Warnings = append(g.Warnings, fmt.Sprintf("Source company #%d is unresolved; this group cannot yield complete counts.", m.SourceID))
			}
			if sourceSeen[m.SourceID] {
				g.Warnings = append(g.Warnings, "Duplicate association rows were retained and membership was deduplicated.")
				continue
			}
			sourceSeen[m.SourceID] = true
			g.Members = append(g.Members, m)
			if canonical.Valid && !seen[m.ID] {
				seen[m.ID] = true
				if m.ID != id {
					p.IDs = append(p.IDs, m.ID)
				}
			}
			if status.Int64 != 1 {
				g.Warnings = append(g.Warnings, "This scope includes retained/inactive relationship evidence.")
			}
		}
		if e == nil {
			e = rows.Err()
		}
		rows.Close()
		if e != nil {
			return p, e
		}
		if n > 2000 {
			return p, plannerProblem("This parent group exceeds 2,000 relationship rows. Review it before interactive history.")
		}
		if g.Blocked {
			p.NeedsChoice = true
		}
		return p, nil
	}
	var e error
	f.Agency, e = party(agency, q.AgencyParentID)
	if e != nil {
		return nil, e
	}
	f.Client, e = party(client, q.ClientParentID)
	if e != nil {
		return nil, e
	}
	f.Warnings = append(f.Warnings, "Sibling groups use current imported one-hop relationships, not frozen or inferred corporate ownership. Exact-party Planner counts remain unchanged.")
	return f, nil
}
