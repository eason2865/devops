-- A CD line's existing environment remains its final destination.
ALTER TABLE project_environment ADD COLUMN category text NOT NULL DEFAULT ''
    CHECK (char_length(category) <= 32);
UPDATE project_environment SET category = target;
ALTER TABLE cd_pipeline ADD COLUMN prerequisite_ids bigint[] NOT NULL DEFAULT '{}'
    CHECK (cardinality(prerequisite_ids) < 100 AND NOT environment_id = ANY(prerequisite_ids));
ALTER TABLE release_plan ADD COLUMN cd_path jsonb NOT NULL DEFAULT '[]'
    CHECK (jsonb_typeof(cd_path) = 'array');

-- Match the latest successful operation at each earlier destination, including
-- rollbacks and releases from other lines. A redeploy invalidates downstream
-- evidence until the same build has traversed the remaining stages in order.
CREATE INDEX release_environment ON release_plan(project_id,environment_id,id)
    WHERE environment_id IS NOT NULL;
CREATE INDEX deployment_success ON deployment_record(project_id,release_id,id DESC)
    WHERE status='succeeded';
CREATE FUNCTION cd_can_promote(pid bigint, line bigint, revision bigint, build bigint,
                               destination bigint, steps jsonb)
RETURNS boolean LANGUAGE plpgsql STABLE AS $$
DECLARE
    step jsonb;
    op record;
    prior bigint := 0;
BEGIN
    IF jsonb_array_length(steps) = 0 THEN RETURN true; END IF;
    FOR step IN SELECT value FROM jsonb_array_elements(steps) LOOP
        IF (step->>'id')::bigint = destination THEN RETURN true; END IF;
        SELECT d.id,d.action,p.cd_id,p.cd_version,p.run_id,p.environment_version
            INTO op FROM release_plan p JOIN deployment_record d
            ON d.project_id=p.project_id AND d.release_id=p.id
            WHERE p.project_id=pid AND p.environment_id=(step->>'id')::bigint AND d.status='succeeded'
            ORDER BY d.id DESC LIMIT 1;
        IF NOT FOUND OR op.action <> 'deploy' OR op.id <= prior OR build IS NULL
           OR op.cd_id IS DISTINCT FROM line OR op.cd_version <> revision
           OR op.run_id IS DISTINCT FROM build OR op.environment_version <> (step->>'version')::bigint
        THEN RETURN false; END IF;
        prior := op.id;
    END LOOP;
    RETURN false;
END
$$;
