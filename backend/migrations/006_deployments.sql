-- Preserve the exact approval referenced by each append-only runner report.
CREATE UNIQUE INDEX release_record_source ON release_plan(project_id,id,run_id,artifact_digest);
CREATE TABLE deployment_record (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    project_id bigint NOT NULL,
    release_id bigint NOT NULL,
    run_id bigint NOT NULL,
    artifact_digest text NOT NULL,
    action text NOT NULL CHECK (action IN ('deploy','rollback')),
    status text NOT NULL CHECK (status IN ('succeeded','failed')),
    target text NOT NULL CHECK (target IN ('devops','site')),
    detail text NOT NULL CHECK (char_length(detail) BETWEEN 1 AND 500),
    created_by bigint NOT NULL REFERENCES principal,
    created_at timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (project_id,release_id,run_id,artifact_digest)
        REFERENCES release_plan(project_id,id,run_id,artifact_digest)
);
CREATE INDEX deployment_project ON deployment_record(project_id,id DESC);
