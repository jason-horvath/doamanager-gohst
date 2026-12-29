-- Preserve duplicate audience observations while indexing the complete requested
-- demographic/rating/range match and deterministic newest-source-row tie break.
CREATE INDEX planner_audience_observation ON grid_source.source(
 snapshot_id,((data->>'demoId')::bigint),((data->>'geopathRatingsBy')::integer),
 ((data->>'geopathRange')::integer),((data->>'billboardId')::bigint),source_id DESC
) WHERE source_table='billboard_tab_data' AND data->>'rowStatus'='1';
CREATE INDEX planner_gemini_rank ON planner.cards(run_id,coalesce((data->'gemini_rank'->>'rank')::integer,100000),board_id);
CREATE INDEX planner_gemini_recommended ON planner.cards(run_id,coalesce((data->>'gemini_recommended')::boolean,false),coalesce((data->'gemini_rank'->>'rank')::integer,100000),board_id);
