package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"github.com/lib/pq"
	"gohst/app/grid"
	"gohst/app/locations"
	"gohst/app/models"
	"gohst/app/services"
	"strings"
)

func (r *Locations) SaveUpload(ctx context.Context, a models.StaffProfile, c int64, cmd locations.Command, file models.FlightAsset, book grid.Book) (locations.Result, error) {
	out := locations.Result{ListID: cmd.ListID}
	tx, e := beginTrackedTx(ctx, r.db, nil, a, "locations.upload")
	if e != nil {
		return out, e
	}
	defer tx.Rollback()
	campaign, e := mediaAccess(ctx, tx, a, c, true)
	if e != nil {
		return out, e
	}
	if _, e = tx.ExecContext(ctx, `SELECT set_config('record_audit.campaign_id',$1,true)`, fmt.Sprint(c)); e != nil {
		return out, e
	}
	cmd.Action = "upload:" + file.Digest
	_, digest, replay, e := locationReceipt(ctx, tx, a, c, cmd)
	if e != nil {
		return out, e
	}
	if replay {
		var raw []byte
		e = tx.QueryRowContext(ctx, `SELECT result FROM locations.receipts WHERE actor_id=$1 AND request_key=$2`, a.ID, cmd.RequestKey).Scan(&raw)
		if e != nil {
			return out, e
		}
		e = json.Unmarshal(raw, &out)
		return out, e
	}
	if e = locationLock(ctx, tx, cmd.ListID); e != nil {
		return out, e
	}
	l, e := locationList(ctx, tx, cmd.ListID)
	if e != nil {
		return out, e
	}
	if !locationReadable(ctx, tx, l, campaign) || !locationEligible(l, campaign) {
		return out, services.ErrForbidden
	}
	if l.Deleted || l.Proof != cmd.Proof {
		return out, mediaProblem("List changed or was archived. Refresh before uploading")
	}
	doc := struct {
		models.FlightAsset
		Key string `json:"storage_key"`
	}{file, file.StorageKey}
	e = tx.QueryRowContext(ctx, `INSERT INTO locations.imports(campaign_id,list_id,request_key,file_digest,document,source_book,basis)VALUES($1,$2,$3,$4,$5::jsonb,$6::jsonb,$7)RETURNING id`, c, l.ID, cmd.RequestKey, file.Digest, string(locations.JSON(doc)), string(locations.JSON(book)), l.Proof).Scan(&out.ImportID)
	if e != nil {
		return out, e
	}
	out.Message = "File saved privately. Map columns and review every row before applying"
	return locationFinish(ctx, tx, a, cmd, digest, out)
}
func locationImport(ctx context.Context, tx *sql.Tx, c, id int64) (locations.Import, error) {
	v := locations.Import{Rows: []locations.ImportRow{}, All: []locations.ImportRow{}, Sheets: []locations.Sheet{}}
	var doc, book, mapping, preview []byte
	e := tx.QueryRowContext(ctx, `SELECT id,campaign_id,list_id,state,request_key,file_digest,document,source_book,worksheet,mapping,mode,basis,payload,revision,created_at,created_by FROM locations.imports WHERE campaign_id=$1 AND id=$2`, c, id).Scan(&v.ID, &v.CampaignID, &v.ListID, &v.State, &v.RequestKey, &v.Digest, &doc, &book, &v.Worksheet, &mapping, &v.Mode, &v.Basis, &preview, &v.Revision, &v.CreatedAt, &v.CreatedBy)
	if e != nil {
		return v, e
	}
	if e = json.Unmarshal(doc, &v.File); e != nil {
		return v, e
	}
	var key struct {
		Key string `json:"storage_key"`
	}
	if e = json.Unmarshal(doc, &key); e != nil {
		return v, e
	}
	v.File.StorageKey = key.Key
	v.Name = v.File.Name
	if e = json.Unmarshal(book, &v.Book); e != nil {
		return v, e
	}
	if e = json.Unmarshal(mapping, &v.Mapping); e != nil {
		return v, e
	}
	var payload struct {
		Rows []locations.ImportRow `json:"rows"`
	}
	if e = json.Unmarshal(preview, &payload); e != nil {
		return v, e
	}
	v.All = payload.Rows
	for _, s := range v.Book.Sheets {
		v.Sheets = append(v.Sheets, locations.Sheet{Name: s.Name, Headers: s.Headers, Rows: len(s.Rows)})
	}
	if len(v.Mapping) == 0 && len(v.Book.Sheets) > 0 {
		v.Mapping = locations.GuessMapping(v.Book.Sheets[0].Headers)
	}
	for _, r := range v.All {
		v.Total++
		if r.Duplicate {
			v.Duplicates++
		}
		if len(r.Issues) > 0 {
			v.Invalid++
		}
		switch r.Action {
		case "add":
			v.Add++
		case "update":
			v.Update++
		case "skip":
			v.Skip++
		}
	}
	return v, nil
}
func (r *Locations) Import(ctx context.Context, a models.StaffProfile, c, id int64, page int) (locations.Import, error) {
	tx, e := beginTrackedTx(ctx, r.db, &sql.TxOptions{Isolation: sql.LevelRepeatableRead}, a, "locations.read")
	if e != nil {
		return locations.Import{}, e
	}
	defer tx.Rollback()
	campaign, e := mediaAccess(ctx, tx, a, c, false)
	if e != nil {
		return locations.Import{}, e
	}
	v, e := locationImport(ctx, tx, c, id)
	if e != nil {
		return v, e
	}
	v.List, e = locationList(ctx, tx, v.ListID)
	if e != nil {
		return v, e
	}
	if !locationReadable(ctx, tx, v.List, campaign) {
		return v, services.ErrForbidden
	}
	start := min((page-1)*50, len(v.All))
	v.Rows = append(v.Rows, v.All[start:min(start+50, len(v.All))]...)
	return v, tx.Commit()
}
func locationReview(ctx context.Context, tx *sql.Tx, l locations.List, v locations.Import, cmd locations.Command) ([]locations.ImportRow, error) {
	rows, e := locations.ParseRows(v.Book, cmd.Worksheet, cmd.Mapping)
	if e != nil {
		return nil, mediaProblem(e.Error())
	}
	states := map[string]struct {
		ID   int64
		Code string
	}{}
	sr, e := tx.QueryContext(ctx, `SELECT id,code,name FROM crm.states`)
	if e != nil {
		return nil, e
	}
	for sr.Next() {
		var id int64
		var code, name string
		if e = sr.Scan(&id, &code, &name); e != nil {
			break
		}
		s := struct {
			ID   int64
			Code string
		}{id, code}
		states[strings.ToLower(code)] = s
		states[strings.ToLower(name)] = s
		states[fmt.Sprint(id)] = s
	}
	if e == nil {
		e = sr.Err()
	}
	sr.Close()
	if e != nil {
		return nil, e
	}
	data := []map[string]any{}
	for i := range rows {
		p := &rows[i].Point
		p.ListID = l.ID
		if s, ok := states[strings.ToLower(p.State)]; ok {
			p.StateID = &s.ID
			p.State = s.Code
		}
		d := locations.PointData(*p)
		if p.StateID != nil {
			delete(d, "stateCode")
		}
		data = append(data, d)
	}
	keys, e := tx.QueryContext(ctx, `SELECT ordinality,locations.identity_key(value) FROM jsonb_array_elements($1::jsonb)WITH ORDINALITY`, string(locations.JSON(data)))
	if e != nil {
		return nil, e
	}
	allKeys := []string{}
	for keys.Next() {
		var n int
		var key string
		if e = keys.Scan(&n, &key); e != nil {
			break
		}
		rows[n-1].Point.Identity = key
		allKeys = append(allKeys, key)
	}
	if e == nil {
		e = keys.Err()
	}
	keys.Close()
	if e != nil {
		return nil, e
	}
	existing := map[string]struct {
		P locations.Point
		N int
	}{}
	var snapshot int64
	snapshot, e = locationSnapshot(ctx, tx)
	if e != nil {
		return nil, e
	}

	er, e := tx.QueryContext(ctx, `SELECT DISTINCT ON(p.identity_key) `+locationPointJSON+`,count(*)OVER(PARTITION BY p.identity_key) FROM locations.coverage_points p WHERE snapshot_id=coalesce((SELECT snapshot_id FROM rfp_coverage.import),0) AND list_id=$1 AND NOT p.is_deleted AND p.identity_key=ANY($2) ORDER BY p.identity_key,p.id`, l.ID, pq.Array(allKeys))
	if e != nil {
		return nil, e
	}
	for er.Next() {
		var raw []byte
		var n int
		var p locations.Point
		if e = er.Scan(&raw, &n); e != nil {
			break
		}
		if e = json.Unmarshal(raw, &p); e != nil {
			break
		}
		p.Proof = locations.PointProof(p, snapshot)
		existing[p.Identity] = struct {
			P locations.Point
			N int
		}{p, n}
	}
	if e == nil {
		e = er.Err()
	}
	er.Close()
	if e != nil {
		return nil, e
	}
	seen := map[string]bool{}
	for i := range rows {
		row := &rows[i]
		key := row.Point.Identity
		if len(row.Issues) > 0 {
			row.Action = "invalid"
			continue
		}
		if seen[key] {
			row.Action = "skip"
			row.Duplicate = true
			continue
		}
		seen[key] = true
		if match, ok := existing[key]; ok {
			row.Duplicate = true
			row.ExistingID = match.P.ID
			row.ExistingRevision = match.P.Revision
			row.ExistingProof = match.P.Proof
			row.Action = "skip"
			if cmd.Mode == "update" {
				if match.N != 1 {
					row.Action = "invalid"
					row.Issues = append(row.Issues, "Multiple existing records match this identity; resolve duplicates before updating")
				} else {
					row.Action = "update"
					row.Point = locations.MergeMappedPoint(match.P, row.Point, cmd.Mapping)
					row.Point.ID = match.P.ID
				}
			}
		}
	}
	return rows, nil
}
func (r *Locations) locationImportCommand(ctx context.Context, tx *sql.Tx, a models.StaffProfile, c int64, l locations.List, cmd locations.Command) (locations.Result, error) {
	out := locations.Result{ListID: l.ID, ImportID: cmd.ImportID}
	v, e := locationImport(ctx, tx, c, cmd.ImportID)
	if e != nil {
		return out, e
	}
	if v.ListID != l.ID {
		return out, services.ErrNotFound
	}
	if v.Revision != cmd.Revision {
		return out, mediaProblem("Import draft changed. Reload its current review")
	}
	if v.State == "applied" || v.State == "cancelled" {
		return out, mediaProblem("This import is already finalized")
	}
	if cmd.Action == "cancel_import" {
		_, e = tx.ExecContext(ctx, `UPDATE locations.imports SET state='cancelled' WHERE id=$1`, v.ID)
		out.Message = "Import cancelled; original upload retained"
		return out, e
	}
	if l.Deleted {
		return out, mediaProblem("Restore the list before importing")
	}
	if cmd.Action == "review_import" {
		if cmd.Mode != "skip" && cmd.Mode != "update" {
			return out, services.ErrInvalidFilter
		}
		rows, err := locationReview(ctx, tx, l, v, cmd)
		if err != nil {
			return out, err
		}
		_, e = tx.ExecContext(ctx, `UPDATE locations.imports SET state='reviewed',worksheet=$2,mapping=$3::jsonb,mode=$4,basis=$5,payload=$6::jsonb WHERE id=$1`, v.ID, cmd.Worksheet, string(locations.JSON(cmd.Mapping)), cmd.Mode, l.Proof, string(locations.JSON(map[string]any{"rows": rows})))
		out.Message = "Import reviewed. Check counts and row issues before applying"
		return out, e
	}
	if v.State != "reviewed" || !cmd.Reviewed {
		return out, mediaProblem("Review the mapped import and explicitly confirm application")
	}
	if v.Basis != l.Proof {
		return out, mediaProblem("Locations changed since this preview. Review the import again")
	}
	if v.Invalid > 0 {
		return out, mediaProblem("Correct invalid rows and upload again, or change mappings and review; nothing was imported")
	}
	updates := []int64{}
	add := []locations.Point{}
	update := []locations.Point{}
	for _, row := range v.All {
		if row.Action == "add" {
			add = append(add, row.Point)
		}
		if row.Action == "update" {
			updates = append(updates, row.Point.ID)
			update = append(update, row.Point)
		}
	}
	if len(updates) > 0 {
		if e = locationPromotePoints(ctx, tx, a, l.ID, updates); e != nil {
			return out, e
		}
	}
	cols := `(id bigint,name text,number text,address text,city text,state text,state_id bigint,postal text,country text,kind integer,market_id bigint,latitude double precision,longitude double precision,identity text,coordinate_origin text,geocode_id bigint)`
	if len(add) > 0 {
		_, e = tx.ExecContext(ctx, `INSERT INTO locations.points(list_id,name,number,address,city,state,state_id,postal,country,kind,market_id,latitude,longitude,identity_key,coordinate_origin)SELECT $2,name,number,address,city,state,state_id,postal,country,kind,market_id,latitude,longitude,identity,'imported' FROM jsonb_to_recordset($1::jsonb)j`+cols, string(locations.JSON(add)), l.ID)
		if e != nil {
			return out, e
		}
	}
	if len(update) > 0 {
		_, e = tx.ExecContext(ctx, `UPDATE locations.points p SET name=j.name,number=j.number,address=j.address,city=j.city,state=j.state,state_id=j.state_id,postal=j.postal,country=j.country,kind=j.kind,market_id=j.market_id,latitude=j.latitude,longitude=j.longitude,identity_key=j.identity,coordinate_origin=coalesce(nullif(j.coordinate_origin,''),'imported'),geocode_id=j.geocode_id FROM jsonb_to_recordset($1::jsonb)j`+cols+` WHERE p.id=j.id AND p.list_id=$2`, string(locations.JSON(update)), l.ID)
		if e != nil {
			return out, e
		}
	}
	_, e = tx.ExecContext(ctx, `UPDATE locations.imports SET state='applied' WHERE id=$1`, v.ID)
	out.Changed = len(add) + len(update)
	out.Message = fmt.Sprintf("Import applied atomically: %d added, %d updated, %d skipped", len(add), len(update), v.Skip)
	return out, e
}
func (r *Locations) Export(ctx context.Context, a models.StaffProfile, c, id int64) ([]locations.Point, error) {
	out := []locations.Point{}
	tx, e := beginTrackedTx(ctx, r.db, &sql.TxOptions{Isolation: sql.LevelRepeatableRead}, a, "locations.read")
	if e != nil {
		return out, e
	}
	defer tx.Rollback()
	campaign, e := mediaAccess(ctx, tx, a, c, false)
	if e != nil {
		return out, e
	}
	l, e := locationList(ctx, tx, id)
	if e != nil {
		return out, e
	}
	if !locationReadable(ctx, tx, l, campaign) {
		return out, services.ErrForbidden
	}
	rows, e := tx.QueryContext(ctx, `SELECT `+locationPointJSON+` FROM locations.coverage_points p WHERE snapshot_id=coalesce((SELECT snapshot_id FROM rfp_coverage.import),0) AND list_id=$1 AND NOT is_deleted ORDER BY id LIMIT 100001`, id)
	if e != nil {
		return out, e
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
		out = append(out, p)
	}
	if e == nil {
		e = rows.Err()
	}
	rows.Close()
	if e != nil {
		return out, e
	}
	if len(out) > 100000 {
		return nil, mediaProblem("Export exceeds 100,000 active locations; no partial file was generated")
	}
	return out, tx.Commit()
}
