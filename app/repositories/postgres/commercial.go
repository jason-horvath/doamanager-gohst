package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"github.com/lib/pq"
	"gohst/app/commercial"
	"gohst/app/models"
	"gohst/app/services"
	"strconv"
	"time"
)

type Commercials struct{ db *sql.DB }

func NewCommercials(db *sql.DB) *Commercials { return &Commercials{db} }
func commercialError(message string) error {
	return &commercial.Invalid{Fields: map[string]string{"_form": message}}
}
func commercialState(ctx context.Context, tx *sql.Tx, a models.StaffProfile, c int64, page int) (commercial.Workspace, error) {
	w := commercial.Workspace{Fields: map[string]string{}, Labels: map[string]string{}, Options: map[string][]commercial.Option{}, Markets: []int64{}, Audiences: []commercial.Audience{}, Versions: []commercial.Version{}}
	p, e := mediaAccess(ctx, tx, a, c, false)
	if e != nil {
		return w, e
	}
	w.Campaign = p
	var raw []byte
	var parent, brief, formats, markets, audiences, deadlines, pdf int64
	var snapshots []byte
	e = tx.QueryRowContext(ctx, `SELECT e.data,coalesce(n.revision,0),b.revision,coalesce(f.revision,0),coalesce(m.revision,0),coalesce(ad.revision,0),coalesce(d.revision,0),coalesce(ps.revision,0),EXISTS(SELECT 1 FROM campaign_catalog.import),jsonb_build_array(e.snapshot_id,(SELECT snapshot_id FROM grid_source.import),(SELECT snapshot_id FROM campaign_catalog.import),(SELECT snapshot_id FROM rfp_coverage.import),(SELECT snapshot_id FROM planner.source_import)) FROM campaign.effective e JOIN legacy.current_snapshot s ON s.snapshot_id=e.snapshot_id JOIN campaign.briefs b ON b.campaign_id=e.source_id LEFT JOIN campaign.records n ON n.campaign_id=e.source_id LEFT JOIN campaign.format_preferences f ON f.campaign_id=e.source_id LEFT JOIN campaign.market_preferences m ON m.campaign_id=e.source_id LEFT JOIN campaign.audience_preferences ad ON ad.campaign_id=e.source_id LEFT JOIN rfp.campaign_settings d ON d.campaign_id=e.source_id LEFT JOIN campaign_pdf.settings ps ON ps.campaign_id=e.source_id WHERE e.source_id=$1`, c).Scan(&raw, &parent, &brief, &formats, &markets, &audiences, &deadlines, &pdf, &w.CatalogAvailable, &snapshots)
	if e != nil {
		return w, e
	}
	values := contractValues(raw)
	// The PDF screen retains ownership of its format preference; use its current
	// value here too and update that same record inside a reviewed commercial save.
	var pdfFormat string
	e = tx.QueryRowContext(ctx, `SELECT format FROM campaign_pdf.settings WHERE campaign_id=$1`, c).Scan(&pdfFormat)
	if e != nil && e != sql.ErrNoRows {
		return w, e
	}
	if e == nil {
		values["agencyBillboardIdDisplayFormat"] = pdfFormat
	}
	for _, k := range commercial.ReadableKeys() {
		w.Fields[k] = commercial.Comparable(k, values[k])
	}
	w.Fields["version"] = strconv.Itoa(p.Version)
	w.Fields["rowStatus"] = strconv.Itoa(p.RowStatus)
	w.Revision = parent
	var mids pq.Int64Array
	e = tx.QueryRowContext(ctx, `SELECT coalesce(array_agg(id ORDER BY first_order,id),'{}') FROM(SELECT market_id id,min(sort_order)first_order FROM readmodel.effective_campaign_markets m JOIN legacy.current_snapshot s ON s.snapshot_id=m.snapshot_id WHERE m.campaign_id=$1 AND market_id>0 GROUP BY market_id)x`, c).Scan(&mids)
	if e != nil {
		return w, e
	}
	w.Markets = append(w.Markets, mids...)
	rows, e := tx.QueryContext(ctx, `SELECT data FROM campaign.effective_audiences WHERE campaign_id=$1 ORDER BY id`, c)
	if e != nil {
		return w, e
	}
	for rows.Next() {
		var data []byte
		if e = rows.Scan(&data); e != nil {
			break
		}
		v := contractValues(data)
		var audience commercial.Audience
		audience.ID = commercial.ID(v["demoId"])
		audience.Sex = int(commercial.ID(v["sex"]))
		audience.Metrics = splitMetrics(v["values"])
		w.Audiences = append(w.Audiences, audience)
	}
	if e == nil {
		e = rows.Err()
	}
	rows.Close()
	if e != nil {
		return w, e
	}
	if e = commercialOptions(ctx, tx, &w); e != nil {
		return w, e
	}
	w.Proof = mediaHash([]any{p, parent, brief, formats, markets, audiences, deadlines, pdf, snapshots, w.Fields, w.Markets, w.Audiences, w.Labels})
	e = tx.QueryRowContext(ctx, `SELECT count(*) FROM campaign.versions WHERE campaign_id=$1`, c).Scan(&w.VersionTotal)
	if e != nil {
		return w, e
	}
	rows, e = tx.QueryContext(ctx, `SELECT v.id,v.number,coalesce(v.actor_id,0),coalesce(concat_ws(' ',u.firstname,u.lastname),'Source / system'),v.created_at,v.reason,v.digest,v.summary,v.fields FROM campaign.versions v LEFT JOIN users u ON u.id=v.actor_id WHERE campaign_id=$1 ORDER BY v.number DESC LIMIT 20 OFFSET $2`, c, (page-1)*20)
	if e != nil {
		return w, e
	}
	for rows.Next() {
		var v commercial.Version
		var summary, fields []byte
		e = rows.Scan(&v.ID, &v.Number, &v.ActorID, &v.Actor, &v.At, &v.Reason, &v.Digest, &summary, &fields)
		if e != nil {
			break
		}
		if e = json.Unmarshal(summary, &v.Summary); e != nil {
			break
		}
		v.Fields = contractValues(fields)
		w.Versions = append(w.Versions, v)
	}
	if e == nil {
		e = rows.Err()
	}
	rows.Close()
	return w, e
}
func (r *Commercials) Workspace(ctx context.Context, a models.StaffProfile, c int64, page int) (commercial.Workspace, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	tx, e := beginTrackedTx(ctx, r.db, &sql.TxOptions{Isolation: sql.LevelRepeatableRead}, a, "commercial.read")
	if e != nil {
		return commercial.Workspace{}, e
	}
	defer tx.Rollback()
	if _, e = tx.ExecContext(ctx, `SET LOCAL jit=off`); e != nil {
		return commercial.Workspace{}, e
	}
	w, e := commercialState(ctx, tx, a, c, page)
	if e != nil {
		return w, e
	}
	return w, tx.Commit()
}
func (r *Commercials) Version(ctx context.Context, a models.StaffProfile, c int64, number int) (commercial.Version, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	var v commercial.Version
	tx, e := beginTrackedTx(ctx, r.db, nil, a, "commercial.version.read")
	if e != nil {
		return v, e
	}
	defer tx.Rollback()
	if _, e = mediaAccess(ctx, tx, a, c, false); e != nil {
		return v, e
	}
	var summary, fields []byte
	e = tx.QueryRowContext(ctx, `SELECT v.id,v.number,coalesce(v.actor_id,0),coalesce(concat_ws(' ',u.firstname,u.lastname),''),v.created_at,v.reason,v.digest,v.summary,v.fields,v.payload FROM campaign.versions v LEFT JOIN users u ON u.id=v.actor_id WHERE v.campaign_id=$1 AND v.number=$2`, c, number).Scan(&v.ID, &v.Number, &v.ActorID, &v.Actor, &v.At, &v.Reason, &v.Digest, &summary, &fields, &v.Payload)
	if e != nil {
		return v, e
	}
	if e = json.Unmarshal(summary, &v.Summary); e != nil {
		return v, e
	}
	v.Fields = contractValues(fields)
	return v, tx.Commit()
}

var _ services.CommercialRepository = (*Commercials)(nil)
