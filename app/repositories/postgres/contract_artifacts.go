package postgres

import (
	"context"
	"database/sql"
	"gohst/app/models"
	"gohst/app/services"
)

func contractArtifactScope(ctx context.Context, tx *sql.Tx, a models.StaffProfile, campaign int64, kind string, id, revision int64, vendor bool) (models.ContractRecord, error) {
	d, e := readContract(ctx, tx, campaign, kind, id, false)
	if e != nil {
		return d, e
	}
	if revision <= 0 || revision > d.Revision {
		return d, services.ErrNotFound
	}
	if vendor {
		if d.Kind != "vendor" || d.Deleted || d.Phase == "draft" {
			return d, services.ErrForbidden
		}
		if _, e = authorizeRFP(ctx, tx, a, d.PartyID, false); e != nil {
			return d, e
		}
		var issueRevision sql.NullInt64
		if e = tx.QueryRowContext(ctx, `SELECT min(revision) FROM contracts.events WHERE kind=$1 AND record_id=$2 AND action='issue'`, kind, id).Scan(&issueRevision); e != nil {
			return d, e
		}
		if !issueRevision.Valid && d.LegacyID == nil {
			return d, services.ErrForbidden
		}
		if issueRevision.Valid && revision < issueRevision.Int64 {
			return d, services.ErrForbidden
		}
		if d.LegacyID != nil && d.Value("miInitials") == "" && d.Value("vendorInitials") == "" {
			return d, services.ErrForbidden
		}
	}
	return d, nil
}
func (r *Contracts) Artifact(ctx context.Context, a models.StaffProfile, campaign int64, kind string, id, revision int64, format string, vendor bool) (models.FlightAsset, error) {
	var asset models.FlightAsset
	tx, e := beginTrackedTx(ctx, r.db, nil, a, "contract_artifacts.go.Artifact")
	if e != nil {
		return asset, e
	}
	defer tx.Rollback()
	d, e := contractArtifactScope(ctx, tx, a, campaign, kind, id, revision, vendor)
	if e != nil {
		return asset, e
	}
	e = tx.QueryRowContext(ctx, `SELECT a.id,a.campaign_id,a.storage_key,a.name,a.mime,a.size,a.digest FROM contracts.document_artifacts f JOIN contracts.assets a ON a.id=f.asset_id WHERE f.kind=$1 AND f.record_id=$2 AND f.revision=$3 AND f.unit_format=$4 AND f.document_hash=$5`, kind, id, revision, format, documentHash(d)).Scan(&asset.ID, &asset.CampaignID, &asset.StorageKey, &asset.Name, &asset.MIME, &asset.Size, &asset.Digest)
	if e != nil {
		return asset, e
	}
	return asset, tx.Commit()
}
func (r *Contracts) SaveArtifact(ctx context.Context, a models.StaffProfile, campaign int64, kind string, id, revision int64, format string, asset models.FlightAsset) (models.FlightAsset, error) {
	tx, e := beginTrackedTx(ctx, r.db, nil, a, "contract_artifacts.go.SaveArtifact")
	if e != nil {
		return asset, e
	}
	defer tx.Rollback()
	if _, e = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(617230421,$1::integer)`, campaign); e != nil {
		return asset, e
	}
	d, e := contractArtifactScope(ctx, tx, a, campaign, kind, id, revision, a.Role == "vendor")
	if e != nil {
		return asset, e
	}
	var existing int64
	e = tx.QueryRowContext(ctx, `SELECT asset_id FROM contracts.document_artifacts WHERE kind=$1 AND record_id=$2 AND revision=$3 AND unit_format=$4 AND document_hash=$5`, kind, id, revision, format, documentHash(d)).Scan(&existing)
	if e == nil {
		e = tx.QueryRowContext(ctx, `SELECT id,campaign_id,storage_key,name,mime,size,digest FROM contracts.assets WHERE id=$1`, existing).Scan(&asset.ID, &asset.CampaignID, &asset.StorageKey, &asset.Name, &asset.MIME, &asset.Size, &asset.Digest)
		return asset, e
	}
	if e != sql.ErrNoRows {
		return asset, e
	}
	asset.CampaignID = campaign
	e = tx.QueryRowContext(ctx, `INSERT INTO contracts.assets(campaign_id,storage_key,name,mime,size,digest,created_by) VALUES($1,$2,$3,$4,$5,$6,$7) RETURNING id`, campaign, asset.StorageKey, asset.Name, asset.MIME, asset.Size, asset.Digest, a.ID).Scan(&asset.ID)
	if e != nil {
		return asset, e
	}
	if _, e = tx.ExecContext(ctx, `INSERT INTO contracts.document_artifacts(kind,record_id,revision,asset_id,document_hash,reconstructed,unit_format) VALUES($1,$2,$3,$4,$5,$6,$7)`, kind, id, revision, asset.ID, documentHash(d), d.LegacyID != nil, format); e != nil {
		return asset, e
	}
	return asset, tx.Commit()
}
