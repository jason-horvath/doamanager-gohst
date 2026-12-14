package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"gohst/app/grid"
	"gohst/app/models"
	"gohst/app/services"
	"strings"
	"time"
)

type CampaignGrid struct{ db *sql.DB }

func NewCampaignGrid(db *sql.DB) *CampaignGrid { return &CampaignGrid{db} }

const gridRunColumns = `id,campaign_id,actor_id,revision,source_kind,vendor_id,source_name,destination_name,source_key,destination_key,source_digest,destination_digest,source_book,destination_book,settings,created_at`

var gridRunSummaryColumns = strings.Replace(gridRunColumns, "source_book,destination_book", "source_summary,destination_summary", 1)

func scanGridRun(row scanner) (models.GridRun, error) {
	var r models.GridRun
	var source, destination, settings []byte
	e := row.Scan(&r.ID, &r.CampaignID, &r.ActorID, &r.Revision, &r.SourceKind, &r.VendorID, &r.SourceName, &r.DestinationName, &r.SourceKey, &r.DestinationKey, &r.SourceDigest, &r.DestinationDigest, &source, &destination, &settings, &r.CreatedAt)
	if e != nil {
		return r, e
	}
	if e = json.Unmarshal(source, &r.Source); e != nil {
		return r, e
	}
	if e = json.Unmarshal(destination, &r.Destination); e != nil {
		return r, e
	}
	e = json.Unmarshal(settings, &r.Settings)
	return r, e
}
func gridRun(ctx context.Context, tx *sql.Tx, a models.StaffProfile, c, id int64) (models.GridRun, error) {
	return scanGridRun(tx.QueryRowContext(ctx, `SELECT `+gridRunColumns+` FROM grid.runs WHERE id=$1 AND campaign_id=$2 AND actor_id=$3`, id, c, a.ID))
}
func (r *CampaignGrid) Page(ctx context.Context, a models.StaffProfile, c, id int64, hp int) (models.GridPage, error) {
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	d := models.GridPage{Runs: []models.GridRun{}, Templates: []models.GridTemplate{}, Jobs: []models.GridJob{}, Vendors: []models.FlightOption{}, History: []models.GridEvent{}, HistoryPage: hp}
	tx, e := beginTrackedTx(ctx, r.db, &sql.TxOptions{Isolation: sql.LevelRepeatableRead}, a, "campaign_grid.go.Page")
	if e != nil {
		return d, e
	}
	defer tx.Rollback()
	d.Campaign, e = mediaAccess(ctx, tx, a, c, false)
	if e != nil {
		return d, e
	}
	d.LegacyTemplates, e = gridLegacyTemplates(ctx, tx)
	if e != nil {
		return d, e
	}
	d.LegacyRuns, e = gridLegacyRuns(ctx, tx, c)
	if e != nil {
		return d, e
	}
	d.Layout, d.LayoutRevision, e = gridLayoutDefinition(ctx, tx, c)
	if e != nil && e != sql.ErrNoRows {
		return d, e
	}
	d.LayoutCatalog, e = gridLayoutCatalog(ctx, tx)
	if e != nil {
		return d, e
	}
	if e = tx.QueryRowContext(ctx, `SELECT count(*) FROM grid.runs WHERE campaign_id=$1 AND actor_id=$2`, c, a.ID).Scan(&d.RunsTotal); e != nil {
		return d, e
	}
	if e = tx.QueryRowContext(ctx, `SELECT count(*) FROM grid.layout_events WHERE campaign_id=$1`, c).Scan(&d.LayoutHistoryTotal); e != nil {
		return d, e
	}
	history, e := tx.QueryContext(ctx, `SELECT concat_ws(' ',u.firstname,u.lastname),ev.created_at,ev.before_state,ev.after_state FROM grid.layout_events ev JOIN users u ON u.id=ev.actor_id WHERE campaign_id=$1 ORDER BY ev.id DESC LIMIT 50 OFFSET $2`, c, (hp-1)*50)
	if e != nil {
		return d, e
	}
	for history.Next() {
		var ev models.GridEvent
		ev.Action = "Campaign fields saved"
		if e = history.Scan(&ev.Actor, &ev.CreatedAt, &ev.Before, &ev.After); e != nil {
			history.Close()
			return d, e
		}
		d.LayoutHistory = append(d.LayoutHistory, ev)
	}
	e = history.Err()
	history.Close()
	if e != nil {
		return d, e
	}
	rows, e := tx.QueryContext(ctx, `SELECT `+gridRunSummaryColumns+` FROM grid.runs WHERE campaign_id=$1 AND actor_id=$2 ORDER BY id DESC LIMIT 25 OFFSET $3`, c, a.ID, (hp-1)*25)
	if e != nil {
		return d, e
	}
	for rows.Next() {
		v, err := scanGridRun(rows)
		if err != nil {
			rows.Close()
			return d, err
		}
		v.Source = gridSamples(v.Source)
		v.Destination = gridSamples(v.Destination)
		d.Runs = append(d.Runs, v)
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		return d, e
	}
	tr, e := tx.QueryContext(ctx, `SELECT id,name,vendor_id,source_fingerprint,destination_fingerprint,settings,is_deleted,revision FROM grid.templates ORDER BY is_deleted,name,id`)
	if e != nil {
		return d, e
	}
	for tr.Next() {
		var t models.GridTemplate
		var raw []byte
		if e = tr.Scan(&t.ID, &t.Name, &t.VendorID, &t.SourceFingerprint, &t.DestinationFingerprint, &raw, &t.Deleted, &t.Revision); e != nil {
			break
		}
		if e = json.Unmarshal(raw, &t.Settings); e != nil {
			break
		}
		d.Templates = append(d.Templates, t)
	}
	if e == nil {
		e = tr.Err()
	}
	tr.Close()
	if e != nil {
		return d, e
	}
	vr, e := tx.QueryContext(ctx, `SELECT id::text,name FROM crm.companies WHERE type_id=3 AND NOT is_deleted ORDER BY name,id`)
	if e != nil {
		return d, e
	}
	for vr.Next() {
		var v models.FlightOption
		if e = vr.Scan(&v.Value, &v.Label); e != nil {
			break
		}
		d.Vendors = append(d.Vendors, v)
	}
	if e == nil {
		e = vr.Err()
	}
	vr.Close()
	if e != nil {
		return d, e
	}
	if id > 0 {
		v, err := gridRun(ctx, tx, a, c, id)
		if err != nil {
			return d, err
		}
		d.Run = &v
		if e = tx.QueryRowContext(ctx, `SELECT count(*) FROM grid.jobs WHERE run_id=$1 AND actor_id=$2`, id, a.ID).Scan(&d.JobsTotal); e != nil {
			return d, e
		}
		jobs, err := tx.QueryContext(ctx, `SELECT `+gridJobColumns+` FROM grid.jobs WHERE run_id=$1 AND actor_id=$2 ORDER BY id DESC LIMIT 25 OFFSET $3`, id, a.ID, (hp-1)*25)
		if err != nil {
			return d, err
		}
		for jobs.Next() {
			j, err := scanGridJob(jobs)
			if err != nil {
				jobs.Close()
				return d, err
			}
			d.Jobs = append(d.Jobs, j)
		}
		e = jobs.Err()
		jobs.Close()
		if e != nil {
			return d, e
		}
		if e = tx.QueryRowContext(ctx, `SELECT count(*) FROM grid.events WHERE run_id=$1`, id).Scan(&d.HistoryTotal); e != nil {
			return d, e
		}
		hist, err := tx.QueryContext(ctx, `SELECT ev.action,concat_ws(' ',u.firstname,u.lastname),ev.created_at,ev.before_state,ev.after_state FROM grid.events ev JOIN users u ON u.id=ev.actor_id WHERE run_id=$1 ORDER BY ev.id DESC LIMIT 50 OFFSET $2`, id, (hp-1)*50)
		if err != nil {
			return d, err
		}
		for hist.Next() {
			var ev models.GridEvent
			if e = hist.Scan(&ev.Action, &ev.Actor, &ev.CreatedAt, &ev.Before, &ev.After); e != nil {
				break
			}
			d.History = append(d.History, ev)
		}
		if e == nil {
			e = hist.Err()
		}
		hist.Close()
		if e != nil {
			return d, e
		}
	}
	return d, tx.Commit()
}
func gridSamples(b grid.Book) grid.Book {
	b.Sheets = append([]grid.Sheet{}, b.Sheets...)
	for i := range b.Sheets {
		b.Sheets[i].Rows = b.Sheets[i].Rows[:min(5, len(b.Sheets[i].Rows))]
	}
	return b
}
func (r *CampaignGrid) Create(ctx context.Context, a models.StaffProfile, c int64, key string, run models.GridRun) (models.GridRun, error) {
	tx, e := beginTrackedTx(ctx, r.db, nil, a, "campaign_grid.go.Create")
	if e != nil {
		return run, e
	}
	defer tx.Rollback()
	p, e := mediaAccess(ctx, tx, a, c, true)
	if e != nil {
		return run, e
	}
	if p.RowStatus != 1 {
		return run, services.ErrDeleted
	}
	if run.VendorID > 0 {
		var valid bool
		if e = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM crm.companies WHERE id=$1 AND type_id=3 AND NOT is_deleted)`, run.VendorID).Scan(&valid); e != nil {
			return run, e
		}
		if !valid {
			return run, mediaProblem("Select an active vendor.")
		}
	}
	fingerprint := mediaHash(struct {
		Kind                string
		Vendor              int64
		Source, Destination string
	}{run.SourceKind, run.VendorID, run.SourceDigest, run.DestinationDigest})
	var previous string
	var result []byte
	e = tx.QueryRowContext(ctx, `SELECT fingerprint,result FROM grid.receipts WHERE actor_id=$1 AND campaign_id=$2 AND request_key=$3`, a.ID, c, key).Scan(&previous, &result)
	if e == nil {
		if previous != fingerprint {
			return run, services.ErrConflict
		}
		var id int64
		if e = json.Unmarshal(result, &id); e != nil {
			return run, e
		}
		run, e = gridRun(ctx, tx, a, c, id)
		if e != nil {
			return run, e
		}
		return run, tx.Commit()
	}
	if e != sql.ErrNoRows {
		return run, e
	}
	run, e = scanGridRun(tx.QueryRowContext(ctx, `INSERT INTO grid.runs(campaign_id,actor_id,source_kind,vendor_id,source_name,destination_name,source_key,destination_key,source_digest,destination_digest,source_book,destination_book,settings) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13) RETURNING `+gridRunColumns, c, a.ID, run.SourceKind, run.VendorID, run.SourceName, run.DestinationName, run.SourceKey, run.DestinationKey, run.SourceDigest, run.DestinationDigest, imageJSON(run.Source), imageJSON(run.Destination), imageJSON(run.Settings)))
	if e != nil {
		return run, e
	}
	if _, e = tx.ExecContext(ctx, `INSERT INTO grid.events(run_id,actor_id,action,before_state,after_state) VALUES($1,$2,'captured','{}',$3)`, run.ID, a.ID, imageJSON(map[string]any{"source_kind": run.SourceKind, "source_digest": run.SourceDigest, "destination_digest": run.DestinationDigest, "source_name": run.SourceName})); e != nil {
		return run, e
	}
	if _, e = tx.ExecContext(ctx, `INSERT INTO grid.receipts VALUES($1,$2,$3,$4,$5)`, a.ID, c, key, fingerprint, imageJSON(run.ID)); e != nil {
		return run, e
	}
	return run, tx.Commit()
}
func (r *CampaignGrid) Apply(ctx context.Context, a models.StaffProfile, c, id int64, cmd models.GridCommand) (int64, error) {
	tx, e := beginTrackedTx(ctx, r.db, nil, a, "campaign_grid.go.Apply")
	if e != nil {
		return 0, e
	}
	defer tx.Rollback()
	p, e := mediaAccess(ctx, tx, a, c, true)
	if e != nil {
		return 0, e
	}
	if p.RowStatus != 1 {
		return 0, services.ErrDeleted
	}
	fingerprint := mediaHash(struct {
		Run     int64
		Command models.GridCommand
	}{id, cmd})
	var previous string
	var result []byte
	e = tx.QueryRowContext(ctx, `SELECT fingerprint,result FROM grid.receipts WHERE actor_id=$1 AND campaign_id=$2 AND request_key=$3`, a.ID, c, cmd.RequestKey).Scan(&previous, &result)
	if e == nil {
		if previous != fingerprint {
			return 0, services.ErrConflict
		}
		var out int64
		if e = json.Unmarshal(result, &out); e != nil {
			return 0, e
		}
		return out, tx.Commit()
	}
	if e != sql.ErrNoRows {
		return 0, e
	}
	run, e := gridRun(ctx, tx, a, c, id)
	if e != nil {
		return 0, e
	}
	if run.Revision != cmd.Revision {
		return 0, services.ErrConflict
	}
	if e = grid.Validate(run.Source, run.Destination, cmd.Settings); e != nil {
		return 0, mediaProblem(e.Error())
	}
	out := id
	switch cmd.Action {
	case "save":
		_, e = tx.ExecContext(ctx, `UPDATE grid.runs SET settings=$2,revision=revision+1,updated_at=clock_timestamp() WHERE id=$1`, id, imageJSON(cmd.Settings))
	case "save-template":
		e = tx.QueryRowContext(ctx, `INSERT INTO grid.templates(name,vendor_id,source_fingerprint,destination_fingerprint,settings,created_by,updated_by) VALUES($1,$2,$3,$4,$5,$6,$6) RETURNING id`, cmd.Name, run.VendorID, grid.Fingerprint(run.Source.Sheets[cmd.Settings.SourceSheet].Headers), grid.Fingerprint(run.Destination.Sheets[cmd.Settings.DestinationSheet].Headers), imageJSON(cmd.Settings), a.ID).Scan(&out)
	case "use-legacy-template":
		templates, err := gridLegacyTemplates(ctx, tx)
		if err != nil {
			return 0, err
		}
		var selected *models.GridLegacyTemplate
		for i := range templates {
			if templates[i].ID == cmd.TemplateID {
				selected = &templates[i]
				break
			}
		}
		if selected == nil {
			return 0, sql.ErrNoRows
		}
		source := run.Source.Sheets[cmd.Settings.SourceSheet]
		destination := run.Destination.Sheets[cmd.Settings.DestinationSheet]
		if selected.SourceFingerprint != "" && selected.SourceFingerprint != grid.Fingerprint(source.Headers) || selected.DestinationFingerprint != "" && selected.DestinationFingerprint != grid.Fingerprint(destination.Headers) {
			return 0, mediaProblem("The original template belongs to different source or destination headers.")
		}
		settings := cmd.Settings
		settings.Mappings = grid.Propose(source, destination, selected.Mappings)
		settings.Aliases = selected.Aliases
		for i := range settings.Mappings {
			settings.Mappings[i].Approved = false
			settings.Mappings[i].Origin = "original_template_review"
		}
		_, e = tx.ExecContext(ctx, `UPDATE grid.runs SET settings=$2,revision=revision+1,updated_at=clock_timestamp() WHERE id=$1`, id, imageJSON(settings))
	case "use-template":
		var raw []byte
		var src, dst string
		e = tx.QueryRowContext(ctx, `SELECT settings,source_fingerprint,destination_fingerprint FROM grid.templates WHERE id=$1 AND NOT is_deleted AND (vendor_id=0 OR vendor_id=$2) FOR SHARE`, cmd.TemplateID, run.VendorID).Scan(&raw, &src, &dst)
		if e != nil {
			return 0, e
		}
		if src != grid.Fingerprint(run.Source.Sheets[cmd.Settings.SourceSheet].Headers) || dst != grid.Fingerprint(run.Destination.Sheets[cmd.Settings.DestinationSheet].Headers) {
			return 0, mediaProblem("This template belongs to different source or destination headers. Inspect and map the current sheets instead.")
		}
		var settings grid.Settings
		if e = json.Unmarshal(raw, &settings); e != nil {
			return 0, e
		}
		settings.SourceSheet = cmd.Settings.SourceSheet
		settings.DestinationSheet = cmd.Settings.DestinationSheet
		_, e = tx.ExecContext(ctx, `UPDATE grid.runs SET settings=$2,revision=revision+1,updated_at=clock_timestamp() WHERE id=$1`, id, imageJSON(settings))
	case "archive-template", "restore-template":
		res, err := tx.ExecContext(ctx, `UPDATE grid.templates SET is_deleted=$3,revision=revision+1,updated_by=$4,updated_at=clock_timestamp() WHERE id=$1 AND revision=$2`, cmd.TemplateID, cmd.TemplateRevision, cmd.Action == "archive-template", a.ID)
		if err != nil {
			return 0, err
		}
		n, _ := res.RowsAffected()
		if n != 1 {
			return 0, services.ErrConflict
		}
		out = cmd.TemplateID
	case "export":
		if !grid.HasMapping(cmd.Settings) {
			return 0, mediaProblem("Map and approve at least one destination column.")
		}
		source := run.Source.Sheets[cmd.Settings.SourceSheet]
		destination, _ := grid.Destination(run.Destination.Sheets[cmd.Settings.DestinationSheet], cmd.Settings)
		if _, _, err := grid.Transform(source, destination, cmd.Settings, 1); err != nil {
			return 0, mediaProblem(err.Error())
		}
		if _, e = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(617230471,$1::int)`, a.ID); e != nil {
			return 0, e
		}
		var active int
		if e = tx.QueryRowContext(ctx, `SELECT count(*) FROM grid.jobs WHERE actor_id=$1 AND state IN('queued','running')`, a.ID).Scan(&active); e != nil {
			return 0, e
		}
		if active >= 3 {
			return 0, mediaProblem("Three exports are already active. Wait or cancel one before starting another.")
		}
		e = tx.QueryRowContext(ctx, `INSERT INTO grid.jobs(run_id,actor_id,auth_version,revision,settings,total,format) VALUES($1,$2,$3,$4,$5,$6,$7) RETURNING id`, id, a.ID, a.AuthVersion, run.Revision, imageJSON(cmd.Settings), len(run.Source.Sheets[cmd.Settings.SourceSheet].Rows), cmd.Settings.Format).Scan(&out)
	default:
		return 0, services.ErrInvalidFilter
	}
	if e != nil {
		return 0, e
	}
	if _, e = tx.ExecContext(ctx, `INSERT INTO grid.events(run_id,template_id,actor_id,action,before_state,after_state) VALUES($1,$2,$3,$4,$5,$6)`, id, cmd.TemplateID, a.ID, cmd.Action, imageJSON(run.Settings), imageJSON(cmd)); e != nil {
		return 0, e
	}
	if _, e = tx.ExecContext(ctx, `INSERT INTO grid.receipts VALUES($1,$2,$3,$4,$5)`, a.ID, c, cmd.RequestKey, fingerprint, imageJSON(out)); e != nil {
		return 0, e
	}
	return out, tx.Commit()
}

