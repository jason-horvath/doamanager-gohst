ALTER TABLE grid.jobs DROP CONSTRAINT grid_ready_artifact;
ALTER TABLE grid.jobs ADD CONSTRAINT grid_ready_artifact CHECK(state<>'ready' OR coalesce(processed=total AND storage_key<>'' AND asset->>'digest'~'^[a-f0-9]{64}$' AND (asset->>'size')::bigint>0,false));
