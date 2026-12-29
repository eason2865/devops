-- Merge the two legacy image stages at the first position occupied by either.
-- Keep all other stage positions relative to each other and preserve completed
-- and running snapshots. Repeated installation must not bump the version again.
CREATE OR REPLACE FUNCTION pg_temp.backend_stages(previous text[]) RETURNS text[]
LANGUAGE sql IMMUTABLE AS $$
    SELECT array_agg(stage ORDER BY first_position)
    FROM (
        SELECT CASE WHEN name IN ('api', 'worker') THEN 'backend' ELSE name END AS stage,
               min(position) AS first_position
        FROM unnest(previous) WITH ORDINALITY AS steps(name, position)
        GROUP BY 1
    ) merged
$$;

UPDATE project_pipeline
SET stages = pg_temp.backend_stages(stages), version = version + 1
WHERE kind = 'stack' AND stages @> ARRAY['api', 'worker'];

UPDATE build_run
SET stages = pg_temp.backend_stages(stages),
    pipeline_version = CASE WHEN pipeline_version = 0 THEN 0 ELSE pipeline_version + 1 END
WHERE template_ref = 'local-stack@1' AND status = 'pending'
    AND attempt = 0 AND stages @> ARRAY['api', 'worker'];
