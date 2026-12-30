-- Counts are per task attempt. Never persist source paths or report contents.
CREATE TABLE build_coverage_report (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    project_id bigint NOT NULL,
    run_id bigint NOT NULL,
    attempt integer NOT NULL CHECK (attempt > 0),
    stage text NOT NULL CHECK (octet_length(stage) BETWEEN 1 AND 64),
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    min_coverage integer NOT NULL CHECK (min_coverage BETWEEN 0 AND 100),
    format text NOT NULL CHECK (format IN ('go','lcov','cobertura','jacoco')),
    covered integer NOT NULL CHECK (covered BETWEEN 0 AND total),
    total integer NOT NULL CHECK (total BETWEEN 1 AND 1000000000),
    UNIQUE (project_id, run_id, attempt, stage),
    FOREIGN KEY (project_id, run_id) REFERENCES build_run(project_id, id) ON DELETE CASCADE
);
CREATE INDEX coverage_reports_by_project ON build_coverage_report (project_id, id DESC);

-- During a rolling upgrade an older API can omit unknown task fields when
-- freezing parameters. Require the gates on the selected version or rerun.
CREATE FUNCTION preserve_coverage_gates() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    options jsonb;
BEGIN
    IF NEW.rerun_of IS NOT NULL THEN
        SELECT task_options INTO options FROM build_run
            WHERE project_id=NEW.project_id AND id=NEW.rerun_of;
    ELSIF NEW.pipeline_id IS NOT NULL THEN
        SELECT task_options INTO options FROM named_pipeline
            WHERE project_id=NEW.project_id AND id=NEW.pipeline_id AND version=NEW.pipeline_version;
    ELSE
        SELECT task_options INTO options FROM project_pipeline
            WHERE project_id=NEW.project_id AND 'local-' || kind || '@1'=NEW.template_ref
              AND version=NEW.pipeline_version;
    END IF;
    IF EXISTS (SELECT FROM jsonb_each(options) opt
               WHERE opt.value ? 'min_coverage' AND opt.value->'min_coverage'
                   IS DISTINCT FROM NEW.task_options->opt.key->'min_coverage') THEN
        RAISE EXCEPTION 'Missing coverage gate in build snapshot' USING ERRCODE='23514';
    END IF;
    RETURN NEW;
END;
$$;
CREATE TRIGGER coverage_snapshot BEFORE INSERT ON build_run
    FOR EACH ROW EXECUTE FUNCTION preserve_coverage_gates();

-- A previous Worker may also ignore unknown settings. Stop it from marking
-- a gated task or its build successful without a matching passing report.
CREATE FUNCTION check_task_coverage() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF EXISTS (
        SELECT FROM jsonb_each(NEW.task_options) opt
        WHERE opt.value ? 'min_coverage'
          AND (NEW.status='succeeded' OR NEW.stage_status->>opt.key='succeeded')
          AND NOT EXISTS (
              SELECT FROM build_coverage_report c
              WHERE (c.project_id,c.run_id,c.attempt,c.stage)=(NEW.project_id,NEW.id,NEW.attempt,opt.key)
                AND c.min_coverage=(opt.value->>'min_coverage')::integer
                AND c.covered::bigint * 100 >= c.total::bigint * c.min_coverage
          )
    ) THEN
        RAISE EXCEPTION 'Passing coverage report required' USING ERRCODE='23514';
    END IF;
    RETURN NEW;
END;
$$;
CREATE TRIGGER coverage_success BEFORE UPDATE OF stage_status,status ON build_run
    FOR EACH ROW WHEN (NEW.status IN ('running','succeeded') AND NEW.task_options <> '{}')
    EXECUTE FUNCTION check_task_coverage();
