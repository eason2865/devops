-- The console reads only a bounded, plain-text tail of each executed stage.
-- Worker storage and operator credentials remain private to the Worker.
CREATE TABLE build_run_log (
    project_id bigint NOT NULL,
    run_id bigint NOT NULL,
    attempt integer NOT NULL CHECK (attempt > 0),
    stage text NOT NULL CHECK (octet_length(stage) BETWEEN 1 AND 64),
    content text NOT NULL CHECK (octet_length(content) <= 16384),
    truncated boolean NOT NULL,
    complete boolean NOT NULL,
    updated_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY (project_id, run_id, attempt, stage),
    FOREIGN KEY (project_id, run_id) REFERENCES build_run(project_id, id) ON DELETE CASCADE
);
