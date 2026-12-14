package postgres

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"gohst/app/activity"
	"gohst/app/models"
	"gohst/app/services"
	"sort"
	"strconv"
	"strings"
	"time"
)

type CampaignPDFs struct{ db *sql.DB }

func NewCampaignPDFs(db *sql.DB) *CampaignPDFs { return &CampaignPDFs{db} }
func (r *CampaignPDFs) Snapshot(ctx context.Context, a models.StaffProfile, id int64, o models.CampaignPDFOptions) (models.CampaignPDFSnapshot, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	tx, e := beginTrackedTx(ctx, r.db, &sql.TxOptions{Isolation: sql.LevelRepeatableRead}, a, "campaign_pdf.go.Snapshot")
	if e != nil {
		return models.CampaignPDFSnapshot{}, e
	}
	defer tx.Rollback()
	d, e := campaignPDFSnapshot(ctx, tx, a, id, o)
	if e != nil {
		return d, e
	}
	return d, tx.Commit()
}
func campaignPDFSnapshot(ctx context.Context, tx *sql.Tx, a models.StaffProfile, id int64, o models.CampaignPDFOptions) (models.CampaignPDFSnapshot, error) {
	return campaignGeographicSnapshot(ctx, tx, a, id, o, 0, true)
}
func campaignGeographicSnapshot(ctx context.Context, tx *sql.Tx, a models.StaffProfile, id int64, o models.CampaignPDFOptions, limit int, includeAssets bool) (models.CampaignPDFSnapshot, error) {
	d := models.CampaignPDFSnapshot{Options: o, Markets: []models.CampaignPDFMarket{}, Warnings: []string{}, CapturedAt: time.Now().UTC()}
	var e error
	d.Campaign, _, e = documentAccess(ctx, tx, a, id, 0, false)
	if e != nil {
		return d, e
	}
	var raw []byte
	var sourceFormat string
	var defaultKey bool
	e = tx.QueryRowContext(ctx, `SELECT p.data,coalesce(nullif(s.format,''),nullif(cx.media_id_format,''),'both'),coalesce(s.revision,0),coalesce(b.first_name||' '||b.last_name,''),coalesce(u.data->>'email',''),coalesce(u.data->>'phone',''),snap.captured_at,p.snapshot_id,coalesce((SELECT ds.digest FROM campaign_pdf.direction_snapshots ds ORDER BY ds.captured_at DESC LIMIT 1),'') FROM legacy.records p JOIN legacy.current_snapshot cs ON cs.snapshot_id=p.snapshot_id JOIN legacy.snapshots snap ON snap.id=p.snapshot_id LEFT JOIN readmodel.campaign_context cx ON cx.snapshot_id=p.snapshot_id AND cx.campaign_id=p.source_id LEFT JOIN campaign_pdf.settings s ON s.campaign_id=p.source_id LEFT JOIN crm.contacts b ON b.id=$2 LEFT JOIN legacy.records u ON u.snapshot_id=p.snapshot_id AND u.source_table='users' AND coalesce((u.data->>'user_id')::bigint,u.source_id)=$3 WHERE p.source_table='proposal' AND p.source_id=$1`, id, d.Campaign.ContactID, d.Campaign.OwnerID).Scan(&raw, &sourceFormat, &d.FormatRevision, &d.Buyer, &d.ContactEmail, &d.ContactPhone, &d.BaseCapturedAt, &d.BaseSnapshotID, &d.DirectionDigest)
	if e != nil {
		return d, e
	}
	p := contractValues(raw)
	d.DefaultFormat = sourceFormat
	if !pdfFormat(sourceFormat) {
		d.DefaultFormat = "both"
	}
	d.VendorNames = p["vendorOnMap"] == "1"
	defaultKey = p["showKey"] == "1"
	d.MaxProximity, _ = strconv.ParseFloat(p["maxClientProximity"], 64)
	d.Radius, _ = strconv.ParseFloat(p["locationRadius1"], 64)
	if d.Radius <= 0 {
		d.Radius = 10
	}
	if o.UseDefaults {
		d.Options.Cover = true
		d.Options.Key = defaultKey
		d.Options.MapOnly = true
		d.Options.Draft = true
		d.Options.MapStyle = "overview"
	}
	if o.EntryID > 0 {
		d.Options.Cover = false
		d.Options.Key = false
		d.Options.MapOnly = false
	}
	if d.Options.Format == "" {
		d.Options.Format = d.DefaultFormat
	}
	// Preserve selection occurrences. Map-only entries stay out of one-sheets.
	const file = `coalesce((SELECT f.storage_key FROM documents.records doc JOIN documents.files f ON f.id=doc.current_file WHERE doc.id=nullif(b.data->>FIELD,'')::bigint),(SELECT doc.data->>'document' FROM legacy.records doc WHERE doc.snapshot_id=m.snapshot_id AND doc.source_table='document' AND doc.source_id=nullif(b.data->>FIELD,'')::bigint),'')`
	logoFile := strings.ReplaceAll(strings.ReplaceAll(file, "b.data->>FIELD", "vendor.data->>'documentLogoId'"), "FIELD", "'documentLogoId'")
	selectFiles := strings.ReplaceAll(file, "FIELD", "'imageId'") + "," + strings.ReplaceAll(file, "FIELD", "'locationImageId'") + "," + strings.ReplaceAll(file, "FIELD", "'detailImgId'")
	// Interactive maps do not need private file lookups or logo metadata.
	if !includeAssets {
		selectFiles = "''::text,''::text,''::text"
		logoFile = "''::text"
	}
	rows, e := tx.QueryContext(ctx, `SELECT m.id,m.unit_id,m.status,b.source_id IS NOT NULL,coalesce(b.data,'{}'),coalesce(c.name,''),coalesce(t.data->>'content',''),coalesce(dir.data->>'content',''),coalesce(t.data->>'isDigital','0')='1',(t.source_id IS NOT NULL AND coalesce(t.data->>'showOnMapPDF','1')='1'),coalesce(mk.data->>'dmaShort',mk.data->>'dma','Unassigned market'),(mk.data->>'latitude')::numeric,(mk.data->>'longitude')::numeric,`+selectFiles+`,coalesce((SELECT min(pm.sort_order) FROM readmodel.campaign_markets pm WHERE pm.snapshot_id=m.snapshot_id AND pm.campaign_id=m.campaign_id AND pm.market_id=(b.data->>'marketId')::bigint),2147483647),coalesce(st.code,''),`+logoFile+` FROM readmodel.effective_campaign_media m JOIN legacy.current_snapshot cs ON cs.snapshot_id=m.snapshot_id LEFT JOIN legacy.records source_original ON source_original.snapshot_id=m.snapshot_id AND source_original.source_table='proposal_billboard' AND source_original.source_id=m.id LEFT JOIN campaign_media.entries native_original ON native_original.id=m.id CROSS JOIN LATERAL(SELECT coalesce(native_original.data,source_original.data) data) original LEFT JOIN inventory.effective b ON b.snapshot_id=m.snapshot_id AND b.source_table='billboard' AND b.source_id=m.unit_id LEFT JOIN legacy.records vendor ON vendor.snapshot_id=m.snapshot_id AND vendor.source_table='company' AND vendor.source_id=(b.data->>'companyId')::bigint LEFT JOIN crm.states st ON st.id=(b.data->>'state')::bigint LEFT JOIN crm.companies c ON c.id=(b.data->>'companyId')::bigint LEFT JOIN legacy.records t ON t.snapshot_id=m.snapshot_id AND t.source_table='lu_advertisingtype' AND t.source_id=(b.data->>'typeId')::bigint LEFT JOIN campaign_pdf.directions dir ON dir.source_id=(b.data->>'direction')::bigint LEFT JOIN legacy.records mk ON mk.snapshot_id=m.snapshot_id AND mk.source_table='lu_market' AND mk.source_id=(b.data->>'marketId')::bigint WHERE m.snapshot_id=$5 AND m.campaign_id=$1 AND m.row_status=1 AND(m.status=1 OR $3 AND original.data->>'leaveOnMap'='1' OR $4::bigint>0) AND($2::bigint=0 OR (b.data->>'marketId')::bigint=$2) AND($4::bigint=0 OR m.id=$4) ORDER BY 17,(b.data->>'marketId')::bigint,coalesce(b.data->>'strength',''),coalesce(b.data->>'unitNumber',''),m.id LIMIT nullif($6::integer,0)`, id, o.MarketID, d.Options.MapOnly, o.EntryID, d.BaseSnapshotID, limit)
	if e != nil {
		return d, e
	}
	ranks := map[int64]int{}
	markets := map[int64]*models.CampaignPDFMarket{}
	for rows.Next() {
		var b models.CampaignPDFBoard
		var data []byte
		var status, rank int
		var state string
		if e = rows.Scan(&b.EntryID, &b.ID, &status, &b.Found, &data, &b.Vendor, &b.Format, &b.Facing, &b.Digital, &b.ShowMap, &b.Market, &b.MarketLatitude, &b.MarketLongitude, &b.Photo.Key, &b.Location.Key, &b.Detail.Key, &rank, &state, &b.Logo.Key); e != nil {
			break
		}
		for _, ref := range []*models.CampaignPDFImage{&b.Photo, &b.Location, &b.Detail, &b.Logo} {
			if !strings.HasPrefix(ref.Key, "native/") {
				ref.Key = activity.AssetKey(ref.Key)
			}
		}
		v := contractValues(data)
		b.Number = v["unitNumber"]
		b.Name = v["locationName"]
		b.MarketID, _ = strconv.ParseInt(v["marketId"], 10, 64)
		b.Description = v["description"]
		b.Height = v["height"]
		b.Width = v["width"]
		b.AdHeight = v["adHeight"]
		b.AdWidth = v["adWidth"]
		b.Impressions = v["tab18Plus"]
		b.DEC = v["dailyEffectiveCirculation"]
		b.Spot = v["adLength"]
		b.Loop = v["loopLength"]
		b.Archived = b.Found && v["rowStatus"] != "1"
		b.LocationImage = v["locationImgType"] != "1"
		b.DetailImage = v["detailType"] == "2"
		b.Selected = status == 1 || o.EntryID > 0
		b.MapOnly = !b.Selected
		b.Address = strings.TrimSpace(strings.Join([]string{v["address"], v["city"], state, v["zip"]}, " "))
		if f, e := strconv.ParseFloat(v["latitude"], 64); e == nil {
			b.Latitude = &f
		}
		if f, e := strconv.ParseFloat(v["longitude"], 64); e == nil {
			b.Longitude = &f
		}
		if b.Facing == "" && v["direction"] != "" && v["direction"] != "0" {
			b.Facing = "Original direction #" + v["direction"]
		}
		if b.Selected {
			d.Selected++
		}
		d.MapBoards++
		if !b.Found {
			d.Warnings = append(d.Warnings, fmt.Sprintf("Selection %d references unavailable inventory #%d.", b.EntryID, b.ID))
		}
		if b.Archived {
			d.Warnings = append(d.Warnings, fmt.Sprintf("Board %s is archived inventory.", b.Identifier(d.Options.Format)))
		}
		if markets[b.MarketID] == nil {
			markets[b.MarketID] = &models.CampaignPDFMarket{ID: b.MarketID, Name: b.Market, Boards: []models.CampaignPDFBoard{}, Targets: []models.CampaignPDFTarget{}}
			ranks[b.MarketID] = rank
		}
		markets[b.MarketID].Boards = append(markets[b.MarketID].Boards, b)
	}
	if e == nil {
		e = rows.Err()
	}
	rows.Close()
	if e != nil {
		return d, e
	}
	if limit > 0 && d.MapBoards >= limit {
		return d, &services.ValidationError{Fields: map[string]string{"_form": "This map exceeds 2,000 media associations. Select a single market."}}
	}
	for _, m := range markets {
		d.Markets = append(d.Markets, *m)
	}
	sort.SliceStable(d.Markets, func(i, j int) bool {
		if ranks[d.Markets[i].ID] != ranks[d.Markets[j].ID] {
			return ranks[d.Markets[i].ID] < ranks[d.Markets[j].ID]
		}
		if d.Markets[i].Name == d.Markets[j].Name {
			return d.Markets[i].ID < d.Markets[j].ID
		}
		return d.Markets[i].Name < d.Markets[j].Name
	})
	if (o.MarketID > 0 || o.EntryID > 0) && len(d.Markets) == 0 {
		return d, services.ErrNotFound
	}
	if o.EntryID == 0 && d.MaxProximity > 0 && d.Campaign.ClientID > 0 {
		var indexed bool
		if e = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM rfp_coverage.import)`).Scan(&indexed); e != nil {
			return d, e
		}
		if !indexed {
			d.SourceIncomplete = true
			d.Warnings = append(d.Warnings, "Client target locations have not been imported. This campaign can only generate a labelled layout draft until they are available.")
		}
	}
	if o.EntryID == 0 && d.MaxProximity > 0 && d.Campaign.ClientID > 0 {
		targetRows, er := tx.QueryContext(ctx, `WITH selected_lists AS MATERIALIZED (
 SELECT DISTINCT pl.snapshot_id,(pl.data->>'locationListId')::bigint list_id
 FROM rfp_coverage.source pl JOIN rfp_coverage.import imp ON imp.snapshot_id=pl.snapshot_id
 JOIN rfp_coverage.source ll ON ll.snapshot_id=pl.snapshot_id AND ll.source_table='location_lists' AND ll.source_id=(pl.data->>'locationListId')::bigint
 WHERE pl.source_table='proposal_locations' AND(pl.data->>'proposalId')::bigint=$1
 AND((ll.data->>'company_id')::bigint=$2 OR ll.data->>'company_id'='0' AND ll.data->>'createdByApi'='0')
 ) SELECT l.source_id,coalesce(l.data->>'locationName',''),concat_ws(' ',l.data->>'address',l.data->>'city',s.code,l.data->>'zip'),(l.data->>'latitude')::numeric,(l.data->>'longitude')::numeric FROM selected_lists sl
 JOIN rfp_coverage.source l ON l.snapshot_id=sl.snapshot_id AND l.source_table='location' AND(l.data->>'locationListId')::bigint=sl.list_id
 LEFT JOIN crm.states s ON s.id=(l.data->>'state')::bigint
 WHERE l.data->>'rowStatus'='1' ORDER BY 2,l.source_id LIMIT 10001`, id, d.Campaign.ClientID)
		if er != nil {
			return d, er
		}
		targets := []models.CampaignPDFTarget{}
		for targetRows.Next() {
			var t models.CampaignPDFTarget
			if er = targetRows.Scan(&t.ID, &t.Name, &t.Address, &t.Latitude, &t.Longitude); er != nil {
				break
			}
			targets = append(targets, t)
		}
		if er == nil {
			er = targetRows.Err()
		}
		targetRows.Close()
		if er != nil {
			return d, er
		}
		if len(targets) > 10000 {
			return d, &services.ValidationError{Fields: map[string]string{"_form": "This client location scope exceeds the 10,000-location PDF limit. Narrow the location scope before generating."}}
		}
		services.AssignPDFTargets(&d, targets)
	}
	services.PlanPDFPins(&d)
	return d, nil
}
func pdfFormat(s string) bool { return s == "both" || s == "id" || s == "unitNumber" }
func (r *CampaignPDFs) SetFormat(ctx context.Context, a models.StaffProfile, c int64, format string, revision int64) error {
	tx, e := beginTrackedTx(ctx, r.db, nil, a, "campaign_pdf.go.SetFormat")
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if _, _, e = documentAccess(ctx, tx, a, c, 0, true); e != nil {
		return e
	}
	var current string
	var rev int64
	e = tx.QueryRowContext(ctx, `SELECT coalesce(s.format,nullif(cx.media_id_format,''),'both'),coalesce(s.revision,0) FROM readmodel.campaign_context cx JOIN legacy.current_snapshot cs ON cs.snapshot_id=cx.snapshot_id LEFT JOIN campaign_pdf.settings s ON s.campaign_id=cx.campaign_id WHERE cx.campaign_id=$1`, c).Scan(&current, &rev)
	if e != nil {
		return e
	}
	if rev != revision {
		return services.ErrConflict
	}
	if current == format {
		return tx.Commit()
	}
	if _, e = tx.ExecContext(ctx, `INSERT INTO campaign_pdf.settings(campaign_id,format,revision,actor_id) VALUES($1,$2,$3,$4) ON CONFLICT(campaign_id) DO UPDATE SET format=excluded.format,revision=excluded.revision,actor_id=excluded.actor_id`, c, format, rev+1, a.ID); e != nil {
		return e
	}
	if _, e = tx.ExecContext(ctx, `INSERT INTO campaign_pdf.settings_history(campaign_id,actor_id,revision,before_format,after_format) VALUES($1,$2,$3,$4,$5)`, c, a.ID, rev+1, current, format); e != nil {
		return e
	}
	return tx.Commit()
}

const pdfJobColumns = `j.id,j.campaign_id,j.actor_id,j.auth_version,concat_ws(' ',u.firstname,u.lastname),j.state,j.progress,j.attempts,j.error,j.created_at,j.finished_at,coalesce(j.artifact_name,''),coalesce(j.artifact_size,0),coalesce(j.artifact_digest,''),coalesce(j.artifact_key,''),j.payload,coalesce(j.lease_token,''),j.manifest`

func scanPDFJob(row scanner) (models.CampaignPDFJob, error) {
	var j models.CampaignPDFJob
	e := row.Scan(&j.ID, &j.CampaignID, &j.ActorID, &j.AuthVersion, &j.Actor, &j.State, &j.Progress, &j.Attempts, &j.Error, &j.CreatedAt, &j.FinishedAt, &j.Name, &j.Size, &j.Digest, &j.StorageKey, &j.Payload, &j.LeaseToken, &j.Manifest)
	if e == nil {
		var p models.CampaignPDFPayload
		e = json.Unmarshal(j.Payload, &p)
		j.Document = p.Document
		j.RetryOf = p.RetryOf
	}
	return j, e
}
func (r *CampaignPDFs) Enqueue(ctx context.Context, a models.StaffProfile, p models.CampaignPDFPayload) (models.CampaignPDFJob, error) {
	raw, e := json.Marshal(p)
	if e != nil {
		return models.CampaignPDFJob{}, e
	}
	opts := p.Document.Options
	requestBytes, _ := json.Marshal(struct {
		Options models.CampaignPDFOptions
		RetryOf int64
	}{opts, p.RetryOf})
	hash := sha256.Sum256(requestBytes)
	fingerprint := hex.EncodeToString(hash[:])
	c := p.Document.Campaign.ID
	tx, e := beginTrackedTx(ctx, r.db, nil, a, "campaign_pdf.go.Enqueue")
	if e != nil {
		return models.CampaignPDFJob{}, e
	}
	defer tx.Rollback()
	if _, _, e = documentAccess(ctx, tx, a, c, 0, true); e != nil {
		return models.CampaignPDFJob{}, e
	}
	var id int64
	var oldHash string
	e = tx.QueryRowContext(ctx, `SELECT id,request_hash FROM campaign_pdf.jobs WHERE campaign_id=$1 AND actor_id=$2 AND request_key=$3`, c, a.ID, opts.RequestKey).Scan(&id, &oldHash)
	if e == nil {
		if oldHash != fingerprint {
			return models.CampaignPDFJob{}, services.ErrConflict
		}
	} else if e == sql.ErrNoRows {
		e = tx.QueryRowContext(ctx, `INSERT INTO campaign_pdf.jobs(campaign_id,actor_id,auth_version,request_key,request_hash,payload) VALUES($1,$2,$3,$4,$5,$6) RETURNING id`, c, a.ID, a.AuthVersion, opts.RequestKey, fingerprint, string(raw)).Scan(&id)
		if e != nil {
			return models.CampaignPDFJob{}, e
		}
		if _, e = tx.ExecContext(ctx, `INSERT INTO campaign_pdf.events(job_id,actor_id,action) VALUES($1,$2,'requested')`, id, a.ID); e != nil {
			return models.CampaignPDFJob{}, e
		}
		if _, e = PublishActivity(ctx, tx, models.ActivityDraft{OperationKey: fmt.Sprintf("campaign-pdf:%d:requested", id), EventType: "campaign_pdf_requested", Category: "sales", SubjectType: "proposal", SubjectID: c, CampaignID: c, ActorID: a.ID, Title: "Campaign PDF requested", Summary: p.Document.Campaign.DisplayName(), Metadata: map[string]any{"pdfJobId": id}}); e != nil {
			return models.CampaignPDFJob{}, e
		}
	} else {
		return models.CampaignPDFJob{}, e
	}
	j, e := scanPDFJob(tx.QueryRowContext(ctx, `SELECT `+pdfJobColumns+` FROM campaign_pdf.jobs j JOIN users u ON u.id=j.actor_id WHERE j.id=$1`, id))
	if e != nil {
		return j, e
	}
	return j, tx.Commit()
}
func (r *CampaignPDFs) Jobs(ctx context.Context, a models.StaffProfile, c int64, page int) ([]models.CampaignPDFJob, int64, error) {
	out := []models.CampaignPDFJob{}
	tx, e := beginTrackedTx(ctx, r.db, nil, a, "campaign_pdf.go.Jobs")
	if e != nil {
		return out, 0, e
	}
	defer tx.Rollback()
	if _, _, e = documentAccess(ctx, tx, a, c, 0, false); e != nil {
		return out, 0, e
	}
	var total int64
	if e = tx.QueryRowContext(ctx, `SELECT count(*) FROM campaign_pdf.jobs WHERE campaign_id=$1`, c).Scan(&total); e != nil {
		return out, 0, e
	}
	// History needs summary metadata, not thousands of board/image references per row.
	summaryColumns := strings.Replace(pdfJobColumns, "j.payload,", `jsonb_build_object('document',jsonb_build_object('campaign',j.payload->'document'->'campaign','options',j.payload->'document'->'options','selected',j.payload->'document'->'selected','captured_at',j.payload->'document'->'captured_at')),`, 1)
	rows, e := tx.QueryContext(ctx, `SELECT `+summaryColumns+` FROM campaign_pdf.jobs j JOIN users u ON u.id=j.actor_id WHERE campaign_id=$1 ORDER BY j.id DESC LIMIT 20 OFFSET $2`, c, (page-1)*20)
	if e != nil {
		return out, total, e
	}
	for rows.Next() {
		j, er := scanPDFJob(rows)
		if er != nil {
			e = er
			break
		}
		out = append(out, j)
	}
	if e == nil {
		e = rows.Err()
	}
	rows.Close()
	if e != nil {
		return out, total, e
	}
	return out, total, tx.Commit()
}
func (r *CampaignPDFs) Job(ctx context.Context, a models.StaffProfile, c, id int64) (models.CampaignPDFJob, error) {
	tx, e := beginTrackedTx(ctx, r.db, nil, a, "campaign_pdf.go.Job")
	if e != nil {
		return models.CampaignPDFJob{}, e
	}
	defer tx.Rollback()
	if _, _, e = documentAccess(ctx, tx, a, c, 0, false); e != nil {
		return models.CampaignPDFJob{}, e
	}
	j, e := scanPDFJob(tx.QueryRowContext(ctx, `SELECT `+pdfJobColumns+` FROM campaign_pdf.jobs j JOIN users u ON u.id=j.actor_id WHERE j.campaign_id=$1 AND j.id=$2`, c, id))
	if e != nil {
		return j, e
	}
	return j, tx.Commit()
}
func (r *CampaignPDFs) Cancel(ctx context.Context, a models.StaffProfile, c, id int64) error {
	tx, e := beginTrackedTx(ctx, r.db, nil, a, "campaign_pdf.go.Cancel")
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if _, _, e = documentAccess(ctx, tx, a, c, 0, false); e != nil {
		return e
	}
	result, e := tx.ExecContext(ctx, `UPDATE campaign_pdf.jobs SET state='cancelled',lease_token=NULL,lease_until=NULL,finished_at=clock_timestamp() WHERE campaign_id=$1 AND id=$2 AND state IN('queued','running')`, c, id)
	if e != nil {
		return e
	}
	n, _ := result.RowsAffected()
	if n == 0 {
		return services.ErrConflict
	}
	if _, e = tx.ExecContext(ctx, `INSERT INTO campaign_pdf.events(job_id,actor_id,action) VALUES($1,$2,'cancelled')`, id, a.ID); e != nil {
		return e
	}
	return tx.Commit()
}
func (r *CampaignPDFs) Claim(ctx context.Context, token string) (models.CampaignPDFJob, error) {
	tx, e := beginTrackedTx(ctx, r.db, nil, nil, "campaign_pdf.go.Claim")
	if e != nil {
		return models.CampaignPDFJob{}, e
	}
	defer tx.Rollback()
	var id int64
	e = tx.QueryRowContext(ctx, `SELECT id FROM campaign_pdf.jobs WHERE state='queued' OR state='running' AND lease_until<clock_timestamp() ORDER BY id FOR UPDATE SKIP LOCKED LIMIT 1`).Scan(&id)
	if e != nil {
		return models.CampaignPDFJob{}, e
	}
	if _, e = tx.ExecContext(ctx, `UPDATE campaign_pdf.jobs SET state='running',lease_token=$2,lease_until=clock_timestamp()+interval '10 minutes',attempts=attempts+1,progress=1,error='' WHERE id=$1`, id, token); e != nil {
		return models.CampaignPDFJob{}, e
	}
	j, e := scanPDFJob(tx.QueryRowContext(ctx, `SELECT `+pdfJobColumns+` FROM campaign_pdf.jobs j JOIN users u ON u.id=j.actor_id WHERE j.id=$1`, id))
	if e != nil {
		return j, e
	}
	return j, tx.Commit()
}
func (r *CampaignPDFs) Progress(ctx context.Context, j models.CampaignPDFJob, n int) error {
	result, e := trackedExec(ctx, r.db, j, "postgres.campaign_pdf.go.Progress", `UPDATE campaign_pdf.jobs SET progress=$3 WHERE id=$1 AND lease_token=$2 AND state='running'`, j.ID, j.LeaseToken, n)
	if e != nil {
		return e
	}
	count, _ := result.RowsAffected()
	if count == 0 {
		return services.ErrConflict
	}
	return nil
}
func (r *CampaignPDFs) Finish(ctx context.Context, j models.CampaignPDFJob, asset models.FlightAsset, manifest []byte, message string) error {
	tx, e := beginTrackedTx(ctx, r.db, nil, j, "campaign_pdf.go.Finish")
	if e != nil {
		return e
	}
	defer tx.Rollback()
	state := "ready"
	if message == "" {
		_, _, authErr := documentAccess(ctx, tx, models.StaffProfile{ID: j.ActorID, Role: "admin", AuthVersion: j.AuthVersion}, j.CampaignID, 0, false)
		if authErr != nil {
			return authErr
		}
	}
	if message != "" {
		state = "failed"
	}
	result, e := tx.ExecContext(ctx, `UPDATE campaign_pdf.jobs SET state=$3,progress=CASE WHEN $3='ready' THEN 100 ELSE progress END,artifact_key=$4,artifact_digest=$5,artifact_name=$6,artifact_size=$7,manifest=$8,error=$9,finished_at=clock_timestamp(),lease_until=NULL WHERE id=$1 AND lease_token=$2 AND state='running'`, j.ID, j.LeaseToken, state, asset.StorageKey, asset.Digest, asset.Name, asset.Size, string(manifest), message)
	if e != nil {
		return e
	}
	n, _ := result.RowsAffected()
	if n == 0 {
		return services.ErrConflict
	}
	if _, e = tx.ExecContext(ctx, `INSERT INTO campaign_pdf.events(job_id,action,metadata) VALUES($1,$2,jsonb_build_object('digest',$3::text))`, j.ID, state, asset.Digest); e != nil {
		return e
	}
	if state == "ready" {
		if _, e = PublishActivity(ctx, tx, models.ActivityDraft{OperationKey: fmt.Sprintf("campaign-pdf:%d:ready", j.ID), EventType: "campaign_pdf_ready", Category: "sales", SubjectType: "proposal", SubjectID: j.CampaignID, CampaignID: j.CampaignID, ActorID: j.ActorID, Title: "Campaign PDF ready", Summary: j.Document.Campaign.DisplayName(), Metadata: map[string]any{"pdfJobId": j.ID}}); e != nil {
			return e
		}
	}
	return tx.Commit()
}

func (r *CampaignPDFs) Alive(ctx context.Context, j models.CampaignPDFJob) error {
	tx, e := beginTrackedTx(ctx, r.db, nil, j, "campaign_pdf.go.Alive")
	if e != nil {
		return e
	}
	defer tx.Rollback()
	_, _, e = documentAccess(ctx, tx, models.StaffProfile{ID: j.ActorID, Role: "admin", AuthVersion: j.AuthVersion}, j.CampaignID, 0, false)
	if e != nil {
		return e
	}
	var live bool
	e = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM campaign_pdf.jobs WHERE id=$1 AND campaign_id=$2 AND state='running' AND lease_token=$3 AND lease_until>clock_timestamp())`, j.ID, j.CampaignID, j.LeaseToken).Scan(&live)
	if e != nil {
		return e
	}
	if !live {
		return services.ErrConflict
	}
	return tx.Commit()
}
