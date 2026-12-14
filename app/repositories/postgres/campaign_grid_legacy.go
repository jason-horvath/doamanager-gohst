package postgres

import (
	"context"
	"database/sql"
	"gohst/app/grid"
	"gohst/app/models"
	"strconv"
)

func gridLegacyTemplates(ctx context.Context, tx *sql.Tx) ([]models.GridLegacyTemplate, error) {
	source, e := gridSourceRecords(ctx, tx, "grid_wizard_mapping_template")
	if e != nil {
		return nil, e
	}
	fields, e := gridSourceRecords(ctx, tx, "grid_wizard_mapping_field")
	if e != nil {
		return nil, e
	}
	aliases, e := gridSourceRecords(ctx, tx, "grid_wizard_value_alias")
	if e != nil {
		return nil, e
	}
	out := []models.GridLegacyTemplate{}
	for _, v := range source {
		id, _ := strconv.ParseInt(gridText(v["id"]), 10, 64)
		company, _ := strconv.ParseInt(gridText(v["company_id"]), 10, 64)
		t := models.GridLegacyTemplate{Notes: gridText(v["notes"]), Updated: gridText(v["updated_at"]), SourceFormat: gridText(v["source_format"]), DestinationFormat: gridText(v["destination_format"]), ID: id, CompanyID: company, Name: gridText(v["template_name"]), Vendor: gridText(v["vendor"]), SourceFingerprint: gridText(v["source_fingerprint"]), DestinationFingerprint: gridText(v["destination_fingerprint"])}
		for _, f := range fields {
			if gridText(f["template_id"]) != strconv.FormatInt(id, 10) {
				continue
			}
			confidence, _ := strconv.ParseFloat(gridText(f["confidence"]), 64)
			t.Mappings = append(t.Mappings, grid.Mapping{Source: gridText(f["source_column"]), Destination: gridText(f["destination_column"]), Canonical: gridText(f["canonical_field"]), Confidence: confidence, Approved: gridText(f["approved"]) == "1", Origin: "original_template", Reason: gridText(f["transform_type"])})
		}
		for _, a := range aliases {
			if gridText(a["company_id"]) == strconv.FormatInt(company, 10) {
				alias := grid.Alias{Field: gridText(a["canonical_field"]), Raw: gridText(a["raw_value"]), Value: gridText(a["normalized_value"]), Approved: gridText(a["approved"]) == "1"}
				t.OriginalAliases = append(t.OriginalAliases, alias)
				alias.Approved = false
				t.Aliases = append(t.Aliases, alias)
			}
		}
		out = append(out, t)
	}
	return out, nil
}
func gridLegacyRuns(ctx context.Context, tx *sql.Tx, c int64) ([]models.GridLegacyRun, error) {
	rows, e := tx.QueryContext(ctx, `SELECT source_id,coalesce(data->>'source_filename',''),coalesce(data->>'destination_filename',''),coalesce(data->>'status',''),coalesce(data->>'output_filename',''),coalesce((data->>'source_row_count')::bigint,0),coalesce((data->>'output_row_count')::bigint,0),coalesce(data->>'created_at','') FROM grid_source.source r JOIN grid_source.import i ON i.snapshot_id=r.snapshot_id WHERE source_table='grid_wizard_run' AND (data->>'proposal_id')::bigint=$1 ORDER BY source_id DESC`, c)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := []models.GridLegacyRun{}
	for rows.Next() {
		var v models.GridLegacyRun
		if e = rows.Scan(&v.ID, &v.SourceName, &v.DestinationName, &v.State, &v.OutputName, &v.SourceRows, &v.OutputRows, &v.Created); e != nil {
			return nil, e
		}
		out = append(out, v)
	}
	return out, rows.Err()
}
