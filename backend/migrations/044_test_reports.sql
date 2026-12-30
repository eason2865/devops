-- Test results and ZIP rechecks have separate lifecycles. A failed task
-- still contributes a report, even when there is no artifact to inspect.
CREATE TABLE build_test_report (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    project_id bigint NOT NULL,
    run_id bigint NOT NULL,
    attempt integer NOT NULL CHECK (attempt > 0),
    stage text NOT NULL CHECK (octet_length(stage) BETWEEN 1 AND 64),
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    total integer NOT NULL CHECK (total BETWEEN 1 AND 500),
    failed integer NOT NULL CHECK (failed >= 0),
    errors integer NOT NULL CHECK (errors >= 0),
    skipped integer NOT NULL CHECK (skipped >= 0),
    duration_ms bigint NOT NULL CHECK (duration_ms BETWEEN 0 AND total::bigint * 86400000),
    cases jsonb NOT NULL CHECK (jsonb_typeof(cases) = 'array' AND jsonb_array_length(cases) = total),
    CHECK (failed + errors + skipped <= total),
    UNIQUE (project_id, run_id, attempt, stage),
    FOREIGN KEY (project_id, run_id) REFERENCES build_run(project_id, id) ON DELETE CASCADE
);
CREATE INDEX test_reports_by_project ON build_test_report (project_id, id DESC);