const gridJobColumns = `id,run_id,actor_id,auth_version,revision,settings,state,processed,total,format,asset,storage_key,error,attempts,created_at`

func scanGridJob(row scanner) (models.GridJob, error) {
	var j models.GridJob
	var settings, asset []byte
	e := row.Scan(&j.ID, &j.RunID, &j.ActorID, &j.AuthVersion, &j.Revision, &settings, &j.State, &j.Processed, &j.Total, &j.Format, &asset, &j.Key, &j.Error, &j.Attempts, &j.CreatedAt)
	if e == nil {
		e = json.Unmarshal(settings, &j.Settings)
	}
	if e == nil {
		e = json.Unmarshal(asset, &j.Asset)
	}
	return j, e
}
func (r *CampaignGrid) Job(ctx context.Context, a models.StaffProfile, c, run, id int64) (models.GridJob, error) {
	tx, e := beginTrackedTx(ctx, r.db, nil, a, "campaign_grid.go.Job")
	if e != nil {
		return models.GridJob{}, e
	}
	defer tx.Rollback()
	if _, e = mediaAccess(ctx, tx, a, c, false); e != nil {
		return models.GridJob{}, e
	}
	if _, e = gridRun(ctx, tx, a, c, run); e != nil {
		return models.GridJob{}, e
	}
	j, e := scanGridJob(tx.QueryRowContext(ctx, `SELECT `+gridJobColumns+` FROM grid.jobs WHERE id=$1 AND run_id=$2 AND actor_id=$3`, id, run, a.ID))
	if e != nil {
		return j, e
	}
	return j, tx.Commit()
}
func (r *CampaignGrid) Cancel(ctx context.Context, a models.StaffProfile, c, run, id int64) error {
	tx, e := beginTrackedTx(ctx, r.db, nil, a, "campaign_grid.go.Cancel")
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if _, e = mediaAccess(ctx, tx, a, c, false); e != nil {
		return e
	}
	if _, e = gridRun(ctx, tx, a, c, run); e != nil {
		return e
	}
	res, e := tx.ExecContext(ctx, `UPDATE grid.jobs SET state='cancelled',updated_at=clock_timestamp() WHERE id=$1 AND run_id=$2 AND actor_id=$3 AND state IN('queued','running')`, id, run, a.ID)
	if e != nil {
		return e
	}
	n, _ := res.RowsAffected()
	if n != 1 {
		return services.ErrConflict
	}
	if _, e = tx.ExecContext(ctx, `INSERT INTO grid.events(run_id,actor_id,action,before_state,after_state) VALUES($1,$2,'export-cancelled','{}',$3)`, run, a.ID, imageJSON(map[string]any{"job_id": id})); e != nil {
		return e
	}
	return tx.Commit()
}
func (r *CampaignGrid) Claim(ctx context.Context) (models.GridJob, error) {
	return scanGridJob(trackedQueryRow(ctx, r.db, nil, "postgres.campaign_grid.go.Claim", `UPDATE grid.jobs SET state='running',attempts=attempts+1,lease_until=clock_timestamp()+interval '3 minutes',updated_at=clock_timestamp() WHERE id=(SELECT id FROM grid.jobs WHERE state='queued' OR state='running' AND lease_until<clock_timestamp() ORDER BY id LIMIT 1 FOR UPDATE SKIP LOCKED) RETURNING `+gridJobColumns))
}
func (r *CampaignGrid) Finish(ctx context.Context, j models.GridJob, asset models.FlightAsset, message string) error {
	tx, e := beginTrackedTx(ctx, r.db, nil, j, "campaign_grid.go.Finish")
	if e != nil {
		return e
	}
	defer tx.Rollback()
	state := "ready"
	if message != "" {
		state = "failed"
	}
	res, e := tx.ExecContext(ctx, `UPDATE grid.jobs SET state=$3,asset=$4,storage_key=$5,error=$6,processed=CASE WHEN $3='ready' THEN total ELSE processed END,updated_at=clock_timestamp() WHERE id=$1 AND attempts=$2 AND state='running'`, j.ID, j.Attempts, state, imageJSON(asset), asset.StorageKey, message)
	if e != nil {
		return e
	}
	n, _ := res.RowsAffected()
	if n != 1 {
		return services.ErrConflict
	}
	if _, e = tx.ExecContext(ctx, `INSERT INTO grid.events(run_id,actor_id,action,before_state,after_state) VALUES($1,$2,$3,'{}',$4)`, j.RunID, j.ActorID, "export-"+state, imageJSON(map[string]any{"job_id": j.ID, "digest": asset.Digest, "error": message})); e != nil {
		return e
	}
	if state == "ready" {
		var campaign int64
		if e = tx.QueryRowContext(ctx, `SELECT campaign_id FROM grid.runs WHERE id=$1`, j.RunID).Scan(&campaign); e != nil {
			return e
		}
		_, e = PublishActivity(ctx, tx, models.ActivityDraft{OperationKey: fmt.Sprintf("grid-export:%d", j.ID), EventType: "proposal_grid_exported", Category: "sales", CampaignID: campaign, SubjectType: "proposal", SubjectID: campaign, ActorID: j.ActorID, Title: "Proposal workbook exported", Summary: fmt.Sprintf("%d reviewed rows · %s", j.Total, j.Format), Metadata: map[string]any{"gridRunId": j.RunID, "gridJobId": j.ID}})
		if e != nil {
			return e
		}
	}
	return tx.Commit()
}
func (r *CampaignGrid) Alive(ctx context.Context, j models.GridJob) error {
	tx, e := beginTrackedTx(ctx, r.db, nil, j, "campaign_grid.go.Alive")
	if e != nil {
		return e
	}
	defer tx.Rollback()
	var c int64
	if e = tx.QueryRowContext(ctx, `SELECT campaign_id FROM grid.runs WHERE id=$1`, j.RunID).Scan(&c); e != nil {
		return e
	}
	if _, e = mediaAccess(ctx, tx, models.StaffProfile{ID: j.ActorID, Role: "admin", AuthVersion: j.AuthVersion}, c, false); e != nil {
		return e
	}
	var live bool
	e = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM grid.jobs WHERE id=$1 AND attempts=$2 AND state='running' AND lease_until>clock_timestamp())`, j.ID, j.Attempts).Scan(&live)
	if e != nil {
		return e
	}
	if !live {
		return services.ErrConflict
	}
	return tx.Commit()
}
func (r *CampaignGrid) Progress(ctx context.Context, j models.GridJob, count int64) error {
	_, e := trackedExec(ctx, r.db, j, "postgres.campaign_grid.go.Progress", `UPDATE grid.jobs SET processed=$3,lease_until=clock_timestamp()+interval '3 minutes',updated_at=clock_timestamp() WHERE id=$1 AND attempts=$2 AND state='running'`, j.ID, j.Attempts, count)
	return e
}
func (r *CampaignGrid) RawRun(ctx context.Context, id int64) (models.GridRun, error) {
	return scanGridRun(r.db.QueryRowContext(ctx, `SELECT `+gridRunColumns+` FROM grid.runs WHERE id=$1`, id))
}
