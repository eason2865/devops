CREATE TABLE IF NOT EXISTS build_run (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    project_id bigint NOT NULL REFERENCES project(id),
    created_by bigint NOT NULL REFERENCES principal(id),
    template_ref text NOT NULL,
    source_ref text NOT NULL,
    sha text NOT NULL,
    status text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending','running','succeeded','failed','canceled')),
    created_at timestamptz NOT NULL DEFAULT now(),
    attempt integer NOT NULL DEFAULT 0,
    lease_until timestamptz,
    reason text NOT NULL DEFAULT '',
    rerun_of bigint,
    rerun_reason text NOT NULL DEFAULT '',
    UNIQUE (project_id,id),
    FOREIGN KEY (project_id,rerun_of) REFERENCES build_run(project_id,id),
    CHECK ((rerun_of IS NOT NULL) = (rerun_reason <> '')),
    artifact bytea,
    artifact_digest text NOT NULL DEFAULT '',
    CHECK ((status = 'running') = (lease_until IS NOT NULL)),
    CHECK ((status IN ('failed','canceled')) = (reason <> '')),
    CHECK ((status = 'succeeded' AND artifact IS NOT NULL AND
            artifact_digest = 'sha256:' || encode(sha256(artifact), 'hex'))
        OR (status <> 'succeeded' AND artifact IS NULL AND artifact_digest = ''))
);
CREATE INDEX IF NOT EXISTS build_history ON build_run(project_id, created_at DESC, id DESC);
CREATE INDEX IF NOT EXISTS build_queue ON build_run(id) WHERE status IN ('pending','running');
