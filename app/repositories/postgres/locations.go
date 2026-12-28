package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"gohst/app/finance"
	"gohst/app/locations"
	"gohst/app/models"
	"gohst/app/services"
	"strings"
)

type Locations struct{ db *sql.DB }

func NewLocations(db *sql.DB) *Locations { return &Locations{db} }

const locationListJSON = `to_jsonb(l)-'source_data'||jsonb_build_object('source_snapshot',l.source_snapshot_id)`
const locationPointJSON = `to_jsonb(p)-'geog'-'source_data'||jsonb_build_object('source_snapshot',p.source_snapshot_id,'identity',p.identity_key)`

func locationSnapshot(ctx context.Context, tx *sql.Tx) (int64, error) {
	var id int64
	e := tx.QueryRowContext(ctx, `SELECT coalesce((SELECT snapshot_id FROM rfp_coverage.import),0)`).Scan(&id)
	return id, e
}
func locationList(ctx context.Context, tx *sql.Tx, id int64) (locations.List, error) {
	var l locations.List
	var raw []byte
	e := tx.QueryRowContext(ctx, `SELECT `+locationListJSON+`,l.source_data FROM locations.effective_lists l WHERE id=$1`, id).Scan(&raw, &l.Source)
	if e != nil {
		return l, e
	}
	e = json.Unmarshal(raw, &l)
	if e == nil {
		var snapshot int64
		snapshot, e = locationSnapshot(ctx, tx)
		l.Proof = locations.ListProof(l, snapshot)
	}
	return l, e
}
func locationPoint(ctx context.Context, tx *sql.Tx, list, id int64) (locations.Point, error) {
	var p locations.Point
	var raw []byte
	e := tx.QueryRowContext(ctx, `SELECT `+locationPointJSON+`,p.source_data FROM locations.coverage_points p WHERE snapshot_id=coalesce((SELECT snapshot_id FROM rfp_coverage.import),0) AND list_id=$1 AND id=$2`, list, id).Scan(&raw, &p.Source)
	if e != nil {
		return p, e
	}
	e = json.Unmarshal(raw, &p)
	if e == nil {
		var snapshot int64
		snapshot, e = locationSnapshot(ctx, tx)
		p.Proof = locations.PointProof(p, snapshot)
	}
	return p, e
}
func locationEligible(l locations.List, c models.Campaign) bool {
	return l.Scope == "shared" || l.Scope == "client" && l.ClientID != nil && *l.ClientID == c.ClientID
}
func locationReadable(ctx context.Context, tx *sql.Tx, l locations.List, c models.Campaign) bool {
	if locationEligible(l, c) {
		return true
	}
	var linked bool
	_ = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM locations.effective_links WHERE campaign_id=$1 AND list_id=$2 AND NOT is_deleted)`, c.ID, l.ID).Scan(&linked)
	return l.Scope == "unclassified" && linked
}
func (r *Locations) Workspace(ctx context.Context, a models.StaffProfile, c int64, q locations.Query) (locations.Workspace, error) {
	d := locations.Workspace{Query: q, Lists: []locations.List{}, Linked: []locations.List{}, Points: []locations.Point{}, Imports: []locations.Import{}}
	tx, e := beginTrackedTx(ctx, r.db, &sql.TxOptions{Isolation: sql.LevelRepeatableRead}, a, "locations.read")
	if e != nil {
		return d, e
	}
	defer tx.Rollback()
	if _, e = tx.ExecContext(ctx, `SET LOCAL jit=off`); e != nil {
		return d, e
	}
	d.Campaign, e = mediaAccess(ctx, tx, a, c, false)
	if e != nil {
		return d, e
	}
	d.SourceSnapshot, e = locationSnapshot(ctx, tx)
	if e != nil {
		return d, e
	}
	where := ` FROM locations.effective_lists l WHERE (l.scope='shared' OR(l.scope='client' AND l.client_id=$1) OR l.id IN(SELECT k.list_id FROM locations.effective_links k WHERE k.campaign_id=$2 AND NOT k.is_deleted))`
	filter := ` AND($3='' OR strpos(lower(l.title||' '||l.description||' '||l.category),lower($3))>0) AND($4='all' OR l.is_deleted=($4='archived')) AND($5='' OR l.scope=$5) AND($6='' OR lower(l.category)=lower($6))`
	args := []any{d.Campaign.ClientID, c, q.Search, q.State, q.Scope, q.Category}
	if e = tx.QueryRowContext(ctx, `SELECT count(*)`+where+filter, args...).Scan(&d.Total); e != nil {
		return d, e
	}
	rows, e := tx.QueryContext(ctx, `SELECT `+locationListJSON+where+filter+` ORDER BY l.id DESC LIMIT 50 OFFSET $7`, append(args, (q.Page-1)*50)...)
	if e != nil {
		return d, e
	}
	for rows.Next() {
		var raw []byte
		var l locations.List
		if e = rows.Scan(&raw); e != nil {
			break
		}
		if e = json.Unmarshal(raw, &l); e != nil {
			break
		}
		l.Proof = locations.ListProof(l, d.SourceSnapshot)
		l.Available = locationEligible(l, d.Campaign)
		d.Lists = append(d.Lists, l)
	}
	if e == nil {
		e = rows.Err()
	}
	rows.Close()
	if e != nil {
		return d, e
	}
	rows, e = tx.QueryContext(ctx, `WITH linked AS(SELECT list_id,bool_or(role='target')target,bool_or(role='exclude')excluded,sum(occurrences)occurrences FROM locations.effective_links WHERE campaign_id=$1 AND NOT is_deleted GROUP BY list_id) SELECT CASE WHEN l.id IS NULL THEN jsonb_build_object('id',k.list_id,'title','Missing list reference #'||k.list_id,'scope','missing','is_deleted',true) ELSE `+locationListJSON+` END,k.target,k.excluded,k.occurrences FROM linked k LEFT JOIN locations.effective_lists l ON l.id=k.list_id ORDER BY k.list_id LIMIT 201`, c)
	if e != nil {
		return d, e
	}
	for rows.Next() {
		var raw []byte
		var l locations.List
		var target, exclude bool
		var count int
		if e = rows.Scan(&raw, &target, &exclude, &count); e != nil {
			break
		}
		if e = json.Unmarshal(raw, &l); e != nil {
			break
		}
		l.Linked = true
		l.Target = target
		l.Exclude = exclude
		l.Occurrences = count
		l.Available = locationEligible(l, d.Campaign)
		l.Proof = locations.ListProof(l, d.SourceSnapshot)
		d.Linked = append(d.Linked, l)
	}
	if e == nil {
		e = rows.Err()
	}
	rows.Close()
	if e != nil {
		return d, e
	}
	if len(d.Linked) > 200 {
		return d, mediaProblem("This campaign links more than 200 lists; contact an administrator")
	}
	linkedByID := map[int64]locations.List{}
	for _, l := range d.Linked {
		linkedByID[l.ID] = l
	}
	for i, l := range d.Lists {
		if linked, ok := linkedByID[l.ID]; ok {
			d.Lists[i].Linked = true
			d.Lists[i].Target = linked.Target
			d.Lists[i].Exclude = linked.Exclude
			d.Lists[i].Occurrences = linked.Occurrences
		}
	}
	if q.ListID > 0 {
		l, err := locationList(ctx, tx, q.ListID)
		if err != nil {
			return d, err
		}
		if !locationReadable(ctx, tx, l, d.Campaign) {
			return d, services.ErrForbidden
		}
		l.Available = locationEligible(l, d.Campaign)
		if e = tx.QueryRowContext(ctx, `SELECT count(DISTINCT campaign_id) FROM locations.effective_links WHERE list_id=$1 AND NOT is_deleted`, l.ID).Scan(&l.Uses); e != nil {
			return d, e
		}
		if e = tx.QueryRowContext(ctx, `SELECT count(*)FILTER(WHERE NOT is_deleted),count(*)FILTER(WHERE NOT is_deleted AND geog IS NULL),count(*)FILTER(WHERE is_deleted) FROM locations.coverage_points WHERE snapshot_id=$1 AND list_id=$2`, d.SourceSnapshot, l.ID).Scan(&l.Points, &l.Missing, &l.Archived); e != nil {
			return d, e
		}
		d.Selected = &l
		pf := ` FROM locations.coverage_points p WHERE snapshot_id=$1 AND list_id=$2 AND($3='' OR strpos(lower(p.name||' '||p.number||' '||p.address||' '||p.city||' '||p.state||' '||p.postal),lower($3))>0) AND($4='all' OR $4='active' AND NOT p.is_deleted OR $4='archived' AND p.is_deleted OR $4='missing' AND NOT p.is_deleted AND p.geog IS NULL OR $4='duplicates' AND NOT p.is_deleted AND p.identity_key IN(SELECT other.identity_key FROM locations.coverage_points other WHERE other.snapshot_id=$1 AND other.list_id=$2 AND NOT other.is_deleted GROUP BY other.identity_key HAVING count(*)>1))`
		if e = tx.QueryRowContext(ctx, `SELECT count(*)`+pf, d.SourceSnapshot, l.ID, q.PointSearch, q.PointState).Scan(&d.PointTotal); e != nil {
			return d, e
		}
		rows, e = tx.QueryContext(ctx, `WITH page AS MATERIALIZED(SELECT p.id `+pf+` ORDER BY p.id LIMIT 50 OFFSET $5) SELECT `+locationPointJSON+` FROM page CROSS JOIN LATERAL(SELECT * FROM locations.coverage_points p WHERE snapshot_id=$1 AND list_id=$2 AND id=page.id OFFSET 0)p ORDER BY p.id`, d.SourceSnapshot, l.ID, q.PointSearch, q.PointState, (q.PointPage-1)*50)
		if e != nil {
			return d, e
		}
		for rows.Next() {
			var raw []byte
			var p locations.Point
			if e = rows.Scan(&raw); e != nil {
				break
			}
			if e = json.Unmarshal(raw, &p); e != nil {
				break
			}
			p.Proof = locations.PointProof(p, d.SourceSnapshot)
			d.Points = append(d.Points, p)
		}
		if e == nil {
			e = rows.Err()
		}
		rows.Close()
		if e != nil {
			return d, e
		}
		rows, e = tx.QueryContext(ctx, `SELECT id,state,revision,created_at,created_by,document->>'name' FROM locations.imports WHERE campaign_id=$1 AND list_id=$2 ORDER BY id DESC LIMIT 20`, c, l.ID)
		if e != nil {
			return d, e
		}
		for rows.Next() {
			var v locations.Import
			var name sql.NullString
			if e = rows.Scan(&v.ID, &v.State, &v.Revision, &v.CreatedAt, &v.CreatedBy, &name); e != nil {
				break
			}
			v.Name = name.String
			v.ListID = l.ID
			d.Imports = append(d.Imports, v)
		}
		if e == nil {
			e = rows.Err()
		}
		rows.Close()
		if e != nil {
			return d, e
		}
	}
	// Link tokens include tombstones and source duplicate identities, independently of list edits.
	associationRows, err := tx.QueryContext(ctx, `SELECT list_id,role,id,revision,is_deleted,occurrences FROM locations.effective_links WHERE campaign_id=$1`, c)
	if err != nil {
		return d, err
	}
	associations := map[string]string{}
	for associationRows.Next() {
		var id, record, revision, occ int64
		var role string
		var deleted bool
		if e = associationRows.Scan(&id, &role, &record, &revision, &deleted, &occ); e != nil {
			break
		}
		associations[fmt.Sprintf("%d/%s", id, role)] = locationAssociationToken(d.SourceSnapshot, c, id, role, record, revision, deleted, occ)
	}
	if e == nil {
		e = associationRows.Err()
	}
	associationRows.Close()
	if e != nil {
		return d, e
	}
	attach := func(l *locations.List) {
		l.Associations = map[string]string{}
		for _, role := range []string{"target", "exclude"} {
			key := fmt.Sprintf("%d/%s", l.ID, role)
			proof, ok := associations[key]
			if !ok {
				proof = locationAssociationToken(d.SourceSnapshot, c, l.ID, role, 0, 0, true, 0)
			}
			l.Associations[role] = proof
		}
	}
	for i := range d.Lists {
		attach(&d.Lists[i])
	}
	for i := range d.Linked {
		attach(&d.Linked[i])
	}
	if d.Selected != nil {
		attach(d.Selected)
	}
	if d.Selected != nil {
		rows, e := tx.QueryContext(ctx, `SELECT r.actor_id,trim(concat_ws(' ',u.firstname,u.lastname)),r.action,r.reason,r.created_at,r.campaign_id FROM locations.receipts r JOIN users u ON u.id=r.actor_id WHERE r.list_id=$1 ORDER BY r.created_at DESC LIMIT 25`, d.Selected.ID)
		if e != nil {
			return d, e
		}
		for rows.Next() {
			var v locations.Change
			if e = rows.Scan(&v.ActorID, &v.Actor, &v.Action, &v.Reason, &v.CreatedAt, &v.CampaignID); e != nil {
				break
			}
			d.Changes = append(d.Changes, v)
		}
		if e == nil {
			e = rows.Err()
		}
		rows.Close()
		if e != nil {
			return d, e
		}
	}
	return d, tx.Commit()
}
func locationRequire(l locations.List, c models.Campaign, cmd locations.Command) error {
	if !locationEligible(l, c) && l.Scope != "unclassified" {
		return services.ErrForbidden
	}
	if cmd.Proof == "" || cmd.Proof != l.Proof {
		return mediaProblem("This list changed. Refresh and review the current version before saving")
	}
	if l.Scope == "shared" && !cmd.SharedAck {
		return mediaProblem("Confirm this change affects the shared library and all campaigns using it, or create a client copy")
	}
	return nil
}
func locationInput(p locations.Point) []any {
	return []any{p.Name, p.Number, p.Address, p.City, p.State, p.StateID, p.Postal, p.Country, p.Kind, p.MarketID, p.Latitude, p.Longitude}
}
func locationResolveState(ctx context.Context, tx *sql.Tx, p *locations.Point) error {
	if strings.TrimSpace(p.State) == "" {
		return nil
	}
	var id int64
	var code string
	e := tx.QueryRowContext(ctx, `SELECT id,code FROM crm.states WHERE lower(code)=lower($1) OR lower(name)=lower($1) OR id::text=$1 ORDER BY id LIMIT 1`, p.State).Scan(&id, &code)
	if e == sql.ErrNoRows {
		return nil
	}
	if e != nil {
		return e
	}
	p.StateID = &id
	p.State = code
	return nil
}
func locationIdentity(ctx context.Context, tx *sql.Tx, p locations.Point) (string, error) {
	data := locations.PointData(p)
	if p.StateID != nil {
		delete(data, "stateCode")
	}
	var key string
	e := tx.QueryRowContext(ctx, `SELECT locations.identity_key($1::jsonb)`, string(locations.JSON(data))).Scan(&key)
	return key, e
}

func locationAssociationToken(snapshot, c, l int64, role string, id, revision int64, deleted bool, occurrences int64) string {
	return finance.Hash([]any{"locations-association-v1", snapshot, c, l, role, id, revision, deleted, occurrences})
}
func locationCheckAssociation(ctx context.Context, tx *sql.Tx, c int64, cmd locations.Command) error {
	var id, revision, occurrences int64
	deleted := true
	e := tx.QueryRowContext(ctx, `SELECT id,revision,is_deleted,occurrences FROM locations.effective_links WHERE campaign_id=$1 AND list_id=$2 AND role=$3`, c, cmd.ListID, cmd.Role).Scan(&id, &revision, &deleted, &occurrences)
	if e == sql.ErrNoRows && cmd.Action == "unlink" {
		return services.ErrNotFound
	}
	if e != nil && e != sql.ErrNoRows {
		return e
	}
	snapshot, err := locationSnapshot(ctx, tx)
	if err != nil {
		return err
	}
	if cmd.LinkProof != locationAssociationToken(snapshot, c, cmd.ListID, cmd.Role, id, revision, deleted, occurrences) {
		return mediaProblem("This campaign association changed. Refresh before linking or unlinking")
	}
	return nil
}
